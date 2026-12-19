package refund

import (
	"context"
	"crypto/rand"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
)

// 退款工单状态枚举，与数据库及接口层的 lowercase 字符串保持一致。
const (
	StatusPending      RefundTicketStatus = "pending"
	StatusProcessing   RefundTicketStatus = "processing"
	StatusApproved     RefundTicketStatus = "approved"
	StatusRejected     RefundTicketStatus = "rejected"
	StatusRefunded     RefundTicketStatus = "refunded"
	StatusRefundFailed RefundTicketStatus = "refund_failed"
)

// 字段长度上限（按字符数计算）。
const (
	maxReasonLength       = 500
	maxAdjustReasonLength = 200
	maxRejectReasonLength = 200
	maxFailReasonLength   = 200
)

// maxTicketNoAttempts 是工单号冲突时的最大重试次数。
const maxTicketNoAttempts = 5

// RefundTicketStatus 是退款工单状态。
type RefundTicketStatus string

// open 判断工单是否仍处于未完结状态（用于同订单重复登记校验）。
func (s RefundTicketStatus) open() bool {
	switch s {
	case StatusPending, StatusProcessing, StatusApproved, StatusRefundFailed:
		return true
	default:
		return false
	}
}

// RefundTicket 是退款工单领域模型。
type RefundTicket struct {
	ID               uuid.UUID
	TicketNo         string
	OrderID          uuid.UUID
	Reason           string
	Applicant        *string
	Amount           int64
	Status           RefundTicketStatus
	HandlerID        *uuid.UUID
	RejectReason     *string
	HandledAt        *time.Time
	CreatedByAdminID *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// RefundTicketRepo 是退款工单的持久化接口，由 data 层实现。
type RefundTicketRepo interface {
	FindByID(context.Context, uuid.UUID) (*RefundTicket, error)
	FindOpenByOrder(context.Context, uuid.UUID) (*RefundTicket, error)
	ListRefundTickets(context.Context, ...biz.ListOption) ([]*RefundTicket, error)
	CreateRefundTicket(context.Context, *RefundTicket) (*RefundTicket, error)
	ApproveRefund(context.Context, uuid.UUID, int64, uuid.UUID, time.Time) (*RefundTicket, error)
	RejectRefund(context.Context, uuid.UUID, string, uuid.UUID, time.Time) (*RefundTicket, error)
	FailRefund(context.Context, uuid.UUID, *string, time.Time) (*RefundTicket, error)
	// CompleteRefund 在同一事务内完成：工单 refunded、订单 refunded、
	// 关联报名单 withdrawn 并释放名额、写入 type=refund 支付流水。
	CompleteRefund(context.Context, uuid.UUID, string, time.Time) (*RefundTicket, error)
}

// RefundTicketUsecase 负责退款工单的业务规则与状态流转。
type RefundTicketUsecase struct {
	repo     RefundTicketRepo
	orders   orderbiz.OrderRepo
	recorder audit.Recorder
}

// NewRefundTicketUsecase 创建退款工单用例。
func NewRefundTicketUsecase(repo RefundTicketRepo, orders orderbiz.OrderRepo, recorder audit.Recorder) *RefundTicketUsecase {
	return &RefundTicketUsecase{repo: repo, orders: orders, recorder: recorder}
}

// refundAuditView 提取退款工单审计摘要。
func refundAuditView(t *RefundTicket) map[string]any {
	return map[string]any{
		"ticket_no": t.TicketNo, "order_id": t.OrderID.String(), "amount": t.Amount,
		"status": string(t.Status), "reason": t.Reason,
	}
}

func auditAdminID(adminID uuid.UUID) *uuid.UUID {
	if adminID == uuid.Nil {
		return nil
	}
	return &adminID
}

// ListRefundTickets 按给定的过滤、排序、分页条件查询工单列表。
func (uc *RefundTicketUsecase) ListRefundTickets(ctx context.Context, opts ...biz.ListOption) ([]*RefundTicket, error) {
	return uc.repo.ListRefundTickets(ctx, opts...)
}

// GetRefundTicket 按 ID 查询工单。
func (uc *RefundTicketUsecase) GetRefundTicket(ctx context.Context, id uuid.UUID) (*RefundTicket, error) {
	return uc.repo.FindByID(ctx, id)
}

// CreateRefundTicket 登记退款工单：订单须为已支付，同订单仅允许一个未完结工单。
func (uc *RefundTicketUsecase) CreateRefundTicket(ctx context.Context, t *RefundTicket) (*RefundTicket, error) {
	if t == nil {
		return nil, invalidRefundParam("退款工单信息不能为空")
	}
	if t.OrderID == uuid.Nil {
		return nil, invalidRefundParam("order_id 不能为空")
	}
	t.Reason = strings.TrimSpace(t.Reason)
	if t.Reason == "" {
		return nil, invalidRefundParam("退款诉求不能为空")
	}
	if utf8.RuneCountInString(t.Reason) > maxReasonLength {
		return nil, invalidRefundParam("退款诉求不能超过 %d 个字符", maxReasonLength)
	}
	t.Applicant = conv.TrimStringPtr(t.Applicant)

	order, err := uc.orders.FindByID(ctx, t.OrderID)
	if err != nil {
		return nil, err
	}
	if order.Status != orderbiz.StatusPaid {
		return nil, invalidRefundStatus("订单当前状态不允许退款：%s", order.Status)
	}
	if t.Amount == 0 {
		t.Amount = order.Amount
	}
	if t.Amount < 0 {
		return nil, invalidRefundParam("退款金额不能为负数")
	}
	if t.Amount <= 0 {
		return nil, invalidRefundParam("退款金额必须大于 0")
	}
	if t.Amount > order.Amount {
		return nil, invalidRefundParam("退款金额不能超过实付金额 %d", order.Amount)
	}

	if existing, err := uc.repo.FindOpenByOrder(ctx, t.OrderID); err == nil {
		_ = existing
		return nil, ErrRefundTicketAlreadyExists
	} else if !errors.Is(err, ErrRefundTicketNotFound) {
		return nil, err
	}

	// 服务端固定字段
	t.Status = StatusPending
	t.HandlerID = nil
	t.RejectReason = nil
	t.HandledAt = nil

	for i := 0; i < maxTicketNoAttempts; i++ {
		no, err := generateTicketNo()
		if err != nil {
			return nil, err
		}
		t.TicketNo = no
		created, err := uc.repo.CreateRefundTicket(ctx, t)
		if err == nil {
			audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRefundCreate, "refund", created.ID.String(),
				audit.Change(nil, refundAuditView(created))))
			return created, nil
		}
		if errors.Is(err, ErrRefundTicketNoConflict) {
			continue
		}
		return nil, err
	}
	return nil, ErrRefundTicketNoConflict
}

// ApproveRefund 同意退款：工单置 approved、订单置 refunding；
// 调整金额时必须填写调整原因。
func (uc *RefundTicketUsecase) ApproveRefund(ctx context.Context, id uuid.UUID, amount int64, adjustReason string, adminID uuid.UUID) (*RefundTicket, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	switch current.Status {
	case StatusPending, StatusProcessing, StatusRefundFailed:
	default:
		return nil, invalidRefundStatus("当前状态 %s 不允许同意退款", current.Status)
	}
	order, err := uc.orders.FindByID(ctx, current.OrderID)
	if err != nil {
		return nil, err
	}
	if order.Status != orderbiz.StatusPaid {
		return nil, invalidRefundStatus("订单当前状态不允许退款：%s", order.Status)
	}
	if amount <= 0 {
		return nil, invalidRefundParam("退款金额必须大于 0")
	}
	if amount > order.Amount {
		return nil, invalidRefundParam("退款金额不能超过实付金额 %d", order.Amount)
	}
	adjustReason = strings.TrimSpace(adjustReason)
	if utf8.RuneCountInString(adjustReason) > maxAdjustReasonLength {
		return nil, invalidRefundParam("调整原因不能超过 %d 个字符", maxAdjustReasonLength)
	}
	if amount != current.Amount && adjustReason == "" {
		return nil, invalidRefundParam("调整退款金额时必须填写调整原因")
	}
	updated, err := uc.repo.ApproveRefund(ctx, id, amount, adminID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	after := map[string]any{"status": string(updated.Status), "amount": updated.Amount}
	if adjustReason != "" {
		after["adjust_reason"] = adjustReason
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: auditAdminID(adminID), Action: audit.ActionRefundApprove,
		TargetType: "refund", TargetID: id.String(),
		Detail: audit.Change(
			map[string]any{"status": string(current.Status), "amount": current.Amount},
			after,
		),
	})
	return updated, nil
}

// RejectRefund 驳回退款：工单置 rejected。
func (uc *RefundTicketUsecase) RejectRefund(ctx context.Context, id uuid.UUID, rejectReason string, adminID uuid.UUID) (*RefundTicket, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	switch current.Status {
	case StatusPending, StatusProcessing, StatusRefundFailed:
	default:
		return nil, invalidRefundStatus("当前状态 %s 不允许驳回", current.Status)
	}
	rejectReason = strings.TrimSpace(rejectReason)
	if rejectReason == "" {
		return nil, invalidRefundParam("驳回原因不能为空")
	}
	if utf8.RuneCountInString(rejectReason) > maxRejectReasonLength {
		return nil, invalidRefundParam("驳回原因不能超过 %d 个字符", maxRejectReasonLength)
	}
	updated, err := uc.repo.RejectRefund(ctx, id, rejectReason, adminID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: auditAdminID(adminID), Action: audit.ActionRefundReject,
		TargetType: "refund", TargetID: id.String(),
		Detail: audit.Change(
			map[string]any{"status": string(current.Status)},
			map[string]any{"status": string(updated.Status), "reject_reason": rejectReason},
		),
	})
	return updated, nil
}

// FailRefund 标记退款失败（微信退款接口失败，可再次同意重试）。
func (uc *RefundTicketUsecase) FailRefund(ctx context.Context, id uuid.UUID, failReason string) (*RefundTicket, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != StatusApproved {
		return nil, invalidRefundStatus("当前状态 %s 不允许标记退款失败", current.Status)
	}
	reason := strings.TrimSpace(failReason)
	if utf8.RuneCountInString(reason) > maxFailReasonLength {
		return nil, invalidRefundParam("失败原因不能超过 %d 个字符", maxFailReasonLength)
	}
	var reasonPtr *string
	if reason != "" {
		reasonPtr = &reason
	}
	updated, err := uc.repo.FailRefund(ctx, id, reasonPtr, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	after := map[string]any{"status": string(updated.Status)}
	if reason != "" {
		after["fail_reason"] = reason
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRefundFail, "refund", id.String(),
		audit.Change(map[string]any{"status": string(current.Status)}, after)))
	return updated, nil
}

// CompleteRefund 完成退款（模拟微信退款成功回调）。
func (uc *RefundTicketUsecase) CompleteRefund(ctx context.Context, id uuid.UUID, refundID string) (*RefundTicket, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != StatusApproved {
		return nil, invalidRefundStatus("当前状态 %s 不允许完成退款", current.Status)
	}
	refundID = strings.TrimSpace(refundID)
	if refundID == "" {
		return nil, invalidRefundParam("refund_id 不能为空")
	}
	updated, err := uc.repo.CompleteRefund(ctx, id, refundID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRefundComplete, "refund", id.String(),
		audit.Change(
			map[string]any{"status": string(current.Status)},
			map[string]any{"status": string(updated.Status), "refund_id": refundID},
		)))
	return updated, nil
}

// generateTicketNo 生成 22 位工单号：TK + 14 位时间 + 6 位随机数字。
func generateTicketNo() (string, error) {
	const randomDigits = 6
	max := big.NewInt(10)
	var b strings.Builder
	b.WriteString("TK")
	b.WriteString(time.Now().Format("20060102150405"))
	for i := 0; i < randomDigits; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(byte('0' + n.Int64()))
	}
	return b.String(), nil
}
