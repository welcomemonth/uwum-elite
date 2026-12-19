package payment

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"errors"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// WechatNotifyResult 是微信支付回调处理结果（供传输层返回协议响应）。
type WechatNotifyResult struct {
	OrderNo       string
	TransactionID string
	TradeState    string
	Duplicate     bool
	Settled       bool
	Closed        bool
}

func (uc *PaymentUsecase) callbackLogger() *slog.Logger {
	if uc.logger != nil {
		return uc.logger
	}
	return slog.Default()
}

func (uc *PaymentUsecase) logNotifyRejected(ctx context.Context, err error) {
	uc.callbackLogger().WarnContext(ctx, "支付回调验签被拒绝",
		slog.String("event", "payment.notify_rejected"),
		slog.String("error", err.Error()),
	)
}

func (uc *PaymentUsecase) logNotifyFailed(ctx context.Context, orderNo, transactionID string, err error) {
	uc.callbackLogger().ErrorContext(ctx, "支付回调处理失败",
		slog.String("event", "payment.notify_failed"),
		slog.String("order_no", orderNo),
		slog.String("transaction_id", transactionID),
		slog.String("error", err.Error()),
	)
}

func (uc *PaymentUsecase) logAmountMismatch(ctx context.Context, orderNo, transactionID string, orderAmount, paidAmount int64) {
	uc.callbackLogger().ErrorContext(ctx, "支付金额与订单金额不一致",
		slog.String("event", "payment.amount_mismatch"),
		slog.String("order_no", orderNo),
		slog.String("transaction_id", transactionID),
		slog.Int64("order_amount", orderAmount),
		slog.Int64("paid_amount", paidAmount),
	)
}

func firstRegistrationID(order *orderbiz.Order) string {
	if order == nil {
		return ""
	}
	for _, it := range order.Items {
		if it != nil && it.ItemType == orderbiz.ItemTypeRegistrationFee && it.RefID != nil {
			return it.RefID.String()
		}
	}
	return ""
}

// HandleWechatPayNotify 处理微信支付结果回调：
// 验签解密 → transaction_id 幂等 → SUCCESS 结账（同事务流水/订单/报名/佣金余额）
// → CLOSED/REVOKED/PAYERROR 取消并释放名额 → NOTPAY 仅确认收到。
func (uc *PaymentUsecase) HandleWechatPayNotify(
	ctx context.Context,
	headers http.Header,
	rawBody []byte,
) (*WechatNotifyResult, error) {
	if uc.gateway == nil {
		return nil, ErrPaymentGatewayFailed.WithCause(errors.New("支付网关未配置"))
	}
	env, err := uc.gateway.VerifyAndDecryptNotify(headers, rawBody)
	if err != nil {
		uc.logNotifyRejected(ctx, err)
		return nil, ErrPaymentNotifyRejected.WithCause(err)
	}
	data, err := env.PayResource()
	if err != nil {
		uc.logNotifyRejected(ctx, err)
		return nil, ErrPaymentNotifyRejected.WithCause(err)
	}
	outTradeNo := strings.TrimSpace(data.OutTradeNo)
	txID := strings.TrimSpace(data.TransactionID)
	if outTradeNo == "" || txID == "" {
		payloadErr := fmt.Errorf("回调缺少 out_trade_no 或 transaction_id")
		uc.logNotifyRejected(ctx, payloadErr)
		return nil, ErrPaymentNotifyRejected.WithCause(payloadErr)
	}
	tradeState := strings.ToUpper(strings.TrimSpace(data.TradeState))
	result := &WechatNotifyResult{TransactionID: txID, TradeState: tradeState}

	// transaction_id 幂等：重复回调直接返回成功
	if existing, err := uc.repo.FindByTransactionID(ctx, txID); err == nil && existing != nil {
		result.Duplicate = true
		return result, nil
	} else if err != nil && !errors.Is(err, ErrPaymentNotFound) {
		uc.logNotifyFailed(ctx, outTradeNo, txID, err)
		return nil, err
	}

	order, err := uc.orders.FindByOrderNo(ctx, outTradeNo)
	if err != nil {
		uc.logNotifyFailed(ctx, outTradeNo, txID, err)
		return nil, err
	}
	result.OrderNo = order.OrderNo
	var amountTotal int64
	if data.Amount != nil {
		amountTotal = data.Amount.Total
	}
	now := time.Now().UTC()
	callbackRaw := env.RawBody
	if len(callbackRaw) == 0 {
		callbackRaw = rawBody
	}
	rawCallback := string(callbackRaw)

	switch tradeState {
	case wechatpay.TradeStateSuccess:
		if amountTotal != order.Amount {
			uc.logAmountMismatch(ctx, order.OrderNo, txID, order.Amount, amountTotal)
			return nil, ErrPaymentAmountMismatch.WithCause(fmt.Errorf("订单金额 %d，微信实付 %d", order.Amount, amountTotal))
		}
		if order.Status != orderbiz.StatusPendingPayment {
			err := ErrInvalidPaymentStatus.WithCause(fmt.Errorf("订单当前状态 %s 不允许结账", order.Status))
			uc.logNotifyFailed(ctx, order.OrderNo, txID, err)
			return nil, err
		}
		payment, created, err := uc.repo.RecordPayment(ctx, &Payment{
			OrderID:       order.ID,
			Type:          TypePay,
			PrepayID:      order.PrepayID,
			TransactionID: &txID,
			Amount:        amountTotal,
			Status:        StatusSuccess,
			RawCallback:   &rawCallback,
			NotifiedAt:    &now,
		}, now)
		if err != nil {
			if errors.Is(err, ErrPaymentTransactionDuplicate) {
				if existing, ferr := uc.repo.FindByTransactionID(ctx, txID); ferr == nil && existing != nil {
					result.Duplicate = true
					return result, nil
				}
			}
			uc.logNotifyFailed(ctx, order.OrderNo, txID, err)
			return nil, err
		}
		if !created {
			result.Duplicate = true
			return result, nil
		}
		result.Settled = true
		uc.callbackLogger().InfoContext(ctx, "支付成功已结账",
			slog.String("event", "payment.settled"),
			slog.String("order_no", order.OrderNo),
			slog.String("transaction_id", txID),
			slog.Int64("amount", amountTotal),
			slog.String("registration_id", firstRegistrationID(order)),
			slog.String("source", "callback"),
		)
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionPaymentNotify, "payment", payment.ID.String(),
			audit.Change(nil, map[string]any{
				"order_id": payment.OrderID.String(), "transaction_id": txID,
				"type": TypePay, "amount": amountTotal, "status": StatusSuccess, "source": "callback",
			})))

	case wechatpay.TradeStateClosed, wechatpay.TradeStateRevoked, wechatpay.TradeStatePayError:
		status := StatusClosed
		if tradeState == wechatpay.TradeStatePayError {
			status = StatusFailed
		}
		payment, created, err := uc.repo.RecordClosedPayment(ctx, &Payment{
			OrderID:       order.ID,
			Type:          TypePay,
			PrepayID:      order.PrepayID,
			TransactionID: &txID,
			Amount:        amountTotal,
			Status:        status,
			RawCallback:   &rawCallback,
			NotifiedAt:    &now,
		}, now)
		if err != nil {
			if errors.Is(err, ErrPaymentTransactionDuplicate) {
				if existing, ferr := uc.repo.FindByTransactionID(ctx, txID); ferr == nil && existing != nil {
					result.Duplicate = true
					return result, nil
				}
			}
			uc.logNotifyFailed(ctx, order.OrderNo, txID, err)
			return nil, err
		}
		if !created {
			result.Duplicate = true
			return result, nil
		}
		result.Closed = true
		uc.callbackLogger().InfoContext(ctx, "支付关闭已取消订单",
			slog.String("event", "payment.closed"),
			slog.String("order_no", order.OrderNo),
			slog.String("transaction_id", txID),
			slog.String("trade_state", tradeState),
			slog.Int64("amount", amountTotal),
		)
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionPaymentNotify, "payment", payment.ID.String(),
			audit.Change(nil, map[string]any{
				"order_id": payment.OrderID.String(), "transaction_id": txID,
				"type": TypePay, "amount": amountTotal, "status": status, "source": "callback",
			})))

	case wechatpay.TradeStateNotPay:
		// 仍可能完成支付：仅确认收到，不做状态变更
		return result, nil
	default:
		return result, nil
	}
	return result, nil
}
