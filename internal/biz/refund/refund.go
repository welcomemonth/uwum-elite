package refund

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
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
	RefundID         *string
	CreatedByAdminID *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// RefundCandidate 是可申请退款的已支付选手（报名单 + 订单）。
type RefundCandidate struct {
	RegistrationID uuid.UUID
	EventID        uuid.UUID
	GroupID        uuid.UUID
	Level          string
	DanceType      string
	PlayerID       uuid.UUID
	PlayerName     string
	PlayerNo       string
	OrderID        uuid.UUID
	OrderNo        string
	PaidAmount     int64
	ContactPhone   *string
}

// RefundTicketRepo 是退款工单的持久化接口，由 data 层实现。
type RefundTicketRepo interface {
	ListRefundCandidates(context.Context, uuid.UUID) ([]*RefundCandidate, error)
	FindByID(context.Context, uuid.UUID) (*RefundTicket, error)
	FindByTicketNo(context.Context, string) (*RefundTicket, error)
	FindOpenByOrder(context.Context, uuid.UUID) (*RefundTicket, error)
	ListRefundTickets(context.Context, ...biz.ListOption) ([]*RefundTicket, error)
	CreateRefundTicket(context.Context, *RefundTicket) (*RefundTicket, error)
	ApproveRefund(context.Context, uuid.UUID, int64, uuid.UUID, time.Time) (*RefundTicket, error)
	RejectRefund(context.Context, uuid.UUID, string, uuid.UUID, time.Time) (*RefundTicket, error)
	FailRefund(context.Context, uuid.UUID, *string, time.Time) (*RefundTicket, error)
	// AttachRefundID 持久化微信退款单号（同一工单重复写入相同单号幂等，不同单号返回冲突）。
	AttachRefundID(context.Context, uuid.UUID, string, time.Time) (*RefundTicket, error)
	// CompleteRefund 在同一事务内完成：工单 refunded、订单 refunded、
	// 关联报名单 withdrawn 并释放名额、写入/补齐 type=refund 支付流水与佣金冲正；
	// 已退款且退款单号一致时幂等返回 created=false。
	CompleteRefund(ctx context.Context, id uuid.UUID, refundID string, rawCallback *string, now time.Time) (*RefundTicket, bool, error)
	// FailRefundFromNotify 处理退款回调 CLOSED/ABNORMAL：工单 refund_failed、订单回退 paid、
	// 退款流水置 failed；若退款已成功则忽略失败通知，重复通知幂等返回 changed=false。
	FailRefundFromNotify(ctx context.Context, id uuid.UUID, refundID string, rawCallback *string, now time.Time) (*RefundTicket, bool, error)
	// ListRefundWatchdogCandidates 查询超时未回调的退款工单（processing/approved 且
	// handled_at <= cutoff；handled_at 为空时按 updated_at <= cutoff），供退款看门狗查单。
	ListRefundWatchdogCandidates(ctx context.Context, cutoff time.Time, limit int) ([]*RefundTicket, error)
}

// RefundOptions 是退款相关的静态配置（由 data 层从环境变量装配）。
type RefundOptions struct {
	// NotifyURL 是微信退款结果回调地址；为空时由网关使用其配置默认值。
	NotifyURL string
	// AllowMockComplete 表示是否允许后台模拟退款完成入口（仅 WECHAT_PAY_MOCK=1 或 APP_ENV=dev 时开放）。
	AllowMockComplete bool
	// SkipMockWatchdog 表示 mock 网关下跳过退款看门狗（无真实退款单；测试/联调可显式开启）。
	SkipMockWatchdog bool
}

// WechatRefundNotifyResult 是微信退款回调处理结果。
type WechatRefundNotifyResult struct {
	TicketID     uuid.UUID
	TicketNo     string
	RefundID     string
	RefundStatus string
	Duplicate    bool
	Settled      bool
	Failed       bool
}

// RefundTicketUsecase 负责退款工单的业务规则与状态流转。
type RefundTicketUsecase struct {
	repo     RefundTicketRepo
	orders   orderbiz.OrderRepo
	gateway  wechatpay.RefundGateway
	options  RefundOptions
	recorder audit.Recorder
	logger   *slog.Logger
}

// NewRefundTicketUsecase 创建退款工单用例。
func NewRefundTicketUsecase(
	repo RefundTicketRepo,
	orders orderbiz.OrderRepo,
	gateway wechatpay.RefundGateway,
	options RefundOptions,
	recorder audit.Recorder,
	logger *slog.Logger,
) *RefundTicketUsecase {
	return &RefundTicketUsecase{
		repo: repo, orders: orders, gateway: gateway,
		options: options, recorder: recorder, logger: logger,
	}
}

func (uc *RefundTicketUsecase) log() *slog.Logger {
	if uc.logger != nil {
		return uc.logger
	}
	return slog.Default()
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

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

// ListRefundCandidates 查询指定赛事下可申请退款的已支付选手（过滤已存在未完退款工单的订单）。
func (uc *RefundTicketUsecase) ListRefundCandidates(ctx context.Context, eventID uuid.UUID, keyword string) ([]*RefundCandidate, error) {
	if eventID == uuid.Nil {
		return nil, invalidRefundParam("event_id 不能为空")
	}
	list, err := uc.repo.ListRefundCandidates(ctx, eventID)
	if err != nil {
		return nil, err
	}
	keyword = strings.ToLower(strings.TrimSpace(keyword))
	if keyword == "" {
		return list, nil
	}
	out := make([]*RefundCandidate, 0, len(list))
	for _, c := range list {
		if strings.Contains(strings.ToLower(c.PlayerName), keyword) ||
			strings.Contains(strings.ToLower(c.PlayerNo), keyword) ||
			strings.Contains(strings.ToLower(c.OrderNo), keyword) ||
			(c.ContactPhone != nil && strings.Contains(*c.ContactPhone, keyword)) {
			out = append(out, c)
		}
	}
	return out, nil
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
	t.RefundID = nil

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

// ApproveRefund 同意退款：校验金额后工单置 approved、订单置 refunding，
// 调用微信退款网关（out_refund_no=工单号，重试复用同一单号幂等）并持久化 refund_id；
// 网关调用失败时工单置 refund_failed、订单回退 paid 以支持重试。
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
	if uc.gateway == nil {
		cause := fmt.Errorf("微信退款网关未配置")
		uc.failAfterGatewayError(ctx, id, updated, cause)
		return nil, ErrRefundGatewayFailed.WithCause(cause)
	}
	res, err := uc.gateway.Refund(ctx, &wechatpay.RefundRequest{
		OutTradeNo:  order.OrderNo,
		OutRefundNo: updated.TicketNo,
		Amount:      order.Amount,
		Refund:      updated.Amount,
		Reason:      updated.Reason,
		NotifyURL:   uc.options.NotifyURL,
	})
	if err != nil {
		uc.failAfterGatewayError(ctx, id, updated, err)
		return nil, ErrRefundGatewayFailed.WithCause(err)
	}
	if res == nil || strings.TrimSpace(res.RefundID) == "" ||
		(strings.TrimSpace(res.OutRefundNo) != "" && strings.TrimSpace(res.OutRefundNo) != updated.TicketNo) {
		cause := fmt.Errorf("微信退款返回缺少 refund_id 或 out_refund_no 不匹配")
		uc.failAfterGatewayError(ctx, id, updated, cause)
		return nil, ErrRefundGatewayFailed.WithCause(cause)
	}
	refundID := strings.TrimSpace(res.RefundID)
	updated, err = uc.repo.AttachRefundID(ctx, id, refundID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	after := map[string]any{
		"status": string(updated.Status), "amount": updated.Amount, "refund_id": refundID,
	}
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
	uc.log().InfoContext(ctx, "退款已提交微信受理",
		slog.String("event", "refund.initiated"),
		slog.String("ticket_no", updated.TicketNo),
		slog.String("order_no", order.OrderNo),
		slog.String("refund_id", refundID),
		slog.Int64("amount", updated.Amount),
	)
	return updated, nil
}

// failAfterGatewayError 在网关调用失败时回退工单与订单状态并记录日志。
func (uc *RefundTicketUsecase) failAfterGatewayError(ctx context.Context, id uuid.UUID, ticket *RefundTicket, cause error) {
	reason := truncateRunes(cause.Error(), maxFailReasonLength)
	if _, err := uc.FailRefund(ctx, id, reason); err != nil {
		uc.log().ErrorContext(ctx, "退款失败状态回退落库失败",
			slog.String("event", "refund.rollback_failed"),
			slog.String("ticket_id", id.String()),
			slog.String("error", err.Error()),
		)
	}
	uc.log().InfoContext(ctx, "微信退款申请失败",
		slog.String("event", "refund.failed"),
		slog.String("ticket_no", ticket.TicketNo),
		slog.String("refund_id", ""),
		slog.String("status", string(StatusRefundFailed)),
		slog.String("error", cause.Error()),
	)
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

// CompleteRefund 完成退款（后台模拟微信退款成功回调，仅 mock/dev 环境开放）。
func (uc *RefundTicketUsecase) CompleteRefund(ctx context.Context, id uuid.UUID, refundID string) (*RefundTicket, error) {
	if !uc.options.AllowMockComplete {
		return nil, ErrRefundMockCompleteDisabled
	}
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
	if current.RefundID != nil && strings.TrimSpace(*current.RefundID) != "" &&
		strings.TrimSpace(*current.RefundID) != refundID {
		return nil, invalidRefundParam("refund_id 与已受理的微信退款单号不一致")
	}
	updated, _, err := uc.repo.CompleteRefund(ctx, id, refundID, nil, time.Now().UTC())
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

// HandleWechatRefundNotify 处理微信退款结果回调：
// 验签解密 → 匹配工单与金额 → 按 refund_status 幂等推进
// SUCCESS 完成退款（联动佣金冲正）/ CLOSED·ABNORMAL 回退可重试 / PROCESSING 仅确认。
func (uc *RefundTicketUsecase) HandleWechatRefundNotify(
	ctx context.Context,
	headers http.Header,
	rawBody []byte,
) (*WechatRefundNotifyResult, error) {
	if uc.gateway == nil {
		return nil, ErrRefundGatewayFailed.WithCause(fmt.Errorf("退款网关未配置"))
	}
	env, err := uc.gateway.VerifyAndDecryptNotify(headers, rawBody)
	if err != nil {
		uc.log().WarnContext(ctx, "退款回调验签被拒绝",
			slog.String("event", "refund.notify_rejected"),
			slog.String("error", err.Error()),
		)
		return nil, ErrRefundNotifyRejected.WithCause(err)
	}
	data, err := env.RefundResource()
	if err != nil {
		uc.log().WarnContext(ctx, "退款回调内容解析失败",
			slog.String("event", "refund.notify_rejected"),
			slog.String("error", err.Error()),
		)
		return nil, ErrRefundNotifyRejected.WithCause(err)
	}
	outRefundNo := strings.TrimSpace(data.OutRefundNo)
	refundID := strings.TrimSpace(data.RefundID)
	status := strings.ToUpper(strings.TrimSpace(data.RefundStatus))
	if outRefundNo == "" || refundID == "" || status == "" {
		payloadErr := fmt.Errorf("退款回调缺少 out_refund_no、refund_id 或 refund_status")
		uc.log().WarnContext(ctx, "退款回调字段缺失",
			slog.String("event", "refund.notify_rejected"),
			slog.String("error", payloadErr.Error()),
		)
		return nil, ErrRefundNotifyRejected.WithCause(payloadErr)
	}
	result := &WechatRefundNotifyResult{RefundID: refundID, RefundStatus: status}
	logFailed := func(ticketNo string, cause error) {
		uc.log().ErrorContext(ctx, "退款回调处理失败",
			slog.String("event", "refund.notify_failed"),
			slog.String("ticket_no", ticketNo),
			slog.String("refund_id", refundID),
			slog.String("error", cause.Error()),
		)
	}

	ticket, err := uc.repo.FindByTicketNo(ctx, outRefundNo)
	if err != nil {
		if errors.Is(err, ErrRefundTicketNotFound) {
			uc.log().WarnContext(ctx, "退款回调对应工单不存在",
				slog.String("event", "refund.ticket_missing"),
				slog.String("out_refund_no", outRefundNo),
				slog.String("refund_id", refundID),
			)
		} else {
			logFailed(outRefundNo, err)
		}
		return nil, err
	}
	result.TicketID = ticket.ID
	result.TicketNo = ticket.TicketNo
	if ticket.RefundID != nil && strings.TrimSpace(*ticket.RefundID) != "" &&
		strings.TrimSpace(*ticket.RefundID) != refundID {
		cause := fmt.Errorf("工单已持久化退款单号 %s，回调单号 %s 不一致", *ticket.RefundID, refundID)
		logFailed(ticket.TicketNo, cause)
		return nil, ErrRefundIDConflict.WithCause(cause)
	}
	order, err := uc.orders.FindByID(ctx, ticket.OrderID)
	if err != nil {
		logFailed(ticket.TicketNo, err)
		return nil, err
	}
	if outTradeNo := strings.TrimSpace(data.OutTradeNo); outTradeNo != "" && outTradeNo != order.OrderNo {
		cause := fmt.Errorf("回调 out_trade_no=%s 与订单号 %s 不一致", outTradeNo, order.OrderNo)
		logFailed(ticket.TicketNo, cause)
		return nil, ErrRefundAmountMismatch.WithCause(cause)
	}
	if data.Amount == nil {
		cause := fmt.Errorf("退款回调缺少金额信息")
		logFailed(ticket.TicketNo, cause)
		return nil, ErrRefundAmountMismatch.WithCause(cause)
	}
	if data.Amount.Refund != ticket.Amount ||
		(data.Amount.Total != 0 && data.Amount.Total != order.Amount) {
		cause := fmt.Errorf("退款金额不一致：工单退款 %d/订单 %d，回调退款 %d/总额 %d",
			ticket.Amount, order.Amount, data.Amount.Refund, data.Amount.Total)
		logFailed(ticket.TicketNo, cause)
		return nil, ErrRefundAmountMismatch.WithCause(cause)
	}
	callbackRaw := env.RawBody
	if len(callbackRaw) == 0 {
		callbackRaw = rawBody
	}
	rawCallback := string(callbackRaw)
	now := time.Now().UTC()

	switch status {
	case wechatpay.RefundStatusSuccess:
		updated, created, err := uc.repo.CompleteRefund(ctx, ticket.ID, refundID, &rawCallback, now)
		if err != nil {
			// 并发重复回调可能因唯一约束冲突落败：回查工单若已按同一退款单号完成则按幂等处理
			if fresh, ferr := uc.repo.FindByID(ctx, ticket.ID); ferr == nil &&
				fresh.Status == StatusRefunded && fresh.RefundID != nil &&
				strings.TrimSpace(*fresh.RefundID) == refundID {
				result.Duplicate = true
				return result, nil
			}
			logFailed(ticket.TicketNo, err)
			return nil, err
		}
		if !created {
			result.Duplicate = true
			return result, nil
		}
		result.Settled = true
		uc.log().InfoContext(ctx, "退款成功已结账",
			slog.String("event", "refund.settled"),
			slog.String("ticket_no", updated.TicketNo),
			slog.String("order_no", order.OrderNo),
			slog.String("refund_id", refundID),
			slog.Int64("amount", updated.Amount),
		)
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRefundNotify, "refund", ticket.ID.String(),
			audit.Change(
				map[string]any{"status": string(ticket.Status), "refund_id": refundID},
				map[string]any{"status": string(updated.Status), "refund_id": refundID, "source": "callback"},
			)))

	case wechatpay.RefundStatusClosed, wechatpay.RefundStatusAbnormal:
		updated, changed, err := uc.repo.FailRefundFromNotify(ctx, ticket.ID, refundID, &rawCallback, now)
		if err != nil {
			logFailed(ticket.TicketNo, err)
			return nil, err
		}
		if !changed {
			result.Duplicate = true
			return result, nil
		}
		result.Failed = true
		uc.log().InfoContext(ctx, "退款关闭或异常",
			slog.String("event", "refund.failed"),
			slog.String("ticket_no", updated.TicketNo),
			slog.String("order_no", order.OrderNo),
			slog.String("refund_id", refundID),
			slog.String("status", status),
		)
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRefundNotify, "refund", ticket.ID.String(),
			audit.Change(
				map[string]any{"status": string(ticket.Status), "refund_id": refundID},
				map[string]any{"status": string(updated.Status), "refund_id": refundID, "wechat_status": status, "source": "callback"},
			)))

	case wechatpay.RefundStatusProcessing:
		// 受理中：仅在申请时未落库 refund_id 的情况下做补偿持久化
		if ticket.RefundID == nil || strings.TrimSpace(*ticket.RefundID) == "" {
			if _, err := uc.repo.AttachRefundID(ctx, ticket.ID, refundID, now); err != nil {
				logFailed(ticket.TicketNo, err)
				return nil, err
			}
		}
		return result, nil

	default:
		uc.log().WarnContext(ctx, "未知退款状态",
			slog.String("event", "refund.status_unknown"),
			slog.String("refund_id", refundID),
			slog.String("status", status),
		)
		return result, nil
	}
	return result, nil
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
