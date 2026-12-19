package institution

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// 流水类型枚举（8 种）+ ref_type 枚举，与数据库 institution_balance_logs 保持一致。
const (
	BalanceLogTypeCommission        = "commission"
	BalanceLogTypeSettle            = "settle"
	BalanceLogTypeCommissionCancel  = "commission_cancel"
	BalanceLogTypeCommissionReverse = "commission_reverse"
	BalanceLogTypeWithdrawFreeze    = "withdraw_freeze"
	BalanceLogTypeWithdrawSuccess   = "withdraw_success"
	BalanceLogTypeWithdrawUnfreeze  = "withdraw_unfreeze"
	BalanceLogTypeAdjust            = "adjust"

	BalanceRefTypeCommission = "commission"
	BalanceRefTypeWithdrawal = "withdrawal"
	BalanceRefTypeAdmin      = "admin"

	maxBalanceRemarkRunes = 500
	balanceAuditTarget    = "institution_balance"
)

// ValidBalanceLogType 判断动账类型是否为合法枚举值。
func ValidBalanceLogType(t string) bool {
	switch t {
	case BalanceLogTypeCommission, BalanceLogTypeSettle, BalanceLogTypeCommissionCancel,
		BalanceLogTypeCommissionReverse, BalanceLogTypeWithdrawFreeze, BalanceLogTypeWithdrawSuccess,
		BalanceLogTypeWithdrawUnfreeze, BalanceLogTypeAdjust:
		return true
	default:
		return false
	}
}

// ValidBalanceRefType 判断流水关联类型是否为合法枚举值。
func ValidBalanceRefType(t string) bool {
	switch t {
	case BalanceRefTypeCommission, BalanceRefTypeWithdrawal, BalanceRefTypeAdmin:
		return true
	default:
		return false
	}
}

// InstitutionBalance 是机构余额（DO），三桶余额 + 累计字段。
type InstitutionBalance struct {
	InstitutionID     uuid.UUID
	PendingAmount     int64
	AvailableAmount   int64
	WithdrawingAmount int64
	TotalEarned       int64
	TotalWithdrawn    int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// InstitutionBalanceLog 是机构余额流水（DO），只追加。
type InstitutionBalanceLog struct {
	ID                uuid.UUID
	InstitutionID     uuid.UUID
	Type              string
	Amount            int64
	PendingBefore     int64
	PendingAfter      int64
	AvailableBefore   int64
	AvailableAfter    int64
	WithdrawingBefore int64
	WithdrawingAfter  int64
	RefType           *string
	RefID             *uuid.UUID
	IdempotencyKey    string
	OperatorAdminID   *uuid.UUID
	Remark            *string
	CreatedAt         time.Time
}

// BalanceRequest 是业务意图输入（对外唯一入口）。
type BalanceRequest struct {
	InstitutionID   uuid.UUID
	Type            string
	Amount          int64      // 申请/业务主金额（分），必须 > 0（adjust 除外，用 delta）
	ActualAmount    int64      // 仅 withdraw_success：实际到账金额
	RefID           *uuid.UUID // commission / withdrawal id；adjust 可空
	IdempotencyKey  string
	OperatorAdminID *uuid.UUID // adjust 必填
	Remark          *string
	// adjust 专用三桶增量（至少一个非 0）
	PendingDelta     int64
	AvailableDelta   int64
	WithdrawingDelta int64
}

// BalanceChange 是校验并换算后的原子动账指令，由 BalanceRepo 在同一事务内落库。
type BalanceChange struct {
	InstitutionID          uuid.UUID
	Type                   string
	Amount                 int64
	PendingDelta           int64
	AvailableDelta         int64
	WithdrawingDelta       int64
	TotalEarnedDelta       int64
	TotalWithdrawnDelta    int64
	AllowNegativeAvailable bool
	RefType                *string
	RefID                  *uuid.UUID
	IdempotencyKey         string
	OperatorAdminID        *uuid.UUID
	Remark                 *string
}

// BalanceRepo 是机构余额与流水的持久化接口，由 data 层实现。
// ApplyBalanceChange 必须原子完成"幂等检查 + 条件更新余额 + 写入流水"，
// 并在 ctx 携带事务时加入该事务。
type BalanceRepo interface {
	ApplyBalanceChange(ctx context.Context, change *BalanceChange) (*InstitutionBalanceLog, *InstitutionBalance, bool, error)
	FindBalance(ctx context.Context, institutionID uuid.UUID) (*InstitutionBalance, error)
	ListBalances(ctx context.Context, opts ...biz.ListOption) ([]*InstitutionBalance, error)
	ListBalanceLogs(ctx context.Context, opts ...biz.ListOption) ([]*InstitutionBalanceLog, error)
	// FindBalanceLogByIdempotencyKey 按幂等键查询流水；不存在时返回 (nil, nil)。
	FindBalanceLogByIdempotencyKey(ctx context.Context, key string) (*InstitutionBalanceLog, error)
}

// BalanceUsecase 负责机构余额三桶原子变更、查询与后台手工调账。
type BalanceUsecase struct {
	repo     BalanceRepo
	recorder audit.Recorder
}

// NewBalanceUsecase 创建机构余额用例。
func NewBalanceUsecase(repo BalanceRepo, recorder audit.Recorder) *BalanceUsecase {
	return &BalanceUsecase{repo: repo, recorder: recorder}
}

// buildBalanceChange 校验业务意图并换算为三桶增量。
func buildBalanceChange(req *BalanceRequest) (*BalanceChange, error) {
	if req == nil {
		return nil, invalidBalanceParam("余额变动请求不能为空")
	}
	if req.InstitutionID == uuid.Nil {
		return nil, invalidBalanceParam("机构 ID 不能为空")
	}
	if !ValidBalanceLogType(req.Type) {
		return nil, ErrInvalidInstitutionBalanceChangeType
	}
	key := strings.TrimSpace(req.IdempotencyKey)
	if key == "" {
		return nil, invalidBalanceParam("幂等键不能为空")
	}
	var remark *string
	if req.Remark != nil {
		trimmed := strings.TrimSpace(*req.Remark)
		if utf8.RuneCountInString(trimmed) > maxBalanceRemarkRunes {
			return nil, invalidBalanceParam("备注不能超过 %d 字", maxBalanceRemarkRunes)
		}
		if trimmed != "" {
			remark = &trimmed
		}
	}

	change := &BalanceChange{
		InstitutionID:   req.InstitutionID,
		Type:            req.Type,
		Amount:          req.Amount,
		RefID:           req.RefID,
		IdempotencyKey:  key,
		OperatorAdminID: req.OperatorAdminID,
		Remark:          remark,
	}

	switch req.Type {
	case BalanceLogTypeCommission:
		if req.Amount <= 0 || req.RefID == nil {
			return nil, invalidBalanceParam("佣金计提必须提供正数金额与佣金 ID")
		}
		refType := BalanceRefTypeCommission
		change.RefType = &refType
		change.PendingDelta = req.Amount

	case BalanceLogTypeSettle:
		if req.Amount <= 0 || req.RefID == nil {
			return nil, invalidBalanceParam("佣金结算必须提供正数金额与佣金 ID")
		}
		refType := BalanceRefTypeCommission
		change.RefType = &refType
		change.PendingDelta = -req.Amount
		change.AvailableDelta = req.Amount
		change.TotalEarnedDelta = req.Amount

	case BalanceLogTypeCommissionCancel:
		if req.Amount <= 0 || req.RefID == nil {
			return nil, invalidBalanceParam("佣金取消必须提供正数金额与佣金 ID")
		}
		refType := BalanceRefTypeCommission
		change.RefType = &refType
		change.PendingDelta = -req.Amount

	case BalanceLogTypeCommissionReverse:
		if req.Amount <= 0 || req.RefID == nil {
			return nil, invalidBalanceParam("佣金冲正必须提供正数金额与佣金 ID")
		}
		refType := BalanceRefTypeCommission
		change.RefType = &refType
		change.AvailableDelta = -req.Amount
		change.TotalEarnedDelta = -req.Amount
		// 已结算佣金冲正允许 available 为负
		change.AllowNegativeAvailable = true

	case BalanceLogTypeWithdrawFreeze:
		if req.Amount <= 0 || req.RefID == nil {
			return nil, invalidBalanceParam("提现冻结必须提供正数金额与提现单 ID")
		}
		refType := BalanceRefTypeWithdrawal
		change.RefType = &refType
		change.AvailableDelta = -req.Amount
		change.WithdrawingDelta = req.Amount

	case BalanceLogTypeWithdrawSuccess:
		if req.Amount <= 0 || req.RefID == nil {
			return nil, invalidBalanceParam("提现成功必须提供正数金额与提现单 ID")
		}
		if req.ActualAmount < 0 || req.ActualAmount > req.Amount {
			return nil, invalidBalanceParam("实际到账金额必须在 0 与申请金额之间")
		}
		refType := BalanceRefTypeWithdrawal
		change.RefType = &refType
		change.WithdrawingDelta = -req.Amount
		change.TotalWithdrawnDelta = req.ActualAmount

	case BalanceLogTypeWithdrawUnfreeze:
		if req.Amount <= 0 || req.RefID == nil {
			return nil, invalidBalanceParam("提现解冻必须提供正数金额与提现单 ID")
		}
		refType := BalanceRefTypeWithdrawal
		change.RefType = &refType
		change.WithdrawingDelta = -req.Amount
		change.AvailableDelta = req.Amount

	case BalanceLogTypeAdjust:
		if req.OperatorAdminID == nil {
			return nil, invalidBalanceParam("手工调账必须提供操作管理员 ID")
		}
		if remark == nil {
			return nil, invalidBalanceParam("手工调账必须填写备注")
		}
		if req.PendingDelta == 0 && req.AvailableDelta == 0 && req.WithdrawingDelta == 0 {
			return nil, invalidBalanceParam("手工调账至少需要一个非 0 的桶增量")
		}
		refType := BalanceRefTypeAdmin
		change.RefType = &refType
		change.PendingDelta = req.PendingDelta
		change.AvailableDelta = req.AvailableDelta
		change.WithdrawingDelta = req.WithdrawingDelta
		amount := req.Amount
		if amount <= 0 {
			amount = absInt64(req.PendingDelta) + absInt64(req.AvailableDelta) + absInt64(req.WithdrawingDelta)
		}
		if amount <= 0 {
			return nil, invalidBalanceParam("手工调账金额必须为正数")
		}
		change.Amount = amount
	}
	return change, nil
}

func invalidBalanceParam(format string, args ...any) error {
	return errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_BALANCE_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// ApplyBalanceChange 校验请求并原子执行动账（同事务更新余额 + 写流水，幂等）。
// 返回流水、动账后余额与是否新建（false 表示命中幂等键返回已有流水）。
func (uc *BalanceUsecase) ApplyBalanceChange(
	ctx context.Context,
	req *BalanceRequest,
) (*InstitutionBalanceLog, *InstitutionBalance, bool, error) {
	change, err := buildBalanceChange(req)
	if err != nil {
		return nil, nil, false, err
	}
	return uc.repo.ApplyBalanceChange(ctx, change)
}

// GetBalance 查询机构余额。
func (uc *BalanceUsecase) GetBalance(ctx context.Context, institutionID uuid.UUID) (*InstitutionBalance, error) {
	if institutionID == uuid.Nil {
		return nil, invalidBalanceParam("机构 ID 不能为空")
	}
	return uc.repo.FindBalance(ctx, institutionID)
}

// ListBalances 按 ListOption 查询机构余额列表。
func (uc *BalanceUsecase) ListBalances(ctx context.Context, opts ...biz.ListOption) ([]*InstitutionBalance, error) {
	return uc.repo.ListBalances(ctx, opts...)
}

// ListBalanceLogs 按 ListOption 查询机构余额流水。
func (uc *BalanceUsecase) ListBalanceLogs(ctx context.Context, opts ...biz.ListOption) ([]*InstitutionBalanceLog, error) {
	return uc.repo.ListBalanceLogs(ctx, opts...)
}

// HasAppliedKey 判断给定幂等键是否已产生流水，用于业务层幂等重放保护。
func (uc *BalanceUsecase) HasAppliedKey(ctx context.Context, key string) (bool, error) {
	if uc == nil || uc.repo == nil || strings.TrimSpace(key) == "" {
		return false, nil
	}
	logEntry, err := uc.repo.FindBalanceLogByIdempotencyKey(ctx, strings.TrimSpace(key))
	if err != nil {
		return false, err
	}
	return logEntry != nil, nil
}

// AdjustBalance 后台手工调账：校验管理员、生成幂等键（缺省时）、写流水并记录审计。
func (uc *BalanceUsecase) AdjustBalance(
	ctx context.Context,
	req *BalanceRequest,
) (*InstitutionBalanceLog, *InstitutionBalance, bool, error) {
	if req == nil {
		return nil, nil, false, invalidBalanceParam("余额调整请求不能为空")
	}
	if req.Type == "" {
		req.Type = BalanceLogTypeAdjust
	}
	if req.Type != BalanceLogTypeAdjust {
		return nil, nil, false, ErrInvalidInstitutionBalanceChangeType
	}
	if req.OperatorAdminID == nil {
		req.OperatorAdminID = audit.AdminID(ctx)
	}
	if req.OperatorAdminID == nil {
		return nil, nil, false, invalidBalanceParam("手工调账必须提供操作管理员 ID")
	}
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		req.IdempotencyKey = "adjust:" + uuid.NewString()
	}
	logEntry, balance, created, err := uc.ApplyBalanceChange(ctx, req)
	if err != nil {
		return nil, nil, false, err
	}
	if created {
		detail := map[string]any{
			"institution_id":     req.InstitutionID.String(),
			"log_id":             logEntry.ID.String(),
			"type":               logEntry.Type,
			"amount":             logEntry.Amount,
			"pending_delta":      logEntry.PendingAfter - logEntry.PendingBefore,
			"available_delta":    logEntry.AvailableAfter - logEntry.AvailableBefore,
			"withdrawing_delta":  logEntry.WithdrawingAfter - logEntry.WithdrawingBefore,
			"pending_before":     logEntry.PendingBefore,
			"pending_after":      logEntry.PendingAfter,
			"available_before":   logEntry.AvailableBefore,
			"available_after":    logEntry.AvailableAfter,
			"withdrawing_before": logEntry.WithdrawingBefore,
			"withdrawing_after":  logEntry.WithdrawingAfter,
			"idempotency_key":    logEntry.IdempotencyKey,
			"remark":             logEntry.Remark,
		}
		entry := audit.NewEntry(ctx, audit.ActionInstitutionBalanceAdjust, balanceAuditTarget,
			req.InstitutionID.String(), detail)
		if entry.AdminID == nil {
			admin := req.OperatorAdminID
			entry.AdminID = admin
		}
		audit.Emit(ctx, uc.recorder, entry)
	}
	return logEntry, balance, created, nil
}
