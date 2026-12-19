package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	paymentv1 "github.com/welcomemonth/uwum-elite/api/payment/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertPayment 将支付流水领域模型 DO 转换为接口返回的 DTO。
func convertPayment(p *paybiz.Payment) *paymentv1.Payment {
	out := &paymentv1.Payment{
		Id:         p.ID.String(),
		OrderId:    p.OrderID.String(),
		Type:       p.Type,
		Amount:     p.Amount,
		Status:     p.Status,
		NotifiedAt: conv.TimestampOrNil(p.NotifiedAt),
		CreatedAt:  timestamppb.New(p.CreatedAt),
		UpdatedAt:  timestamppb.New(p.UpdatedAt),
	}
	if p.PrepayID != nil {
		out.PrepayId = *p.PrepayID
	}
	if p.TransactionID != nil {
		out.TransactionId = *p.TransactionID
	}
	if p.RefundID != nil {
		out.RefundId = *p.RefundID
	}
	if p.RawCallback != nil {
		out.RawCallback = *p.RawCallback
	}
	return out
}

// parsePaymentID 将接口流水 ID 解析为 UUID，非法时返回领域错误。
func parsePaymentID(id string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(id, paybiz.ErrInvalidPaymentID)
}

// PaymentService 是后台支付流水管理服务的传输层适配器。
type PaymentService struct {
	adminv1.UnimplementedPaymentServiceServer

	uc *paybiz.PaymentUsecase
}

// NewPaymentService 构造支付流水后台服务。
func NewPaymentService(uc *paybiz.PaymentUsecase) *PaymentService {
	return &PaymentService{uc: uc}
}

// ListPayments 实现流水列表查询，支持 AIP 过滤、排序、分页。
func (s *PaymentService) ListPayments(ctx context.Context, req *paymentv1.ListPaymentsRequest) (*paymentv1.PaymentSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("order_id", filtering.TypeString),
		filtering.DeclareIdent("type", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("transaction_id", filtering.TypeString),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, err
	}
	filter, err := filtering.ParseFilter(req, declarations)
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
	list, err := s.uc.ListPayments(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &paymentv1.PaymentSet{Payments: make([]*paymentv1.Payment, 0, len(list))}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, p := range list {
		set.Payments = append(set.Payments, convertPayment(p))
	}
	return set, nil
}

// GetPayment 实现流水详情查询。
func (s *PaymentService) GetPayment(ctx context.Context, req *paymentv1.GetPaymentRequest) (*paymentv1.Payment, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	id, err := parsePaymentID(req.Id)
	if err != nil {
		return nil, err
	}
	p, err := s.uc.GetPayment(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPayment(p), nil
}

// PrepayOrder 对已创建订单发起微信 JSAPI 预下单并返回调起支付参数。
func (s *PaymentService) PrepayOrder(ctx context.Context, req *paymentv1.PrepayOrderRequest) (*paymentv1.PrepayOrderResponse, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	orderID, err := parseOrderID(req.GetOrderId())
	if err != nil {
		return nil, err
	}
	result, err := s.uc.PrepayOrder(ctx, orderID, req.GetRequestId())
	if err != nil {
		return nil, err
	}
	var payParams *paymentv1.PayParams
	if result.PayParams != nil {
		payParams = &paymentv1.PayParams{
			AppId:     result.PayParams.AppID,
			TimeStamp: result.PayParams.TimeStamp,
			NonceStr:  result.PayParams.NonceStr,
			Package:   result.PayParams.Package,
			SignType:  result.PayParams.SignType,
			PaySign:   result.PayParams.PaySign,
		}
	}
	return &paymentv1.PrepayOrderResponse{
		OrderId:    result.OrderID.String(),
		OrderNo:    result.OrderNo,
		PrepayId:   result.PrepayID,
		PayParams:  payParams,
		Reused:     result.Reused,
		TimeExpire: conv.TimestampOrNil(result.TimeExpire),
	}, nil
}

// QueryPaymentOrder 按订单向微信查单，返回本地与微信侧支付状态（供 T14 结账复用）。
func (s *PaymentService) QueryPaymentOrder(ctx context.Context, req *paymentv1.QueryPaymentOrderRequest) (*paymentv1.QueryPaymentOrderResponse, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	orderID, err := parseOrderID(req.GetOrderId())
	if err != nil {
		return nil, err
	}
	q, err := s.uc.QueryPaymentOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	return &paymentv1.QueryPaymentOrderResponse{
		OrderId:        q.OrderID.String(),
		OrderNo:        q.OrderNo,
		OrderStatus:    string(q.OrderStatus),
		TradeState:     q.TradeState,
		TradeStateDesc: q.TradeStateDesc,
		TransactionId:  q.TransactionID,
		AmountTotal:    q.AmountTotal,
		PayerOpenId:    q.PayerOpenID,
		WechatPaid:     q.WechatPaid,
		LocalPaid:      q.LocalPaid,
		Settled:        q.Settled,
	}, nil
}

// NotifyPayment 实现支付结果回调入账。
func (s *PaymentService) NotifyPayment(ctx context.Context, req *paymentv1.NotifyPaymentRequest) (*paymentv1.Payment, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	orderID, err := parseOrderID(req.OrderId)
	if err != nil {
		return nil, err
	}
	do := &paybiz.Payment{
		OrderID:     orderID,
		Type:        paybiz.TypePay,
		Amount:      req.Amount,
		Status:      req.Status,
		PrepayID:    conv.StringPtrOrNil(req.PrepayId),
		RawCallback: conv.StringPtrOrNil(req.RawCallback),
	}
	if req.TransactionId != "" {
		txID := req.TransactionId
		do.TransactionID = &txID
	}
	payment, err := s.uc.NotifyPayment(ctx, do)
	if err != nil {
		return nil, err
	}
	return convertPayment(payment), nil
}

const maxWechatNotifyBodyBytes = 1 << 20

func writeWechatNotifyResponse(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": message})
}

// WechatPayNotifyHTTP 处理微信支付结果回调（免登录）：校验签名/解密/金额，
// 完成幂等结账或关闭取消；成功返回微信协议 {"code":"SUCCESS","message":"成功"}。
func (s *PaymentService) WechatPayNotifyHTTP(ctx httpk.Context) error {
	r := ctx.Request()
	w := ctx.Response()
	r.Body = http.MaxBytesReader(w, r.Body, maxWechatNotifyBodyBytes)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil || len(strings.TrimSpace(string(rawBody))) == 0 {
		writeWechatNotifyResponse(w, http.StatusBadRequest, "FAIL", "回调报文为空或超出限制")
		return nil
	}
	if _, err := s.uc.HandleWechatPayNotify(r.Context(), r.Header.Clone(), rawBody); err != nil {
		status := http.StatusInternalServerError
		message := "支付回调处理失败"
		switch {
		case kerrors.Is(err, paybiz.ErrPaymentNotifyRejected):
			status = http.StatusUnauthorized
			message = "签名验证失败"
		case kerrors.Is(err, paybiz.ErrPaymentAmountMismatch):
			message = "支付金额与订单金额不一致"
		}
		writeWechatNotifyResponse(w, status, "FAIL", message)
		return nil
	}
	writeWechatNotifyResponse(w, http.StatusOK, "SUCCESS", "成功")
	return nil
}
