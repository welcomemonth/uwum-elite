package service

import (
	"context"
	"io"
	"net/http"
	"strings"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	refundv1 "github.com/welcomemonth/uwum-elite/api/refund/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	refundbiz "github.com/welcomemonth/uwum-elite/internal/biz/refund"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertRefundTicket 将退款工单领域模型 DO 转换为接口返回的 DTO。
func convertRefundTicket(t *refundbiz.RefundTicket) *refundv1.RefundTicket {
	out := &refundv1.RefundTicket{
		Id:        t.ID.String(),
		TicketNo:  t.TicketNo,
		OrderId:   t.OrderID.String(),
		Reason:    t.Reason,
		Amount:    t.Amount,
		Status:    string(t.Status),
		HandledAt: conv.TimestampOrNil(t.HandledAt),
		CreatedAt: timestamppb.New(t.CreatedAt),
		UpdatedAt: timestamppb.New(t.UpdatedAt),
	}
	if t.Applicant != nil {
		out.Applicant = *t.Applicant
	}
	if t.HandlerID != nil {
		out.HandlerId = t.HandlerID.String()
	}
	if t.RejectReason != nil {
		out.RejectReason = *t.RejectReason
	}
	if t.CreatedByAdminID != nil {
		out.CreatedByAdminId = t.CreatedByAdminID.String()
	}
	if t.RefundID != nil {
		out.RefundId = *t.RefundID
	}
	return out
}

// parseRefundTicketID 将接口工单 ID 解析为 UUID，非法时返回领域错误。
func parseRefundTicketID(id string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(id, refundbiz.ErrInvalidRefundTicketID)
}

// currentAdminID 从上下文取当前管理员 ID。
func currentAdminID(ctx context.Context) uuid.UUID {
	if id := auth.AdminID(ctx); id != nil {
		return *id
	}
	return uuid.Nil
}

// RefundTicketService 是后台退款工单管理服务的传输层适配器。
type RefundTicketService struct {
	adminv1.UnimplementedRefundTicketServiceServer

	uc *refundbiz.RefundTicketUsecase
}

// NewRefundTicketService 构造退款工单后台服务。
func NewRefundTicketService(uc *refundbiz.RefundTicketUsecase) *RefundTicketService {
	return &RefundTicketService{uc: uc}
}

// ListRefundTickets 实现工单列表查询，支持 AIP 过滤、排序、分页。
func (s *RefundTicketService) ListRefundTickets(ctx context.Context, req *refundv1.ListRefundTicketsRequest) (*refundv1.RefundTicketSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("ticket_no", filtering.TypeString),
		filtering.DeclareIdent("order_id", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("created_by_admin_id", filtering.TypeString),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, err
	}
	filterStr := strings.TrimSpace(req.Filter)
	// 客服仅可查看自己登记的退款工单。
	if auth.AdminRole(ctx) == auth.AccessCS {
		adminID := auth.AdminID(ctx)
		if adminID == nil {
			return nil, auth.ErrUnauthenticated
		}
		own := `created_by_admin_id = "` + adminID.String() + `"`
		if filterStr == "" {
			filterStr = own
		} else {
			filterStr = "(" + filterStr + ") AND " + own
		}
	}
	filter, err := filtering.ParseFilterString(filterStr, declarations)
	if err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	orderBy, err := ordering.ParseOrderBy(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	list, err := s.uc.ListRefundTickets(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &refundv1.RefundTicketSet{RefundTickets: make([]*refundv1.RefundTicket, 0, len(list))}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, t := range list {
		set.RefundTickets = append(set.RefundTickets, convertRefundTicket(t))
	}
	return set, nil
}

// GetRefundTicket 实现工单详情查询。
func (s *RefundTicketService) GetRefundTicket(ctx context.Context, req *refundv1.GetRefundTicketRequest) (*refundv1.RefundTicket, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	id, err := parseRefundTicketID(req.Id)
	if err != nil {
		return nil, err
	}
	t, err := s.uc.GetRefundTicket(ctx, id)
	if err != nil {
		return nil, err
	}
	// 客服仅可查看自己登记的退款工单，越权按无权限处理。
	if auth.AdminRole(ctx) == auth.AccessCS {
		adminID := auth.AdminID(ctx)
		if adminID == nil || t.CreatedByAdminID == nil || *t.CreatedByAdminID != *adminID {
			return nil, auth.ErrPermissionDenied
		}
	}
	return convertRefundTicket(t), nil
}

// CreateRefundTicket 实现工单登记。
func (s *RefundTicketService) CreateRefundTicket(ctx context.Context, req *refundv1.CreateRefundTicketRequest) (*refundv1.RefundTicket, error) {
	if err := requireStaffWrite(ctx); err != nil {
		return nil, err
	}
	orderID, err := parseOrderID(req.OrderId)
	if err != nil {
		return nil, err
	}
	adminID := currentAdminID(ctx)
	created, err := s.uc.CreateRefundTicket(ctx, &refundbiz.RefundTicket{
		OrderID:          orderID,
		Reason:           req.Reason,
		Applicant:        conv.StringPtrOrNil(req.Applicant),
		Amount:           req.Amount,
		CreatedByAdminID: &adminID,
	})
	if err != nil {
		return nil, err
	}
	return convertRefundTicket(created), nil
}

// ApproveRefund 实现同意退款。
func (s *RefundTicketService) ApproveRefund(ctx context.Context, req *refundv1.ApproveRefundRequest) (*refundv1.RefundTicket, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRefundTicketID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.ApproveRefund(ctx, id, req.Amount, req.AdjustReason, currentAdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertRefundTicket(updated), nil
}

// RejectRefund 实现驳回退款。
func (s *RefundTicketService) RejectRefund(ctx context.Context, req *refundv1.RejectRefundRequest) (*refundv1.RefundTicket, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRefundTicketID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.RejectRefund(ctx, id, req.RejectReason, currentAdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertRefundTicket(updated), nil
}

// FailRefund 实现退款失败标记。
func (s *RefundTicketService) FailRefund(ctx context.Context, req *refundv1.FailRefundRequest) (*refundv1.RefundTicket, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRefundTicketID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.FailRefund(ctx, id, req.FailReason)
	if err != nil {
		return nil, err
	}
	return convertRefundTicket(updated), nil
}

// CompleteRefund 实现退款完成（后台模拟微信退款成功回调，仅 mock/dev 环境开放）。
func (s *RefundTicketService) CompleteRefund(ctx context.Context, req *refundv1.CompleteRefundRequest) (*refundv1.RefundTicket, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRefundTicketID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.CompleteRefund(ctx, id, req.RefundId)
	if err != nil {
		return nil, err
	}
	return convertRefundTicket(updated), nil
}

// WechatRefundNotifyHTTP 处理微信退款结果回调（免登录）：验签解密后按 refund_status
// 幂等推进工单/订单/报名/名额/佣金冲正；成功返回微信协议 {"code":"SUCCESS","message":"成功"}。
func (s *RefundTicketService) WechatRefundNotifyHTTP(ctx httpk.Context) error {
	r := ctx.Request()
	w := ctx.Response()
	r.Body = http.MaxBytesReader(w, r.Body, maxWechatNotifyBodyBytes)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil || len(strings.TrimSpace(string(rawBody))) == 0 {
		writeWechatNotifyResponse(w, http.StatusBadRequest, "FAIL", "回调报文为空或超出限制")
		return nil
	}
	if _, err := s.uc.HandleWechatRefundNotify(r.Context(), r.Header.Clone(), rawBody); err != nil {
		status := http.StatusInternalServerError
		message := "退款回调处理失败"
		switch {
		case kerrors.Is(err, refundbiz.ErrRefundNotifyRejected):
			status = http.StatusUnauthorized
			message = "签名验证失败"
		case kerrors.Is(err, refundbiz.ErrRefundAmountMismatch):
			message = "退款金额或订单信息不一致"
		case kerrors.Is(err, refundbiz.ErrRefundIDConflict):
			message = "微信退款单号不一致"
		}
		writeWechatNotifyResponse(w, status, "FAIL", message)
		return nil
	}
	writeWechatNotifyResponse(w, http.StatusOK, "SUCCESS", "成功")
	return nil
}
