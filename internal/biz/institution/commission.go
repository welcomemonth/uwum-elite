package institution

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// 佣金状态枚举。
const (
	CommissionStatusPending           = "pending"
	CommissionStatusSettled           = "settled"
	CommissionStatusCanceled          = "canceled"
	CommissionStatusPartiallyReversed = "partially_reversed"
	CommissionStatusReversed          = "reversed"
)

// ValidCommissionStatus 判断佣金状态是否为合法枚举值。
func ValidCommissionStatus(status string) bool {
	switch status {
	case CommissionStatusPending, CommissionStatusSettled, CommissionStatusCanceled,
		CommissionStatusPartiallyReversed, CommissionStatusReversed:
		return true
	default:
		return false
	}
}

// defaultBillableItemTypes 是默认可计佣的订单明细类型（仅报名费）。
var defaultBillableItemTypes = []string{orderbiz.ItemTypeRegistrationFee}

// InstitutionCommission 是机构返点佣金明细（DO），不依赖 proto 与存储结构。
type InstitutionCommission struct {
	ID                 uuid.UUID
	InstitutionID      uuid.UUID
	AttributionID      uuid.UUID
	EventID            uuid.UUID
	RegistrationID     *uuid.UUID
	OrderID            uuid.UUID
	OrderItemID        uuid.UUID
	PlayerNameSnapshot *string
	BaseAmount         int64
	CommissionRate     int
	CommissionAmount   int64
	ReversedAmount     int64
	Status             string
	SettledAt          *time.Time
	CanceledAt         *time.Time
	CancelReason       *string
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// CommissionOrderItem 是计佣时解析后的订单明细上下文（含赛事/选手/报名单信息）。
type CommissionOrderItem struct {
	OrderItemID    uuid.UUID
	OrderID        uuid.UUID
	ItemType       string
	Amount         int64
	EventID        uuid.UUID
	PlayerID       uuid.UUID
	PlayerName     string
	RegistrationID *uuid.UUID
}

// CommissionOrder 是计佣时读取的订单聚合（状态 + 已解析明细）。
type CommissionOrder struct {
	OrderID uuid.UUID
	Status  string
	Items   []*CommissionOrderItem
}

// CommissionRepo 是返点佣金的持久化接口，由 data 层实现。
// 所有方法均应感知上下文事务（tx context）以便参与支付结账/认领审批同事务。
type CommissionRepo interface {
	FindByID(context.Context, uuid.UUID) (*InstitutionCommission, error)
	FindByOrderItemID(context.Context, uuid.UUID) (*InstitutionCommission, error)
	ListCommissions(context.Context, ...biz.ListOption) ([]*InstitutionCommission, error)
	// CreateCommission 写入佣金；order_item_id 冲突时幂等返回已有记录且 created=false。
	CreateCommission(context.Context, *InstitutionCommission) (*InstitutionCommission, bool, error)
	// LoadOrderForAccrual 读取订单及其明细，并解析出报名单/赛事/选手上下文。
	LoadOrderForAccrual(context.Context, uuid.UUID) (*CommissionOrder, error)
	// FindBackfillableItems 查询某赛事×选手已支付订单中可解析的明细（供认领通过补建）。
	FindBackfillableItems(context.Context, uuid.UUID, uuid.UUID) ([]*CommissionOrderItem, error)
	// CancelCommission 将 pending 佣金条件更新为 canceled；已取消时幂等返回 created=false。
	CancelCommission(ctx context.Context, id uuid.UUID, reason *string, now time.Time) (*InstitutionCommission, bool, error)
	// FindByOrderID 查询订单下全部佣金记录。
	FindByOrderID(ctx context.Context, orderID uuid.UUID) ([]*InstitutionCommission, error)
	// FindSettleEligibleCommissions 查询满足赛事状态/结算窗口条件的 pending 佣金。
	FindSettleEligibleCommissions(ctx context.Context, eventStatus string, finishedBefore time.Time, eventID *uuid.UUID) ([]*InstitutionCommission, error)
	// SettleCommission 条件更新 pending→settled；已结算返回 transitioned=false。
	SettleCommission(ctx context.Context, id uuid.UUID, now time.Time) (*InstitutionCommission, bool, error)
	// UpdatePendingCommissionForRefund 条件重算 pending 佣金基数/佣金金额；cancel=true 置 canceled。
	UpdatePendingCommissionForRefund(ctx context.Context, id uuid.UUID, expectedCommissionAmount, newBaseAmount, newCommissionAmount int64, cancel bool, reason *string, now time.Time) (*InstitutionCommission, bool, error)
	// UpdatePendingCommissionAmount 条件调整 pending 佣金总额（后台调整）。
	UpdatePendingCommissionAmount(ctx context.Context, id uuid.UUID, expectedCommissionAmount, newCommissionAmount int64, now time.Time) (*InstitutionCommission, bool, error)
	// UpdateSettledCommissionReversal 条件累加已结算佣金冲正金额并更新状态。
	UpdateSettledCommissionReversal(ctx context.Context, id uuid.UUID, expectedReversedAmount, newReversedAmount int64, status string, now time.Time) (*InstitutionCommission, bool, error)
	// RunInTx 在数据库事务中执行 fn；ctx 已处于事务时直接复用当前事务。
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// CommissionUsecase 负责返点佣金计提、补建、取消与后台查询。
type CommissionUsecase struct {
	repo         CommissionRepo
	attributions AttributionRepo
	institutions InstitutionRepo
	events       eventbiz.EventRepo
	rates        *InstitutionRateUsecase
	settings     systembiz.SettingRepo
	balances     *BalanceUsecase
	recorder     audit.Recorder
}

// NewCommissionUsecase 创建返点佣金用例。
func NewCommissionUsecase(
	repo CommissionRepo,
	attributions AttributionRepo,
	institutions InstitutionRepo,
	events eventbiz.EventRepo,
	rates *InstitutionRateUsecase,
	settings systembiz.SettingRepo,
	balances *BalanceUsecase,
	recorder audit.Recorder,
) *CommissionUsecase {
	return &CommissionUsecase{
		repo:         repo,
		attributions: attributions,
		institutions: institutions,
		events:       events,
		rates:        rates,
		settings:     settings,
		balances:     balances,
		recorder:     recorder,
	}
}

// calculateCommissionAmount 按 floor(base × rate / 10000) 计算佣金，全程整数运算。
func calculateCommissionAmount(baseAmount int64, rate int) int64 {
	if baseAmount <= 0 || rate <= 0 {
		return 0
	}
	return baseAmount * int64(rate) / 10000
}

// billableItemTypes 读取可计佣明细类型配置；缺失或非法 JSON 时回退默认仅报名费。
func (uc *CommissionUsecase) billableItemTypes(ctx context.Context) (map[string]struct{}, error) {
	types := defaultBillableItemTypes
	if uc.settings != nil {
		content, err := uc.settings.FindSetting(ctx, systembiz.SettingCommissionBillableItemTypes)
		if err != nil {
			return nil, err
		}
		if content != nil && strings.TrimSpace(content.Value) != "" {
			var configured []string
			if jsonErr := json.Unmarshal([]byte(content.Value), &configured); jsonErr == nil && configured != nil {
				normalized := make([]string, 0, len(configured))
				for _, t := range configured {
					if v := strings.TrimSpace(t); v != "" {
						normalized = append(normalized, v)
					}
				}
				types = normalized
			}
		}
	}
	out := make(map[string]struct{}, len(types))
	for _, t := range types {
		out[t] = struct{}{}
	}
	return out, nil
}

// AccrueForOrder 为已支付订单的可计佣明细生成 pending 佣金（同事务幂等）。
// 订单未支付/无 active 归属/机构非 active/明细不可计佣时跳过且不报错。
func (uc *CommissionUsecase) AccrueForOrder(ctx context.Context, orderID uuid.UUID) error {
	if orderID == uuid.Nil {
		return ErrInvalidInstitutionCommissionParameter
	}
	order, err := uc.repo.LoadOrderForAccrual(ctx, orderID)
	if err != nil {
		return err
	}
	if order.Status != string(orderbiz.StatusPaid) {
		return nil
	}
	billable, err := uc.billableItemTypes(ctx)
	if err != nil {
		return err
	}
	for _, item := range order.Items {
		if _, ok := billable[item.ItemType]; !ok {
			continue
		}
		if item.EventID == uuid.Nil || item.PlayerID == uuid.Nil {
			continue
		}
		attr, err := uc.attributions.FindActive(ctx, item.EventID, item.PlayerID)
		if err != nil {
			if errors.Is(err, ErrAttributionNotFound) {
				continue
			}
			return err
		}
		inst, err := uc.institutions.FindByID(ctx, attr.InstitutionID)
		if err != nil {
			if errors.Is(err, ErrInstitutionNotFound) {
				continue
			}
			return err
		}
		if inst.Status != StatusActive {
			continue
		}
		rate, err := uc.rates.ResolveCommissionRate(ctx, item.EventID, attr.InstitutionID)
		if err != nil {
			return err
		}
		commission, created, err := uc.createCommission(ctx, &InstitutionCommission{
			InstitutionID:    attr.InstitutionID,
			AttributionID:    attr.ID,
			EventID:          item.EventID,
			RegistrationID:   item.RegistrationID,
			OrderID:          orderID,
			OrderItemID:      item.OrderItemID,
			BaseAmount:       item.Amount,
			CommissionRate:   rate,
			CommissionAmount: calculateCommissionAmount(item.Amount, rate),
			Status:           CommissionStatusPending,
		}, item)
		if err != nil {
			return err
		}
		if created {
			if err := uc.applyCommissionBalance(ctx, commission); err != nil {
				return err
			}
			slog.Info("commission.accrued",
				"commission_id", commission.ID.String(),
				"institution_id", commission.InstitutionID.String(),
				"order_id", commission.OrderID.String(),
				"order_item_id", commission.OrderItemID.String(),
				"base_amount", commission.BaseAmount,
				"commission_rate", commission.CommissionRate,
				"commission_amount", commission.CommissionAmount,
			)
		}
	}
	return nil
}

// BackfillPaidOrderCommissions 为认领审批通过的选手补建已支付订单的佣金。
// 认领仅支持已结束赛事：赛事为 finished 时佣金直接置为 settled 并计入可提现余额，
// 其余状态仍为 pending 待结算。在审批事务内以同一 ctx 调用即可参与事务回滚。
func (uc *CommissionUsecase) BackfillPaidOrderCommissions(
	ctx context.Context,
	eventID, playerID, institutionID, attributionID uuid.UUID,
) error {
	if eventID == uuid.Nil || playerID == uuid.Nil || institutionID == uuid.Nil || attributionID == uuid.Nil {
		return ErrInvalidInstitutionCommissionParameter
	}
	inst, err := uc.institutions.FindByID(ctx, institutionID)
	if err != nil {
		if errors.Is(err, ErrInstitutionNotFound) {
			return nil
		}
		return err
	}
	if inst.Status != StatusActive {
		return nil
	}
	// 已结束赛事的佣金直接生效，无需等待结算窗口或后台手动结算
	var evStatus eventbiz.EventStatus
	if uc.events != nil {
		ev, err := uc.events.FindByID(ctx, eventID)
		if err != nil {
			return err
		}
		evStatus = ev.Status
	}
	settleImmediately := evStatus == eventbiz.EventStatusFinished
	now := time.Now().UTC()
	items, err := uc.repo.FindBackfillableItems(ctx, eventID, playerID)
	if err != nil {
		return err
	}
	billable, err := uc.billableItemTypes(ctx)
	if err != nil {
		return err
	}
	for _, item := range items {
		if _, ok := billable[item.ItemType]; !ok {
			continue
		}
		if item.EventID != eventID || item.PlayerID != playerID {
			continue
		}
		rate, err := uc.rates.ResolveCommissionRate(ctx, eventID, institutionID)
		if err != nil {
			return err
		}
		status := CommissionStatusPending
		var settledAt *time.Time
		if settleImmediately {
			status = CommissionStatusSettled
			settled := now
			settledAt = &settled
		}
		commission, created, err := uc.createCommission(ctx, &InstitutionCommission{
			InstitutionID:    institutionID,
			AttributionID:    attributionID,
			EventID:          eventID,
			RegistrationID:   item.RegistrationID,
			OrderID:          item.OrderID,
			OrderItemID:      item.OrderItemID,
			BaseAmount:       item.Amount,
			CommissionRate:   rate,
			CommissionAmount: calculateCommissionAmount(item.Amount, rate),
			Status:           status,
			SettledAt:        settledAt,
		}, item)
		if err != nil {
			return err
		}
		if created {
			if err := uc.applyCommissionBalance(ctx, commission); err != nil {
				return err
			}
			if settleImmediately {
				if err := uc.applySettleBalance(ctx, commission); err != nil {
					return err
				}
			}
			slog.Info("commission.accrued",
				"commission_id", commission.ID.String(),
				"institution_id", commission.InstitutionID.String(),
				"order_id", commission.OrderID.String(),
				"order_item_id", commission.OrderItemID.String(),
				"base_amount", commission.BaseAmount,
				"commission_rate", commission.CommissionRate,
				"commission_amount", commission.CommissionAmount,
			)
		}
	}
	return nil
}

// createCommission 写入佣金并补充选手姓名快照。
func (uc *CommissionUsecase) createCommission(
	ctx context.Context,
	in *InstitutionCommission,
	item *CommissionOrderItem,
) (*InstitutionCommission, bool, error) {
	if item != nil && item.PlayerName != "" {
		name := item.PlayerName
		in.PlayerNameSnapshot = &name
	}
	return uc.repo.CreateCommission(ctx, in)
}

// GetCommission 查询佣金详情。
func (uc *CommissionUsecase) GetCommission(ctx context.Context, id uuid.UUID) (*InstitutionCommission, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionCommissionID
	}
	return uc.repo.FindByID(ctx, id)
}

// ListCommissions 按 ListOption 查询佣金列表。
func (uc *CommissionUsecase) ListCommissions(ctx context.Context, opts ...biz.ListOption) ([]*InstitutionCommission, error) {
	return uc.repo.ListCommissions(ctx, opts...)
}

// applyCommissionBalance 在计提佣金同一事务内增加 pending 余额并写 commission 流水。
func (uc *CommissionUsecase) applyCommissionBalance(ctx context.Context, commission *InstitutionCommission) error {
	if uc.balances == nil || commission == nil || commission.CommissionAmount <= 0 {
		return nil
	}
	commissionID := commission.ID
	_, _, _, err := uc.balances.ApplyBalanceChange(ctx, &BalanceRequest{
		InstitutionID:  commission.InstitutionID,
		Type:           BalanceLogTypeCommission,
		Amount:         commission.CommissionAmount,
		RefID:          &commissionID,
		IdempotencyKey: "commission:" + commission.ID.String(),
	})
	return err
}

// applySettleBalance 在结算同一事务内将 pending 余额转入 available 并写 settle 流水。
func (uc *CommissionUsecase) applySettleBalance(ctx context.Context, commission *InstitutionCommission) error {
	if uc.balances == nil || commission == nil || commission.CommissionAmount <= 0 {
		return nil
	}
	commissionID := commission.ID
	_, _, _, err := uc.balances.ApplyBalanceChange(ctx, &BalanceRequest{
		InstitutionID:  commission.InstitutionID,
		Type:           BalanceLogTypeSettle,
		Amount:         commission.CommissionAmount,
		RefID:          &commissionID,
		IdempotencyKey: "settle:" + commission.ID.String(),
	})
	return err
}

// CancelCommission 取消 pending 佣金并在同一事务内扣减 pending 余额、写 commission_cancel 流水。
// 已取消时幂等返回已有记录；非 pending 状态返回 ErrInstitutionCommissionNotCancelable。
func (uc *CommissionUsecase) CancelCommission(
	ctx context.Context,
	commissionID uuid.UUID,
	reason string,
) (*InstitutionCommission, error) {
	if commissionID == uuid.Nil {
		return nil, ErrInvalidInstitutionCommissionID
	}
	trimmed := strings.TrimSpace(reason)
	var reasonPtr *string
	if trimmed != "" {
		reasonPtr = &trimmed
	}
	var result *InstitutionCommission
	err := uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
		updated, transitioned, err := uc.repo.CancelCommission(txCtx, commissionID, reasonPtr, time.Now().UTC())
		if err != nil {
			return err
		}
		if transitioned && updated.CommissionAmount > 0 && uc.balances != nil {
			cid := updated.ID
			if _, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
				InstitutionID:  updated.InstitutionID,
				Type:           BalanceLogTypeCommissionCancel,
				Amount:         updated.CommissionAmount,
				RefID:          &cid,
				IdempotencyKey: "commission_cancel:" + updated.ID.String(),
			}); err != nil {
				return err
			}
		}
		result = updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	slog.Info("commission.canceled",
		"commission_id", result.ID.String(),
		"institution_id", result.InstitutionID.String(),
		"commission_amount", result.CommissionAmount,
	)
	return result, nil
}

// 编译期断言：CommissionUsecase 实现认领补建接口。
var _ CommissionBackfiller = (*CommissionUsecase)(nil)
