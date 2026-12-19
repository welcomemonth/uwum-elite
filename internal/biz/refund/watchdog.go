package refund

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

const (
	defaultRefundWatchdogStaleAfter = 10 * time.Minute
	defaultRefundWatchdogBatchSize  = 100
)

// RefundWatchdogResult 是一轮退款看门狗任务的统计结果。
type RefundWatchdogResult struct {
	Checked      int
	Refunded     int
	Failed       int
	Processing   int
	QueryFailed  int
	SettleFailed int
	RecordFailed int
	Unknown      int
}

// RunRefundWatchdog 定时查询超时未回调的退款工单并补齐状态（依赖 T15 退款网关与 T17 调度器）：
//   - SUCCESS：补结账（幂等完成退款，联动订单/报名/名额/佣金冲正/通知，写 refund.settled）；
//   - CLOSED/ABNORMAL：回退 refund_failed 与订单 paid（可重试），写 refund.failed；
//   - PROCESSING：保持原状态等待下轮；
//   - 查询失败/落库失败：仅告警并跳过当前工单，不阻断同批其他工单、不返回致命错误。
//
// mock 网关默认跳过（无真实退款单），测试/联调可通过 REFUND_WATCHDOG_ENABLE_MOCK=1 显式开启。
func (uc *RefundTicketUsecase) RunRefundWatchdog(
	ctx context.Context,
	now time.Time,
	staleAfter time.Duration,
	limit int,
) (*RefundWatchdogResult, error) {
	result := &RefundWatchdogResult{}
	if uc.options.SkipMockWatchdog {
		return result, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if staleAfter <= 0 {
		staleAfter = defaultRefundWatchdogStaleAfter
	}
	if limit <= 0 {
		limit = defaultRefundWatchdogBatchSize
	}
	if uc.gateway == nil {
		return nil, ErrRefundGatewayFailed.WithCause(errors.New("退款网关未配置"))
	}
	cutoff := now.Add(-staleAfter)
	tickets, err := uc.repo.ListRefundWatchdogCandidates(ctx, cutoff, limit)
	if err != nil {
		return nil, err
	}
	logger := uc.log()
	for _, ticket := range tickets {
		if ticket == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.Checked++
		res, err := uc.gateway.QueryRefund(ctx, ticket.TicketNo)
		if err != nil {
			result.QueryFailed++
			logger.WarnContext(ctx, "退款看门狗查询退款单失败",
				slog.String("event", "refund.query_failed"),
				slog.String("ticket_no", ticket.TicketNo),
				slog.String("error", err.Error()),
			)
			continue
		}
		if res == nil {
			result.QueryFailed++
			logger.WarnContext(ctx, "退款看门狗查询退款单失败",
				slog.String("event", "refund.query_failed"),
				slog.String("ticket_no", ticket.TicketNo),
				slog.String("error", "查询退款返回为空"),
			)
			continue
		}
		if outNo := strings.TrimSpace(res.OutRefundNo); outNo != "" && outNo != ticket.TicketNo {
			result.QueryFailed++
			logger.WarnContext(ctx, "退款看门狗查询退款单失败",
				slog.String("event", "refund.query_failed"),
				slog.String("ticket_no", ticket.TicketNo),
				slog.String("error", "out_refund_no 与工单号不一致: "+outNo),
			)
			continue
		}
		status := strings.ToUpper(strings.TrimSpace(res.Status))
		refundID := strings.TrimSpace(res.RefundID)
		if refundID == "" && ticket.RefundID != nil {
			refundID = strings.TrimSpace(*ticket.RefundID)
		}
		orderNo := ""
		if order, oerr := uc.orders.FindByID(ctx, ticket.OrderID); oerr == nil && order != nil {
			orderNo = order.OrderNo
		}
		switch status {
		case wechatpay.RefundStatusSuccess:
			if refundID == "" {
				result.SettleFailed++
				logger.WarnContext(ctx, "退款看门狗补结账失败",
					slog.String("event", "refund.settle_failed"),
					slog.String("ticket_no", ticket.TicketNo),
					slog.String("error", "查询结果缺少 refund_id"),
				)
				continue
			}
			updated, created, cerr := uc.repo.CompleteRefund(ctx, ticket.ID, refundID, nil, now)
			if cerr != nil {
				// 并发回调已先完成同一退款单：按幂等跳过
				if fresh, ferr := uc.repo.FindByID(ctx, ticket.ID); ferr == nil &&
					fresh.Status == StatusRefunded && fresh.RefundID != nil &&
					strings.TrimSpace(*fresh.RefundID) == refundID {
					continue
				}
				result.SettleFailed++
				logger.WarnContext(ctx, "退款看门狗补结账失败",
					slog.String("event", "refund.settle_failed"),
					slog.String("ticket_no", ticket.TicketNo),
					slog.String("error", cerr.Error()),
				)
				continue
			}
			if !created {
				continue
			}
			result.Refunded++
			logger.InfoContext(ctx, "退款看门狗补结账完成",
				slog.String("event", "refund.settled"),
				slog.String("ticket_no", updated.TicketNo),
				slog.String("order_no", orderNo),
				slog.String("refund_id", refundID),
				slog.Int64("amount", updated.Amount),
				slog.String("source", "watchdog"),
			)
			audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRefundNotify, "refund", ticket.ID.String(),
				audit.Change(
					map[string]any{"status": string(ticket.Status), "refund_id": refundID},
					map[string]any{"status": string(updated.Status), "refund_id": refundID, "source": "watchdog"},
				)))
		case wechatpay.RefundStatusClosed, wechatpay.RefundStatusAbnormal:
			if refundID == "" {
				result.RecordFailed++
				logger.WarnContext(ctx, "退款看门狗失败态落库失败",
					slog.String("event", "refund.record_failed"),
					slog.String("ticket_no", ticket.TicketNo),
					slog.String("error", "查询结果缺少 refund_id"),
				)
				continue
			}
			updated, changed, ferr := uc.repo.FailRefundFromNotify(ctx, ticket.ID, refundID, nil, now)
			if ferr != nil {
				result.RecordFailed++
				logger.WarnContext(ctx, "退款看门狗失败态落库失败",
					slog.String("event", "refund.record_failed"),
					slog.String("ticket_no", ticket.TicketNo),
					slog.String("error", ferr.Error()),
				)
				continue
			}
			if !changed {
				continue
			}
			result.Failed++
			logger.InfoContext(ctx, "退款看门狗标记退款失败",
				slog.String("event", "refund.failed"),
				slog.String("ticket_no", updated.TicketNo),
				slog.String("order_no", orderNo),
				slog.String("refund_id", refundID),
				slog.String("status", status),
			)
			audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRefundNotify, "refund", ticket.ID.String(),
				audit.Change(
					map[string]any{"status": string(ticket.Status), "refund_id": refundID},
					map[string]any{"status": string(updated.Status), "refund_id": refundID, "wechat_status": status, "source": "watchdog"},
				)))
		case wechatpay.RefundStatusProcessing:
			result.Processing++
		default:
			result.Unknown++
			logger.WarnContext(ctx, "退款看门狗遇到未知退款状态",
				slog.String("event", "refund.status_unknown"),
				slog.String("refund_id", refundID),
				slog.String("status", status),
			)
		}
	}
	return result, nil
}
