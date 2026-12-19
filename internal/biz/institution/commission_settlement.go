package institution

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// 佣金结算/冲正相关默认参数：赛事状态与退款窗口可通过 settings 覆盖。
const (
	defaultSettleEventStatus = string(eventbiz.EventStatusFinished)
	defaultRefundWindowHours = 168 // 7 天
	maxCommissionReasonRunes = 500
	commissionAuditTarget    = "institution_commission"
)

// RefundReversalInput 是退款完成事务传给佣金冲正逻辑的上下文。
type RefundReversalInput struct {
	OrderID            uuid.UUID
	RefundID           string
	RefundAmount       int64 // 本次退款金额（分）
	OrderAmount        int64 // 订单实付金额（分）
	CumulativeRefunded int64 // 含本次的累计退款金额；<=0 时回退为 RefundAmount
}

// SettleCommissionsResult 是佣金结算触发结果。
type SettleCommissionsResult struct {
	SettledCount  int
	SettledAmount int64
}

// ReverseCommissionInput 是后台手工冲正佣金输入。
type ReverseCommissionInput struct {
	CommissionID    uuid.UUID
	Amount          int64
	Reason          string
	OperatorAdminID *uuid.UUID
	IdempotencyKey  string
}

// AdjustCommissionAmountInput 是后台调整 pending 佣金总额输入。
type AdjustCommissionAmountInput struct {
	CommissionID     uuid.UUID
	CommissionAmount int64
	Reason           string
	OperatorAdminID  *uuid.UUID
	IdempotencyKey   string
}

func commissionAuditView(c *InstitutionCommission) map[string]any {
	if c == nil {
		return nil
	}
	return map[string]any{
		"id":                c.ID.String(),
		"institution_id":    c.InstitutionID.String(),
		"event_id":          c.EventID.String(),
		"order_id":          c.OrderID.String(),
		"base_amount":       c.BaseAmount,
		"commission_rate":   c.CommissionRate,
		"commission_amount": c.CommissionAmount,
		"reversed_amount":   c.ReversedAmount,
		"status":            c.Status,
		"settled_at":        c.SettledAt,
		"canceled_at":       c.CanceledAt,
		"cancel_reason":     c.CancelReason,
	}
}

// settleConfig 读取结算事件状态与退款窗口配置；缺失或非法值回退默认配置。
func (uc *CommissionUsecase) settleConfig(ctx context.Context) (string, time.Duration, error) {
	status := defaultSettleEventStatus
	window := time.Duration(defaultRefundWindowHours) * time.Hour
	if uc.settings == nil {
		return status, window, nil
	}
	if content, err := uc.settings.FindSetting(ctx, systembiz.SettingCommissionSettleEventStatus); err != nil {
		return "", 0, err
	} else if content != nil && strings.TrimSpace(content.Value) != "" {
		raw := strings.TrimSpace(content.Value)
		var decoded string
		if err := json.Unmarshal([]byte(raw), &decoded); err == nil {
			if v := strings.TrimSpace(decoded); v != "" {
				status = v
			}
		} else if !strings.HasPrefix(raw, "\"") {
			status = raw
		}
	}
	if content, err := uc.settings.FindSetting(ctx, systembiz.SettingCommissionRefundWindowHours); err != nil {
		return "", 0, err
	} else if content != nil && strings.TrimSpace(content.Value) != "" {
		raw := strings.TrimSpace(content.Value)
		var hours int64
		parseErr := json.Unmarshal([]byte(raw), &hours)
		if parseErr != nil {
			var decoded string
			if json.Unmarshal([]byte(raw), &decoded) == nil {
				hours, parseErr = strconv.ParseInt(strings.TrimSpace(decoded), 10, 64)
			}
		}
		if parseErr == nil && hours >= 0 {
			window = time.Duration(hours) * time.Hour
		}
	}
	return status, window, nil
}

// SettleEligibleCommissions 结算所有赛事状态与退款窗口满足条件的 pending 佣金。
// 每笔佣金在独立事务内条件更新 pending→settled 并写 settle 流水，可重复调用幂等。
func (uc *CommissionUsecase) SettleEligibleCommissions(
	ctx context.Context,
	eventID *uuid.UUID,
	adminID *uuid.UUID,
) (*SettleCommissionsResult, error) {
	if eventID != nil && *eventID == uuid.Nil {
		return nil, ErrInvalidInstitutionCommissionParameter
	}
	eventStatus, window, err := uc.settleConfig(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	finishedBefore := now.Add(-window)
	eligible, err := uc.repo.FindSettleEligibleCommissions(ctx, eventStatus, finishedBefore, eventID)
	if err != nil {
		return nil, err
	}
	result := &SettleCommissionsResult{}
	for _, candidate := range eligible {
		if candidate == nil {
			continue
		}
		err := uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
			updated, transitioned, err := uc.repo.SettleCommission(txCtx, candidate.ID, now)
			if err != nil {
				return err
			}
			if !transitioned {
				return nil
			}
			if updated.CommissionAmount > 0 && uc.balances != nil {
				cid := updated.ID
				if _, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
					InstitutionID:  updated.InstitutionID,
					Type:           BalanceLogTypeSettle,
					Amount:         updated.CommissionAmount,
					RefID:          &cid,
					IdempotencyKey: "settle:" + updated.ID.String(),
				}); err != nil {
					return err
				}
			}
			result.SettledCount++
			result.SettledAmount += updated.CommissionAmount
			slog.Info("commission.settled",
				"commission_id", updated.ID.String(),
				"institution_id", updated.InstitutionID.String(),
				"event_id", updated.EventID.String(),
				"commission_amount", updated.CommissionAmount,
			)
			return nil
		})
		if err != nil {
			return result, err
		}
	}
	if adminID != nil || result.SettledCount > 0 {
		targetID := "all"
		var eventIDStr any
		if eventID != nil {
			targetID = eventID.String()
			eventIDStr = eventID.String()
		}
		entry := audit.NewEntry(ctx, audit.ActionInstitutionCommissionSettle, commissionAuditTarget, targetID,
			map[string]any{
				"event_id":       eventIDStr,
				"event_status":   eventStatus,
				"window_hours":   int64(window / time.Hour),
				"settled_count":  result.SettledCount,
				"settled_amount": result.SettledAmount,
			})
		if entry.AdminID == nil && adminID != nil {
			entry.AdminID = adminID
		}
		audit.Emit(ctx, uc.recorder, entry)
	}
	return result, nil
}

// ReverseForRefund 按退款金额/累计退款比例冲正订单佣金（退款完成事务内调用）。
//   - 未结算（pending）：按剩余实付金额重算 base_amount/commission_amount，全额退款置 canceled；
//     减少的 pending 金额写 commission_cancel 流水；
//   - 已结算（settled/partially_reversed）：按累计退款比例累加 reversed_amount 扣减 available
//     （允许为负）并写 commission_reverse 流水；部分/全额分别置 partially_reversed/reversed。
func (uc *CommissionUsecase) ReverseForRefund(ctx context.Context, input RefundReversalInput) error {
	if input.OrderID == uuid.Nil {
		return ErrInvalidInstitutionCommissionParameter
	}
	refundID := strings.TrimSpace(input.RefundID)
	if refundID == "" {
		return ErrInvalidInstitutionCommissionParameter
	}
	if input.RefundAmount <= 0 || input.OrderAmount <= 0 {
		return ErrInvalidInstitutionCommissionParameter
	}
	cumulative := input.CumulativeRefunded
	if cumulative < input.RefundAmount {
		cumulative = input.RefundAmount
	}
	if cumulative > input.OrderAmount {
		cumulative = input.OrderAmount
	}
	commissions, err := uc.repo.FindByOrderID(ctx, input.OrderID)
	if err != nil {
		return err
	}
	for _, commission := range commissions {
		if commission == nil {
			continue
		}
		switch commission.Status {
		case CommissionStatusPending:
			if err := uc.reversePendingForRefund(ctx, commission.ID, refundID, input.RefundAmount, input.OrderAmount, cumulative); err != nil {
				return err
			}
		case CommissionStatusSettled, CommissionStatusPartiallyReversed:
			if err := uc.reverseSettledForRefund(ctx, commission.ID, refundID, input.OrderAmount, cumulative); err != nil {
				return err
			}
		default:
			// canceled / reversed 不再处理
		}
	}
	return nil
}

func (uc *CommissionUsecase) reversePendingForRefund(
	ctx context.Context,
	commissionID uuid.UUID,
	refundID string,
	refundAmount, orderAmount, cumulative int64,
) error {
	key := "commission_cancel:" + commissionID.String() + ":refund:" + refundID
	return uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
		if uc.balances != nil {
			applied, err := uc.balances.HasAppliedKey(txCtx, key)
			if err != nil {
				return err
			}
			if applied {
				return nil
			}
		}
		cur, err := uc.repo.FindByID(txCtx, commissionID)
		if err != nil {
			return err
		}
		if cur.Status != CommissionStatusPending {
			return nil
		}
		oldCommission := cur.CommissionAmount
		oldBase := cur.BaseAmount
		remainingAfter := orderAmount - cumulative
		cancel := remainingAfter <= 0
		var newBase, newCommission int64
		if cancel {
			newBase, newCommission = 0, 0
		} else {
			prevRefunded := cumulative - refundAmount
			if prevRefunded < 0 {
				prevRefunded = 0
			}
			prevRemaining := orderAmount - prevRefunded
			if prevRemaining <= 0 {
				cancel = true
				newBase, newCommission = 0, 0
			} else {
				newBase = oldBase * remainingAfter / prevRemaining
				newCommission = calculateCommissionAmount(newBase, cur.CommissionRate)
				if newCommission > oldCommission {
					newCommission = oldCommission
				}
				if newCommission == oldCommission {
					// 金额未变化（如比例为 0 或取整后相同）时不做落库，避免重复冲正累计漂移
					return nil
				}
			}
		}
		now := time.Now().UTC()
		var reasonPtr *string
		if cancel {
			reason := "full_refund"
			reasonPtr = &reason
		}
		updated, transitioned, err := uc.repo.UpdatePendingCommissionForRefund(
			txCtx, commissionID, oldCommission, newBase, newCommission, cancel, reasonPtr, now,
		)
		if err != nil {
			return err
		}
		if !transitioned {
			return fmt.Errorf("institution commission %s update conflict during refund", commissionID)
		}
		delta := oldCommission - newCommission
		if delta > 0 && uc.balances != nil {
			cid := updated.ID
			if _, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
				InstitutionID:  updated.InstitutionID,
				Type:           BalanceLogTypeCommissionCancel,
				Amount:         delta,
				RefID:          &cid,
				IdempotencyKey: key,
				Remark:         reasonPtr,
			}); err != nil {
				return err
			}
		}
		slog.Info("commission.refund_adjusted",
			"commission_id", updated.ID.String(),
			"institution_id", updated.InstitutionID.String(),
			"old_amount", oldCommission,
			"new_amount", newCommission,
			"status", updated.Status,
		)
		return nil
	})
}

func (uc *CommissionUsecase) reverseSettledForRefund(
	ctx context.Context,
	commissionID uuid.UUID,
	refundID string,
	orderAmount, cumulative int64,
) error {
	key := "commission_reverse:" + commissionID.String() + ":refund:" + refundID
	return uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, commissionID)
		if err != nil {
			return err
		}
		if cur.Status != CommissionStatusSettled && cur.Status != CommissionStatusPartiallyReversed {
			return nil
		}
		target := cur.CommissionAmount
		if cumulative < orderAmount {
			target = cur.CommissionAmount * cumulative / orderAmount
		}
		if target > cur.CommissionAmount {
			target = cur.CommissionAmount
		}
		if target <= cur.ReversedAmount {
			return nil
		}
		delta := target - cur.ReversedAmount
		newStatus := CommissionStatusPartiallyReversed
		if target >= cur.CommissionAmount {
			newStatus = CommissionStatusReversed
		}
		now := time.Now().UTC()
		updated, transitioned, err := uc.repo.UpdateSettledCommissionReversal(
			txCtx, commissionID, cur.ReversedAmount, target, newStatus, now,
		)
		if err != nil {
			return err
		}
		if !transitioned {
			return fmt.Errorf("institution commission %s update conflict during reversal", commissionID)
		}
		if uc.balances != nil {
			cid := updated.ID
			reason := "refund_reverse"
			if _, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
				InstitutionID:  updated.InstitutionID,
				Type:           BalanceLogTypeCommissionReverse,
				Amount:         delta,
				RefID:          &cid,
				IdempotencyKey: key,
				Remark:         &reason,
			}); err != nil {
				return err
			}
		}
		slog.Info("commission.reversed",
			"commission_id", updated.ID.String(),
			"institution_id", updated.InstitutionID.String(),
			"reverse_amount", delta,
			"reversed_amount", updated.ReversedAmount,
			"status", updated.Status,
		)
		return nil
	})
}

func validateCommissionReason(reason string) (string, error) {
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		return "", invalidCommissionParam("原因不能为空")
	}
	if utf8.RuneCountInString(trimmed) > maxCommissionReasonRunes {
		return "", invalidCommissionParam("原因不能超过 %d 个字符", maxCommissionReasonRunes)
	}
	return trimmed, nil
}

func invalidCommissionParam(format string, args ...any) error {
	return commissionParamError(fmt.Sprintf(format, args...))
}

// ReverseCommission 后台手工冲正佣金（部分/全额），写余额流水并记录审计。
// pending 佣金冲正扣减 pending；已结算佣金冲正累加 reversed_amount 并扣减 available（可为负）。
func (uc *CommissionUsecase) ReverseCommission(
	ctx context.Context,
	input *ReverseCommissionInput,
) (*InstitutionCommission, error) {
	if input == nil || input.CommissionID == uuid.Nil {
		return nil, ErrInvalidInstitutionCommissionID
	}
	if input.Amount <= 0 {
		return nil, invalidCommissionParam("冲正金额必须大于 0")
	}
	reason, err := validateCommissionReason(input.Reason)
	if err != nil {
		return nil, err
	}
	operator := input.OperatorAdminID
	if operator == nil {
		operator = audit.AdminID(ctx)
	}
	if operator == nil {
		return nil, invalidCommissionParam("冲正必须提供操作管理员 ID")
	}
	baseKey := strings.TrimSpace(input.IdempotencyKey)
	if baseKey == "" {
		baseKey = uuid.NewString()
	}
	keyPending := "commission_cancel:" + input.CommissionID.String() + ":manual:" + baseKey
	keySettled := "commission_reverse:" + input.CommissionID.String() + ":manual:" + baseKey
	var result *InstitutionCommission
	var before *InstitutionCommission
	var balanceLogID *uuid.UUID
	err = uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, input.CommissionID)
		if err != nil {
			return err
		}
		if uc.balances != nil {
			for _, k := range []string{keyPending, keySettled} {
				applied, err := uc.balances.HasAppliedKey(txCtx, k)
				if err != nil {
					return err
				}
				if applied {
					result = cur
					return nil
				}
			}
		}
		now := time.Now().UTC()
		reasonPtr := reason
		switch cur.Status {
		case CommissionStatusPending:
			if input.Amount > cur.CommissionAmount {
				return invalidCommissionParam("冲正金额不能超过当前佣金金额 %d", cur.CommissionAmount)
			}
			cancel := input.Amount == cur.CommissionAmount
			newCommission := cur.CommissionAmount - input.Amount
			newBase := cur.BaseAmount
			if cancel {
				newBase = 0
				newCommission = 0
			} else if cur.CommissionAmount > 0 && cur.BaseAmount > 0 {
				newBase = cur.BaseAmount * newCommission / cur.CommissionAmount
			}
			updated, transitioned, err := uc.repo.UpdatePendingCommissionForRefund(
				txCtx, cur.ID, cur.CommissionAmount, newBase, newCommission, cancel, &reasonPtr, now,
			)
			if err != nil {
				return err
			}
			if !transitioned {
				return ErrInstitutionCommissionNotReversible
			}
			if uc.balances != nil && input.Amount > 0 {
				cid := updated.ID
				logEntry, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
					InstitutionID:   updated.InstitutionID,
					Type:            BalanceLogTypeCommissionCancel,
					Amount:          input.Amount,
					RefID:           &cid,
					IdempotencyKey:  keyPending,
					OperatorAdminID: operator,
					Remark:          &reasonPtr,
				})
				if err != nil {
					return err
				}
				if logEntry != nil {
					id := logEntry.ID
					balanceLogID = &id
				}
			}
			before, result = cur, updated
		case CommissionStatusSettled, CommissionStatusPartiallyReversed:
			remaining := cur.CommissionAmount - cur.ReversedAmount
			if input.Amount > remaining {
				return invalidCommissionParam("冲正金额不能超过剩余可冲正金额 %d", remaining)
			}
			newReversed := cur.ReversedAmount + input.Amount
			newStatus := CommissionStatusPartiallyReversed
			if newReversed >= cur.CommissionAmount {
				newStatus = CommissionStatusReversed
			}
			updated, transitioned, err := uc.repo.UpdateSettledCommissionReversal(
				txCtx, cur.ID, cur.ReversedAmount, newReversed, newStatus, now,
			)
			if err != nil {
				return err
			}
			if !transitioned {
				return ErrInstitutionCommissionNotReversible
			}
			if uc.balances != nil {
				cid := updated.ID
				logEntry, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
					InstitutionID:   updated.InstitutionID,
					Type:            BalanceLogTypeCommissionReverse,
					Amount:          input.Amount,
					RefID:           &cid,
					IdempotencyKey:  keySettled,
					OperatorAdminID: operator,
					Remark:          &reasonPtr,
				})
				if err != nil {
					return err
				}
				if logEntry != nil {
					id := logEntry.ID
					balanceLogID = &id
				}
			}
			before, result = cur, updated
		default:
			return ErrInstitutionCommissionNotReversible
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if before != nil && result != nil && before != result {
		detail := map[string]any{
			"before":          commissionAuditView(before),
			"after":           commissionAuditView(result),
			"reverse_amount":  input.Amount,
			"reason":          reason,
			"idempotency_key": baseKey,
		}
		if balanceLogID != nil {
			detail["balance_log_id"] = balanceLogID.String()
		}
		entry := audit.NewEntry(ctx, audit.ActionInstitutionCommissionReverse, commissionAuditTarget,
			result.ID.String(), detail)
		if entry.AdminID == nil && operator != nil {
			entry.AdminID = operator
		}
		audit.Emit(ctx, uc.recorder, entry)
	}
	return result, nil
}

// AdjustCommissionAmount 后台调整 pending 佣金总额，并同步调整 pending 余额与写流水/审计。
// 已结算佣金不可调整，请使用冲正接口。
func (uc *CommissionUsecase) AdjustCommissionAmount(
	ctx context.Context,
	input *AdjustCommissionAmountInput,
) (*InstitutionCommission, error) {
	if input == nil || input.CommissionID == uuid.Nil {
		return nil, ErrInvalidInstitutionCommissionID
	}
	if input.CommissionAmount < 0 {
		return nil, invalidCommissionParam("佣金金额不能为负数")
	}
	reason, err := validateCommissionReason(input.Reason)
	if err != nil {
		return nil, err
	}
	operator := input.OperatorAdminID
	if operator == nil {
		operator = audit.AdminID(ctx)
	}
	if operator == nil {
		return nil, invalidCommissionParam("调整佣金必须提供操作管理员 ID")
	}
	baseKey := strings.TrimSpace(input.IdempotencyKey)
	if baseKey == "" {
		baseKey = uuid.NewString()
	}
	key := "commission_adjust:" + input.CommissionID.String() + ":manual:" + baseKey
	var result *InstitutionCommission
	var before *InstitutionCommission
	var balanceLogID *uuid.UUID
	err = uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
		cur, err := uc.repo.FindByID(txCtx, input.CommissionID)
		if err != nil {
			return err
		}
		if uc.balances != nil {
			applied, err := uc.balances.HasAppliedKey(txCtx, key)
			if err != nil {
				return err
			}
			if applied {
				result = cur
				return nil
			}
		}
		if cur.Status != CommissionStatusPending {
			return ErrInstitutionCommissionNotAdjustable
		}
		if input.CommissionAmount == cur.CommissionAmount {
			result = cur
			return nil
		}
		now := time.Now().UTC()
		updated, transitioned, err := uc.repo.UpdatePendingCommissionAmount(
			txCtx, cur.ID, cur.CommissionAmount, input.CommissionAmount, now,
		)
		if err != nil {
			return err
		}
		if !transitioned {
			return ErrInstitutionCommissionNotAdjustable
		}
		delta := input.CommissionAmount - cur.CommissionAmount
		if uc.balances != nil {
			cid := updated.ID
			req := &BalanceRequest{
				InstitutionID:   updated.InstitutionID,
				Amount:          absInt64(delta),
				RefID:           &cid,
				IdempotencyKey:  key,
				OperatorAdminID: operator,
				Remark:          &reason,
			}
			if delta > 0 {
				req.Type = BalanceLogTypeCommission
			} else {
				req.Type = BalanceLogTypeCommissionCancel
			}
			logEntry, _, _, err := uc.balances.ApplyBalanceChange(txCtx, req)
			if err != nil {
				return err
			}
			if logEntry != nil {
				id := logEntry.ID
				balanceLogID = &id
			}
		}
		before, result = cur, updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	if before != nil && result != nil && before != result {
		detail := map[string]any{
			"before":          commissionAuditView(before),
			"after":           commissionAuditView(result),
			"delta":           result.CommissionAmount - before.CommissionAmount,
			"reason":          reason,
			"idempotency_key": baseKey,
		}
		if balanceLogID != nil {
			detail["balance_log_id"] = balanceLogID.String()
		}
		entry := audit.NewEntry(ctx, audit.ActionInstitutionCommissionAdjust, commissionAuditTarget,
			result.ID.String(), detail)
		if entry.AdminID == nil && operator != nil {
			entry.AdminID = operator
		}
		audit.Emit(ctx, uc.recorder, entry)
	}
	return result, nil
}
