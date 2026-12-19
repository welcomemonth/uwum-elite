package payment

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// PrepayOptions 是预下单相关的静态配置（由 data 层从环境变量装配）。
type PrepayOptions struct {
	// NotifyURL 是微信支付结果回调地址；为空时由网关使用其配置默认值。
	NotifyURL string
	// AllowMockNotify 表示是否允许后台模拟支付回调入口（仅 WECHAT_PAY_MOCK=1 或 APP_ENV=dev 时开放）。
	AllowMockNotify bool
}

// PayerResolver 解析订单付款人的微信小程序 openid，由 data 层实现。
type PayerResolver interface {
	ResolveOrderOpenID(ctx context.Context, order *orderbiz.Order) (string, error)
}

// PrepayResult 是 JSAPI 预下单结果。
type PrepayResult struct {
	OrderID    uuid.UUID
	OrderNo    string
	PrepayID   string
	PayParams  *wechatpay.PayParams
	Reused     bool
	TimeExpire *time.Time
}

// PaymentOrderQuery 是按订单向微信查单的结果。
type PaymentOrderQuery struct {
	OrderID        uuid.UUID
	OrderNo        string
	OrderStatus    orderbiz.OrderStatus
	TradeState     string
	TradeStateDesc string
	TransactionID  string
	AmountTotal    int64
	PayerOpenID    string
	WechatPaid     bool
	LocalPaid      bool
	Settled        bool
	TimeExpire     *time.Time
}

// PrepayOrder 对已创建的待支付订单发起微信 JSAPI 预下单：
//   - 订单状态必须为 pending_payment，已支付/已取消/已退款拒绝；
//   - 订单已过期（expire_at <= now）时先向微信查单，确认未支付才系统取消并返回 PAYMENT_ORDER_EXPIRED，
//     若微信侧已支付则不取消订单，避免「钱已扣但本地取消」；
//   - 已持久化未过期的 prepay_id 直接复用（调用网关 PayParams 重新生成调起参数），不重复向微信下单；
//   - 新下单后条件持久化到 orders.prepay_id，并发场景以先写入者为准；
//   - 幂等以 order_id 为键（request_id 可选用于审计与调用方追踪），重复调用返回一致 prepay_id。
func (uc *PaymentUsecase) PrepayOrder(ctx context.Context, orderID uuid.UUID, requestID string) (*PrepayResult, error) {
	if orderID == uuid.Nil {
		return nil, invalidPaymentParam("order_id 不能为空")
	}
	requestID = strings.TrimSpace(requestID)
	if uc.gateway == nil {
		return nil, ErrPaymentGatewayFailed.WithCause(errors.New("支付网关未配置"))
	}

	// 单进程内按订单串行化，避免并发重复向微信下单
	uc.prepayMu.Lock()
	defer uc.prepayMu.Unlock()

	order, err := uc.orders.FindByID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if order.Status != orderbiz.StatusPendingPayment {
		return nil, ErrInvalidPaymentStatus
	}

	now := time.Now().UTC()
	if order.ExpireAt != nil && !now.Before(*order.ExpireAt) {
		return nil, uc.handleExpiredOrder(ctx, order, now)
	}

	// 复用未过期的 prepay_id：重新生成调起支付参数；
	// prepay_id 超过 TTL 时重新向微信预下单并替换旧值。
	stalePrepayID := ""
	if order.PrepayID != nil {
		if prepayID := strings.TrimSpace(*order.PrepayID); prepayID != "" {
			if prepayIDExpired(order, now) {
				stalePrepayID = prepayID
			} else {
				params, err := uc.gateway.PayParams(ctx, prepayID)
				if err != nil {
					return nil, gatewayFailure("生成调起支付参数", err)
				}
				return &PrepayResult{
					OrderID:    order.ID,
					OrderNo:    order.OrderNo,
					PrepayID:   prepayID,
					PayParams:  params,
					Reused:     true,
					TimeExpire: order.ExpireAt,
				}, nil
			}
		}
	}

	if order.Amount <= 0 {
		return nil, invalidPaymentParam("订单金额必须大于 0")
	}
	if uc.payer == nil {
		return nil, ErrPaymentOpenIDMissing
	}
	openID, err := uc.payer.ResolveOrderOpenID(ctx, order)
	if err != nil {
		return nil, err
	}
	openID = strings.TrimSpace(openID)
	if openID == "" {
		return nil, ErrPaymentOpenIDMissing
	}

	var timeExpire time.Time
	if order.ExpireAt != nil {
		timeExpire = *order.ExpireAt
	}
	resp, err := uc.gateway.Prepay(ctx, &wechatpay.PrepayRequest{
		OutTradeNo:  order.OrderNo,
		Description: prepayDescription(order),
		Amount:      order.Amount,
		OpenID:      openID,
		NotifyURL:   uc.options.NotifyURL,
		TimeExpire:  timeExpire,
	})
	if err != nil {
		return nil, gatewayFailure("预下单", err)
	}
	if resp == nil || strings.TrimSpace(resp.PrepayID) == "" {
		return nil, ErrPaymentGatewayFailed.WithCause(errors.New("网关返回空 prepay_id"))
	}
	prepayID := strings.TrimSpace(resp.PrepayID)

	var stored string
	var saved bool
	if stalePrepayID != "" {
		stored, saved, err = uc.orders.RefreshPrepayID(ctx, order.ID, stalePrepayID, prepayID)
	} else {
		stored, saved, err = uc.orders.SetPrepayID(ctx, order.ID, prepayID)
	}
	if err != nil {
		if errors.Is(err, orderbiz.ErrOrderNotFound) {
			return nil, err
		}
		if errors.Is(err, orderbiz.ErrInvalidOrderStatus) {
			return nil, ErrInvalidPaymentStatus
		}
		return nil, err
	}
	stored = strings.TrimSpace(stored)
	reused := !saved || stored != prepayID
	params := resp.PayParams
	if reused || params == nil {
		params, err = uc.gateway.PayParams(ctx, stored)
		if err != nil {
			return nil, gatewayFailure("生成调起支付参数", err)
		}
	}
	if saved {
		detail := map[string]any{
			"order_id": order.ID.String(), "order_no": order.OrderNo,
			"prepay_id": stored, "amount": order.Amount,
		}
		if stalePrepayID != "" {
			detail["refreshed"] = true
		}
		if requestID != "" {
			detail["request_id"] = requestID
		}
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionPaymentPrepay, "order", order.ID.String(),
			audit.Change(nil, detail)))
	}
	return &PrepayResult{
		OrderID:    order.ID,
		OrderNo:    order.OrderNo,
		PrepayID:   stored,
		PayParams:  params,
		Reused:     reused,
		TimeExpire: order.ExpireAt,
	}, nil
}

// handleExpiredOrder 处理已过期订单：先查微信确认未支付再取消，已支付则不取消。
func (uc *PaymentUsecase) handleExpiredOrder(ctx context.Context, order *orderbiz.Order, now time.Time) error {
	q, err := uc.gateway.QueryOrder(ctx, order.OrderNo)
	if err != nil && !wechatpay.IsAPIErrorCode(err, wechatpay.APIErrorCodeOrderNotFound) {
		return gatewayFailure("查询订单", err)
	}
	if err == nil && q != nil && q.TradeState == wechatpay.TradeStateSuccess {
		// 微信侧已支付：不取消订单，交由 T14 结账/回调修正本地状态
		return ErrInvalidPaymentStatus.WithCause(errors.New("订单已过期但微信侧已支付，请查询订单状态"))
	}
	reason := orderbiz.CancelReasonSystem
	canceled, canceledRegs, cerr := uc.orders.CancelOrderWithRegistrations(ctx, order.ID, &reason, now)
	if cerr != nil && !errors.Is(cerr, orderbiz.ErrInvalidOrderStatus) {
		return cerr
	}
	if cerr == nil {
		after := map[string]any{
			"status":        string(canceled.Status),
			"cancel_reason": reason,
		}
		if len(canceledRegs) > 0 {
			ids := make([]string, 0, len(canceledRegs))
			for _, id := range canceledRegs {
				ids = append(ids, id.String())
			}
			after["canceled_registration_ids"] = ids
		}
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionOrderCancel, "order", order.ID.String(),
			audit.Change(
				map[string]any{"status": string(order.Status)},
				after,
			)))
	}
	return ErrPaymentOrderExpired
}

// prepayIDTTL 是微信 prepay_id 的复用有效期（微信侧通常为 2 小时）。
const prepayIDTTL = 2 * time.Hour

// prepayIDExpired 判断持久化的 prepay_id 是否已超过可复用有效期（以订单 prepay_id 写入时间 updated_at 近似）。
func prepayIDExpired(order *orderbiz.Order, now time.Time) bool {
	if order == nil || order.PrepayID == nil || strings.TrimSpace(*order.PrepayID) == "" || order.UpdatedAt.IsZero() {
		return false
	}
	return !now.Before(order.UpdatedAt.Add(prepayIDTTL))
}

// QueryPaymentOrder 按订单向微信查单（供后台与 T14 结账复用）：
// 返回微信交易状态与本地订单状态；T13 只做状态回传，真实结账事务由 T14 接入。
func (uc *PaymentUsecase) QueryPaymentOrder(ctx context.Context, orderID uuid.UUID) (*PaymentOrderQuery, error) {
	if orderID == uuid.Nil {
		return nil, invalidPaymentParam("order_id 不能为空")
	}
	if uc.gateway == nil {
		return nil, ErrPaymentGatewayFailed.WithCause(errors.New("支付网关未配置"))
	}
	order, err := uc.orders.FindByID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	out := &PaymentOrderQuery{
		OrderID:     order.ID,
		OrderNo:     order.OrderNo,
		OrderStatus: order.Status,
		TradeState:  wechatpay.TradeStateNotPay,
		TimeExpire:  order.ExpireAt,
	}
	q, err := uc.gateway.QueryOrder(ctx, order.OrderNo)
	switch {
	case err == nil && q != nil:
		out.TradeState = q.TradeState
		out.TradeStateDesc = q.TradeStateDesc
		out.TransactionID = q.TransactionID
		out.AmountTotal = q.AmountTotal
		out.PayerOpenID = q.PayerOpenID
	case err == nil:
		return nil, ErrPaymentGatewayFailed.WithCause(errors.New("网关返回空查单结果"))
	case wechatpay.IsAPIErrorCode(err, wechatpay.APIErrorCodeOrderNotFound):
		// 微信侧尚无该订单：按未支付处理
		out.TradeState = wechatpay.TradeStateNotPay
		out.TradeStateDesc = "微信侧未创建订单"
	default:
		return nil, gatewayFailure("查询订单", err)
	}
	out.WechatPaid = out.TradeState == wechatpay.TradeStateSuccess
	out.LocalPaid = order.Status == orderbiz.StatusPaid
	if out.WechatPaid && !out.LocalPaid {
		// 查单命中 SUCCESS：执行与回调一致的幂等结账事务（流水/订单/报名/佣金余额同一事务）
		if err := uc.settleQueriedOrder(ctx, order, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// settleQueriedOrder 将微信查单命中的 SUCCESS 结果幂等结账（供后台查单与超时回收复用）。
func (uc *PaymentUsecase) settleQueriedOrder(ctx context.Context, order *orderbiz.Order, out *PaymentOrderQuery) error {
	if out.AmountTotal != order.Amount {
		uc.logAmountMismatch(ctx, order.OrderNo, out.TransactionID, order.Amount, out.AmountTotal)
		return ErrPaymentAmountMismatch.WithCause(errors.New("查单金额与订单金额不一致"))
	}
	txID := strings.TrimSpace(out.TransactionID)
	if txID == "" {
		err := ErrPaymentGatewayFailed.WithCause(errors.New("查单结果缺少 transaction_id"))
		uc.logNotifyFailed(ctx, order.OrderNo, out.TransactionID, err)
		return err
	}
	if order.Status != orderbiz.StatusPendingPayment {
		err := ErrInvalidPaymentStatus.WithCause(errors.New("订单当前状态不允许结账"))
		uc.logNotifyFailed(ctx, order.OrderNo, txID, err)
		return err
	}
	now := time.Now().UTC()
	_, created, err := uc.repo.RecordPayment(ctx, &Payment{
		OrderID:       order.ID,
		Type:          TypePay,
		PrepayID:      order.PrepayID,
		TransactionID: &txID,
		Amount:        out.AmountTotal,
		Status:        StatusSuccess,
		NotifiedAt:    &now,
	}, now)
	if err != nil {
		if errors.Is(err, ErrPaymentTransactionDuplicate) {
			if existing, ferr := uc.repo.FindByTransactionID(ctx, txID); ferr == nil && existing != nil {
				out.Settled = true
				out.LocalPaid = true
				out.OrderStatus = orderbiz.StatusPaid
				return nil
			}
		}
		uc.logNotifyFailed(ctx, order.OrderNo, txID, err)
		return err
	}
	if created {
		out.Settled = true
		uc.callbackLogger().InfoContext(ctx, "支付成功已结账",
			slog.String("event", "payment.settled"),
			slog.String("order_no", order.OrderNo),
			slog.String("transaction_id", txID),
			slog.Int64("amount", out.AmountTotal),
			slog.String("registration_id", firstRegistrationID(order)),
			slog.String("source", "query"),
		)
	}
	out.LocalPaid = true
	out.OrderStatus = orderbiz.StatusPaid
	return nil
}

// gatewayFailure 将微信支付网关错误包装为统一领域错误并保留 cause 便于排查。
func gatewayFailure(_ string, cause error) error {
	return ErrPaymentGatewayFailed.WithCause(cause)
}

// prepayDescription 生成微信预下单商品描述（最长 127 字节）。
func prepayDescription(o *orderbiz.Order) string {
	name := ""
	for _, it := range o.Items {
		if it == nil {
			continue
		}
		if v := strings.TrimSpace(it.NameSnapshot); v != "" {
			name = v
			break
		}
	}
	if name == "" {
		name = "订单支付"
	}
	desc := "优舞盟-" + name
	for len([]byte(desc)) > 127 {
		runes := []rune(desc)
		if len(runes) <= 1 {
			break
		}
		desc = string(runes[:len(runes)-1])
	}
	return desc
}
