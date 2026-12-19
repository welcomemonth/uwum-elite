package payment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

const defaultOrderExpiryBatchSize = 100

// OrderExpirySweepResult 是一轮超时订单回收任务的统计结果。
type OrderExpirySweepResult struct {
	Checked  int
	Settled  int
	Canceled int
	Skipped  int
}

func (uc *PaymentUsecase) logExpireCheckFailed(ctx context.Context, order *orderbiz.Order, err error) {
	uc.callbackLogger().WarnContext(ctx, "超时订单查单失败",
		slog.String("event", "order.expire_check_failed"),
		slog.String("order_no", order.OrderNo),
		slog.String("error", err.Error()),
	)
}

// SweepExpiredOrders 扫描已过期的 pending_payment 订单并向微信查单：
//   - SUCCESS：按查单结果幂等结账（与支付回调同一事务，含佣金/余额）；
//   - CLOSED/REVOKED/PAYERROR：取消订单（cancel_reason=pay_failed）并释放报名单/名额；
//   - NOTPAY / 微信侧不存在订单：系统取消（cancel_reason=system）并释放报名单/名额；
//   - 其他状态（USERPAYING 等）或查单失败：本轮跳过，不取消，下轮再查。
//
// 仅处理一批评测（limit），下一轮 tick 继续处理剩余订单；单订单失败不阻断同批其他订单。
func (uc *PaymentUsecase) SweepExpiredOrders(
	ctx context.Context,
	now time.Time,
	limit int,
) (*OrderExpirySweepResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if limit <= 0 {
		limit = defaultOrderExpiryBatchSize
	}
	orders, err := uc.orders.ListExpiredPendingOrders(ctx, now, limit)
	if err != nil {
		return nil, err
	}
	result := &OrderExpirySweepResult{}
	var firstErr error
	recordErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, order := range orders {
		if order == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.Checked++
		if uc.gateway == nil {
			uc.logExpireCheckFailed(ctx, order, fmt.Errorf("支付网关未配置"))
			result.Skipped++
			continue
		}
		q, err := uc.gateway.QueryOrder(ctx, order.OrderNo)
		if err != nil {
			if wechatpay.IsAPIErrorCode(err, wechatpay.APIErrorCodeOrderNotFound) {
				recordErr(uc.cancelExpiredOrder(ctx, order, orderbiz.CancelReasonSystem, now, result))
				continue
			}
			uc.logExpireCheckFailed(ctx, order, err)
			result.Skipped++
			continue
		}
		if q == nil {
			uc.logExpireCheckFailed(ctx, order, fmt.Errorf("微信查单返回为空"))
			result.Skipped++
			continue
		}
		state := strings.ToUpper(strings.TrimSpace(q.TradeState))
		switch state {
		case wechatpay.TradeStateSuccess:
			out := &PaymentOrderQuery{
				OrderID:        order.ID,
				OrderNo:        order.OrderNo,
				OrderStatus:    order.Status,
				TradeState:     q.TradeState,
				TradeStateDesc: q.TradeStateDesc,
				TransactionID:  q.TransactionID,
				AmountTotal:    q.AmountTotal,
				PayerOpenID:    q.PayerOpenID,
				WechatPaid:     true,
				TimeExpire:     order.ExpireAt,
			}
			if err := uc.settleQueriedOrder(ctx, order, out); err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return result, ctxErr
				}
				result.Skipped++
				continue
			}
			result.Settled++
		case wechatpay.TradeStateClosed, wechatpay.TradeStateRevoked, wechatpay.TradeStatePayError:
			recordErr(uc.cancelExpiredOrder(ctx, order, orderbiz.CancelReasonPayFailed, now, result))
		case wechatpay.TradeStateNotPay:
			recordErr(uc.cancelExpiredOrder(ctx, order, orderbiz.CancelReasonSystem, now, result))
		default:
			// USERPAYING/PAYING 等中间态：本轮跳过，等待下一轮重新查单
			result.Skipped++
		}
	}
	if result.Checked > 0 {
		uc.callbackLogger().InfoContext(ctx, "超时订单回收完成",
			slog.String("event", "order_expiry.swept"),
			slog.Int("checked", result.Checked),
			slog.Int("canceled", result.Canceled),
			slog.Int("settled", result.Settled),
			slog.Int("skipped", result.Skipped),
		)
	}
	return result, firstErr
}

// cancelExpiredOrder 系统取消超时订单、取消关联待支付报名单并释放名额，同时写审计与事件日志。
func (uc *PaymentUsecase) cancelExpiredOrder(
	ctx context.Context,
	order *orderbiz.Order,
	reason string,
	now time.Time,
	result *OrderExpirySweepResult,
) error {
	reasonPtr := reason
	canceled, canceledRegs, err := uc.orders.CancelOrderWithRegistrations(ctx, order.ID, &reasonPtr, now)
	if err != nil {
		if errors.Is(err, orderbiz.ErrInvalidOrderStatus) || errors.Is(err, orderbiz.ErrOrderNotFound) {
			// 并发下订单已支付或已取消：跳过，不重复处理
			result.Skipped++
			return nil
		}
		uc.callbackLogger().WarnContext(ctx, "超时订单取消失败",
			slog.String("event", "order.cancel_failed"),
			slog.String("order_no", order.OrderNo),
			slog.String("error", err.Error()),
		)
		return err
	}
	if canceled == nil {
		result.Skipped++
		return nil
	}
	result.Canceled++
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
	uc.callbackLogger().InfoContext(ctx, "超时订单已取消",
		slog.String("event", "order.canceled"),
		slog.String("order_no", canceled.OrderNo),
		slog.String("reason", reason),
		slog.Int64("amount", canceled.Amount),
	)
	return nil
}
