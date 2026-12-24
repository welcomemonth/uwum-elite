package institution

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

// 提现单状态枚举，与数据库 institution_withdrawals.status 保持一致。
const (
	WithdrawalStatusPending  = "pending"
	WithdrawalStatusApproved = "approved"
	WithdrawalStatusPaying   = "paying"
	WithdrawalStatusPaid     = "paid"
	WithdrawalStatusFailed   = "failed"
	WithdrawalStatusRejected = "rejected"
)

const (
	maxWithdrawalRequestIDRunes = 128
	maxWithdrawalRemarkRunes    = 500
	maxWithdrawalReasonRunes    = 500
	withdrawalNoAttempts        = 5
	withdrawalAuditTarget       = "institution_withdrawal"
)

// ValidWithdrawalStatus 判断提现单状态是否为合法枚举值。
func ValidWithdrawalStatus(status string) bool {
	switch status {
	case WithdrawalStatusPending, WithdrawalStatusApproved, WithdrawalStatusPaying,
		WithdrawalStatusPaid, WithdrawalStatusFailed, WithdrawalStatusRejected:
		return true
	default:
		return false
	}
}

// InstitutionWithdrawal 是机构提现申请单（DO）。
type InstitutionWithdrawal struct {
	ID                uuid.UUID
	WithdrawalNo      string
	InstitutionID     uuid.UUID
	AccountID         uuid.UUID
	RequestID         *string
	Amount            int64
	Fee               int64
	ActualAmount      int64
	PayoutChannel     string
	PayoutOpenID      *string
	PayoutName        string
	PayoutInfo        *string
	Status            string
	WxTransferNo      string
	WxTransferID      *string
	Attempts          int
	LastError         *string
	ApprovedByAdminID *uuid.UUID
	ApprovedAt        *time.Time
	PaidAt            *time.Time
	FailedAt          *time.Time
	RejectReason      *string
	FailReason        *string
	Remark            *string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// CreateWithdrawalInput 是机构提交提现申请的输入。
type CreateWithdrawalInput struct {
	InstitutionID   uuid.UUID
	AccountID       uuid.UUID
	Amount          int64
	RequestID       *string
	PayoutAccountID *uuid.UUID
	Remark          *string
}

// InstitutionWithdrawalRepo 是机构提现申请的持久化接口，由 data 层实现。
// 所有方法均感知上下文事务（tx context），以便与余额冻结/解冻/扣减同事务。
type InstitutionWithdrawalRepo interface {
	FindByID(context.Context, uuid.UUID) (*InstitutionWithdrawal, error)
	FindByInstitutionRequest(ctx context.Context, institutionID uuid.UUID, requestID string) (*InstitutionWithdrawal, error)
	ListWithdrawals(context.Context, ...biz.ListOption) ([]*InstitutionWithdrawal, error)
	ListByInstitution(ctx context.Context, institutionID uuid.UUID, opts ...biz.ListOption) ([]*InstitutionWithdrawal, error)
	RunInTx(ctx context.Context, fn func(ctx context.Context) error) error
	CreateWithdrawal(context.Context, *InstitutionWithdrawal) (*InstitutionWithdrawal, error)
	// ApproveWithdrawal 条件更新 pending→approved。
	ApproveWithdrawal(ctx context.Context, id, adminID uuid.UUID, now time.Time) (*InstitutionWithdrawal, bool, error)
	// RejectWithdrawal 条件更新 pending→rejected。
	RejectWithdrawal(ctx context.Context, id uuid.UUID, reason string, now time.Time) (*InstitutionWithdrawal, bool, error)
	// StartPay 条件更新 fromStatus→paying，attempts+1。
	StartPay(ctx context.Context, id uuid.UUID, fromStatus string, now time.Time) (*InstitutionWithdrawal, bool, error)
	// MarkPaid 条件更新 paying→paid，写入 wx_transfer_id 与 paid_at。
	MarkPaid(ctx context.Context, id uuid.UUID, transferID string, now time.Time) (*InstitutionWithdrawal, bool, error)
	// MarkFailed 条件更新 paying→failed，写入失败原因与 failed_at。
	MarkFailed(ctx context.Context, id uuid.UUID, reason string, now time.Time) (*InstitutionWithdrawal, bool, error)
}

// InstitutionWithdrawalUsecase 负责机构提现提交、查询、审核、打款与重试。
type InstitutionWithdrawalUsecase struct {
	repo           InstitutionWithdrawalRepo
	accounts       *InstitutionAccountUsecase
	payoutAccounts *InstitutionPayoutAccountUsecase
	balances       *BalanceUsecase
	gateway        TransferGateway
	settings       systembiz.SettingRepo
	recorder       audit.Recorder
}

// NewInstitutionWithdrawalUsecase 创建机构提现用例。
func NewInstitutionWithdrawalUsecase(
	repo InstitutionWithdrawalRepo,
	accounts *InstitutionAccountUsecase,
	payoutAccounts *InstitutionPayoutAccountUsecase,
	balances *BalanceUsecase,
	gateway TransferGateway,
	settings systembiz.SettingRepo,
	recorder audit.Recorder,
) *InstitutionWithdrawalUsecase {
	return &InstitutionWithdrawalUsecase{
		repo:           repo,
		accounts:       accounts,
		payoutAccounts: payoutAccounts,
		balances:       balances,
		gateway:        gateway,
		settings:       settings,
		recorder:       recorder,
	}
}

// withdrawalAuditView 构造提现单审计摘要（敏感收款字段统一脱敏）。
func withdrawalAuditView(w *InstitutionWithdrawal) map[string]any {
	if w == nil {
		return nil
	}
	return map[string]any{
		"id":                   w.ID.String(),
		"withdrawal_no":        w.WithdrawalNo,
		"institution_id":       w.InstitutionID.String(),
		"account_id":           w.AccountID.String(),
		"request_id":           w.RequestID,
		"amount":               w.Amount,
		"fee":                  w.Fee,
		"actual_amount":        w.ActualAmount,
		"payout_channel":       w.PayoutChannel,
		"payout_openid_masked": mask.OpenID(conv.DerefString(w.PayoutOpenID)),
		"payout_name_masked":   mask.Name(w.PayoutName),
		"payout_info_present":  w.PayoutInfo != nil && *w.PayoutInfo != "",
		"status":               w.Status,
		"wx_transfer_no":       w.WxTransferNo,
		"wx_transfer_id":       conv.DerefString(w.WxTransferID),
		"attempts":             w.Attempts,
		"last_error":           conv.DerefString(w.LastError),
		"approved_by_admin_id": derefUUID(w.ApprovedByAdminID),
		"approved_at":          w.ApprovedAt,
		"paid_at":              w.PaidAt,
		"failed_at":            w.FailedAt,
		"reject_reason":        w.RejectReason,
		"fail_reason":          w.FailReason,
		"remark":               w.Remark,
	}
}

func derefUUID(v *uuid.UUID) string {
	if v == nil {
		return ""
	}
	return v.String()
}

// withdrawalFee 读取提现手续费配置（分），缺失或非法值回退 0。
func (uc *InstitutionWithdrawalUsecase) withdrawalFee(ctx context.Context) (int64, error) {
	if uc.settings == nil {
		return 0, nil
	}
	content, err := uc.settings.FindSetting(ctx, systembiz.SettingWithdrawalFee)
	if err != nil {
		return 0, err
	}
	if content == nil || strings.TrimSpace(content.Value) == "" {
		return 0, nil
	}
	raw := strings.TrimSpace(content.Value)
	var fee int64
	parseErr := json.Unmarshal([]byte(raw), &fee)
	if parseErr != nil {
		var decoded string
		if json.Unmarshal([]byte(raw), &decoded) == nil {
			fee, parseErr = strconv.ParseInt(strings.TrimSpace(decoded), 10, 64)
		}
	}
	if parseErr != nil || fee < 0 {
		return 0, nil
	}
	return fee, nil
}

// generateWithdrawalNo 生成单号：前缀 + 14 位时间 + 6 位随机数字。
func generateWithdrawalNo(prefix string) (string, error) {
	const randomDigits = 6
	max := big.NewInt(10)
	var b strings.Builder
	b.WriteString(prefix)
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

// buildPayoutSnapshot 从收款账户生成提现单收款目标快照。
func buildPayoutSnapshot(acct *InstitutionPayoutAccount) (openID *string, info *string, err error) {
	switch acct.Channel {
	case ChannelWxTransfer:
		if acct.WxOpenID == nil || strings.TrimSpace(*acct.WxOpenID) == "" {
			return nil, nil, ErrInvalidInstitutionPayoutAccountParameter
		}
		open := *acct.WxOpenID
		raw, marshalErr := json.Marshal(map[string]string{
			"wx_app_id": conv.DerefString(acct.WxAppID),
		})
		if marshalErr != nil {
			return nil, nil, marshalErr
		}
		s := string(raw)
		return &open, &s, nil
	case ChannelBankTransfer:
		raw, marshalErr := json.Marshal(map[string]string{
			"bank_name":    conv.DerefString(acct.BankName),
			"bank_account": conv.DerefString(acct.BankAccount),
			"bank_holder":  conv.DerefString(acct.BankHolder),
		})
		if marshalErr != nil {
			return nil, nil, marshalErr
		}
		s := string(raw)
		return nil, &s, nil
	default:
		return nil, nil, ErrInvalidInstitutionPayoutAccountParameter
	}
}

// resolvePayoutAccount 解析提现收款账户：指定账户优先，否则使用默认 active 账户；
// 必须属于本机构、处于 active 且已通过后台核验。
func (uc *InstitutionWithdrawalUsecase) resolvePayoutAccount(
	ctx context.Context,
	institutionID uuid.UUID,
	payoutAccountID *uuid.UUID,
) (*InstitutionPayoutAccount, error) {
	var acct *InstitutionPayoutAccount
	var err error
	if payoutAccountID != nil {
		acct, err = uc.payoutAccounts.GetByID(ctx, *payoutAccountID)
		if err != nil {
			return nil, err
		}
		if acct.InstitutionID != institutionID {
			return nil, ErrInstitutionPayoutAccountNotFound
		}
		if !acct.IsActive() {
			return nil, ErrInstitutionPayoutAccountDisabled
		}
	} else {
		acct, err = uc.payoutAccounts.FindDefaultByInstitution(ctx, institutionID)
		if err != nil {
			return nil, err
		}
		if !acct.IsActive() {
			return nil, ErrInstitutionPayoutAccountDisabled
		}
	}
	if !acct.Verified {
		return nil, ErrInstitutionPayoutAccountNotVerified
	}
	return acct, nil
}

// Submit 机构提交提现申请：
//   - 校验账号/机构 active、金额>手续费、收款账户 active 且已核验；
//   - request_id 幂等：同机构同 request_id 返回已有提现单（created=false）；
//   - 同一事务内创建 pending 提现单 + 冻结余额（available→withdrawing）并写 withdraw_freeze 流水。
func (uc *InstitutionWithdrawalUsecase) Submit(
	ctx context.Context,
	in *CreateWithdrawalInput,
) (*InstitutionWithdrawal, bool, error) {
	if in == nil {
		return nil, false, invalidWithdrawalParam("提现申请信息不能为空")
	}
	if in.InstitutionID == uuid.Nil || in.AccountID == uuid.Nil {
		return nil, false, invalidWithdrawalParam("机构 ID 与操作账号不能为空")
	}
	if in.Amount <= 0 {
		return nil, false, invalidWithdrawalParam("提现金额必须大于 0")
	}
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, in.AccountID, in.InstitutionID); err != nil {
		return nil, false, err
	}
	var requestID *string
	if in.RequestID != nil {
		trimmed := strings.TrimSpace(*in.RequestID)
		if trimmed != "" {
			if utf8.RuneCountInString(trimmed) > maxWithdrawalRequestIDRunes {
				return nil, false, invalidWithdrawalParam("request_id 不能超过 %d 字", maxWithdrawalRequestIDRunes)
			}
			requestID = &trimmed
		}
	}
	var remark *string
	if in.Remark != nil {
		trimmed := strings.TrimSpace(*in.Remark)
		if utf8.RuneCountInString(trimmed) > maxWithdrawalRemarkRunes {
			return nil, false, invalidWithdrawalParam("备注不能超过 %d 字", maxWithdrawalRemarkRunes)
		}
		if trimmed != "" {
			remark = &trimmed
		}
	}

	// 幂等：同机构同 request_id 直接返回已有记录
	if requestID != nil {
		existing, err := uc.repo.FindByInstitutionRequest(ctx, in.InstitutionID, *requestID)
		if err == nil {
			return existing, false, nil
		}
		if !errors.Is(err, ErrInstitutionWithdrawalNotFound) {
			return nil, false, err
		}
	}

	fee, err := uc.withdrawalFee(ctx)
	if err != nil {
		return nil, false, err
	}
	if in.Amount <= fee {
		return nil, false, invalidWithdrawalParam("提现金额必须大于手续费 %d", fee)
	}
	actualAmount := in.Amount - fee

	acct, err := uc.resolvePayoutAccount(ctx, in.InstitutionID, in.PayoutAccountID)
	if err != nil {
		return nil, false, err
	}
	payoutOpenID, payoutInfo, err := buildPayoutSnapshot(acct)
	if err != nil {
		return nil, false, err
	}

	var result *InstitutionWithdrawal
	var created bool
	var balanceLogID *uuid.UUID
	for attempt := 0; attempt < withdrawalNoAttempts; attempt++ {
		withdrawalNo, err := generateWithdrawalNo("WD")
		if err != nil {
			return nil, false, err
		}
		wxTransferNo, err := generateWithdrawalNo("WX")
		if err != nil {
			return nil, false, err
		}
		now := time.Now().UTC()
		candidate := &InstitutionWithdrawal{
			WithdrawalNo:  withdrawalNo,
			InstitutionID: in.InstitutionID,
			AccountID:     in.AccountID,
			RequestID:     requestID,
			Amount:        in.Amount,
			Fee:           fee,
			ActualAmount:  actualAmount,
			PayoutChannel: acct.Channel,
			PayoutOpenID:  payoutOpenID,
			PayoutName:    acct.PayeeName,
			PayoutInfo:    payoutInfo,
			Status:        WithdrawalStatusPending,
			WxTransferNo:  wxTransferNo,
			Attempts:      0,
			Remark:        remark,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		result = nil
		created = false
		balanceLogID = nil
		err = uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
			if requestID != nil {
				existing, findErr := uc.repo.FindByInstitutionRequest(txCtx, in.InstitutionID, *requestID)
				if findErr == nil {
					result = existing
					created = false
					return nil
				}
				if !errors.Is(findErr, ErrInstitutionWithdrawalNotFound) {
					return findErr
				}
			}
			createdW, createErr := uc.repo.CreateWithdrawal(txCtx, candidate)
			if createErr != nil {
				return createErr
			}
			wid := createdW.ID
			logEntry, _, _, freezeErr := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
				InstitutionID:   in.InstitutionID,
				Type:            BalanceLogTypeWithdrawFreeze,
				Amount:          in.Amount,
				RefID:           &wid,
				IdempotencyKey:  "withdraw_freeze:" + createdW.ID.String(),
				OperatorAdminID: nil,
				Remark:          remark,
			})
			if freezeErr != nil {
				return freezeErr
			}
			if logEntry != nil {
				id := logEntry.ID
				balanceLogID = &id
			}
			result = createdW
			created = true
			return nil
		})
		if err == nil {
			break
		}
		if errors.Is(err, ErrInstitutionWithdrawalNoConflict) {
			continue
		}
		if errors.Is(err, ErrInstitutionWithdrawalRequestConflict) && requestID != nil {
			if existing, findErr := uc.repo.FindByInstitutionRequest(ctx, in.InstitutionID, *requestID); findErr == nil {
				return existing, false, nil
			}
		}
		return nil, false, err
	}
	if err != nil {
		return nil, false, ErrInstitutionWithdrawalNoConflict
	}
	if result == nil {
		return nil, false, ErrInstitutionWithdrawalNoConflict
	}
	if created {
		detail := withdrawalAuditView(result)
		detail["operator_account_id"] = in.AccountID.String()
		detail["payout_account_id"] = acct.ID.String()
		if balanceLogID != nil {
			detail["balance_log_id"] = balanceLogID.String()
		}
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionInstitutionWithdrawalCreate,
			withdrawalAuditTarget, result.ID.String(), detail))
	}
	return result, created, nil
}

// ListForInstitution 机构端查询本机构提现单（pending 机构可读，停用账号/机构拒绝）。
func (uc *InstitutionWithdrawalUsecase) ListForInstitution(
	ctx context.Context,
	accountID, institutionID uuid.UUID,
	opts ...biz.ListOption,
) ([]*InstitutionWithdrawal, error) {
	if _, _, err := uc.accounts.Current(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	return uc.repo.ListByInstitution(ctx, institutionID, opts...)
}

// GetForInstitution 机构端查询本机构提现单详情；跨机构统一返回 NotFound。
func (uc *InstitutionWithdrawalUsecase) GetForInstitution(
	ctx context.Context,
	accountID, institutionID, id uuid.UUID,
) (*InstitutionWithdrawal, error) {
	if _, _, err := uc.accounts.Current(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionWithdrawalID
	}
	w, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if w.InstitutionID != institutionID {
		return nil, ErrInstitutionWithdrawalNotFound
	}
	return w, nil
}

// ListWithdrawals 后台按 ListOption 查询全部提现单（鉴权由 service 层 requireAdmin 负责）。
func (uc *InstitutionWithdrawalUsecase) ListWithdrawals(ctx context.Context, opts ...biz.ListOption) ([]*InstitutionWithdrawal, error) {
	return uc.repo.ListWithdrawals(ctx, opts...)
}

// GetWithdrawal 后台查询提现单详情。
func (uc *InstitutionWithdrawalUsecase) GetWithdrawal(ctx context.Context, id uuid.UUID) (*InstitutionWithdrawal, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionWithdrawalID
	}
	return uc.repo.FindByID(ctx, id)
}

// Approve 后台同意提现：pending→approved，记录审核管理员与时间并写审计。
func (uc *InstitutionWithdrawalUsecase) Approve(
	ctx context.Context,
	id, adminID uuid.UUID,
) (*InstitutionWithdrawal, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionWithdrawalID
	}
	if adminID == uuid.Nil {
		return nil, invalidWithdrawalParam("审核管理员 ID 不能为空")
	}
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != WithdrawalStatusPending {
		return nil, ErrInvalidInstitutionWithdrawalStatus
	}
	var updated *InstitutionWithdrawal
	err = uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
		u, ok, err := uc.repo.ApproveWithdrawal(txCtx, id, adminID, time.Now().UTC())
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidInstitutionWithdrawalStatus
		}
		updated = u
		return nil
	})
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: &adminID, Action: audit.ActionInstitutionWithdrawalApprove,
		TargetType: withdrawalAuditTarget, TargetID: updated.ID.String(),
		Detail: audit.Change(withdrawalAuditView(current), withdrawalAuditView(updated)),
	})
	return updated, nil
}

// Reject 后台驳回提现：pending→rejected，解冻资金（withdrawing→available）并写 withdraw_unfreeze 流水与审计。
func (uc *InstitutionWithdrawalUsecase) Reject(
	ctx context.Context,
	id, adminID uuid.UUID,
	reason string,
) (*InstitutionWithdrawal, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionWithdrawalID
	}
	if adminID == uuid.Nil {
		return nil, invalidWithdrawalParam("审核管理员 ID 不能为空")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, invalidWithdrawalParam("驳回原因不能为空")
	}
	if utf8.RuneCountInString(reason) > maxWithdrawalReasonRunes {
		return nil, invalidWithdrawalParam("驳回原因不能超过 %d 字", maxWithdrawalReasonRunes)
	}
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != WithdrawalStatusPending {
		return nil, ErrInvalidInstitutionWithdrawalStatus
	}
	var updated *InstitutionWithdrawal
	err = uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
		u, ok, err := uc.repo.RejectWithdrawal(txCtx, id, reason, time.Now().UTC())
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidInstitutionWithdrawalStatus
		}
		wid := u.ID
		remark := reason
		if _, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
			InstitutionID:   u.InstitutionID,
			Type:            BalanceLogTypeWithdrawUnfreeze,
			Amount:          u.Amount,
			RefID:           &wid,
			IdempotencyKey:  "withdraw_unfreeze:" + u.ID.String(),
			OperatorAdminID: &adminID,
			Remark:          &remark,
		}); err != nil {
			return err
		}
		updated = u
		return nil
	})
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: &adminID, Action: audit.ActionInstitutionWithdrawalReject,
		TargetType: withdrawalAuditTarget, TargetID: updated.ID.String(),
		Detail: map[string]any{
			"before":        withdrawalAuditView(current),
			"after":         withdrawalAuditView(updated),
			"reject_reason": reason,
		},
	})
	return updated, nil
}

// Pay 后台打款：approved→paying→paid/failed；成功后 withdrawing-=amount、total_withdrawn+=actual_amount。
func (uc *InstitutionWithdrawalUsecase) Pay(
	ctx context.Context,
	id, adminID uuid.UUID,
) (*InstitutionWithdrawal, error) {
	return uc.pay(ctx, id, adminID, false)
}

// Retry 后台重试打款：failed→paying（重新冻结资金）→paid/failed，复用同一 wx_transfer_no。
func (uc *InstitutionWithdrawalUsecase) Retry(
	ctx context.Context,
	id, adminID uuid.UUID,
) (*InstitutionWithdrawal, error) {
	return uc.pay(ctx, id, adminID, true)
}

func (uc *InstitutionWithdrawalUsecase) pay(
	ctx context.Context,
	id, adminID uuid.UUID,
	retry bool,
) (*InstitutionWithdrawal, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionWithdrawalID
	}
	if adminID == uuid.Nil {
		return nil, invalidWithdrawalParam("操作管理员 ID 不能为空")
	}
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	fromStatus := WithdrawalStatusApproved
	expectedStatus := WithdrawalStatusApproved
	if retry {
		fromStatus = WithdrawalStatusFailed
		expectedStatus = WithdrawalStatusFailed
	}
	if current.Status != expectedStatus {
		return nil, ErrInvalidInstitutionWithdrawalStatus
	}

	// 1. 条件更新到 paying（重试时重新冻结资金）并提交，随后再调用外部转账网关
	var paying *InstitutionWithdrawal
	err = uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
		u, ok, err := uc.repo.StartPay(txCtx, id, fromStatus, time.Now().UTC())
		if err != nil {
			return err
		}
		if !ok {
			return ErrInvalidInstitutionWithdrawalStatus
		}
		if retry {
			wid := u.ID
			if _, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
				InstitutionID:   u.InstitutionID,
				Type:            BalanceLogTypeWithdrawFreeze,
				Amount:          u.Amount,
				RefID:           &wid,
				IdempotencyKey:  fmt.Sprintf("withdraw_freeze:%s:retry:%d", u.ID.String(), u.Attempts),
				OperatorAdminID: &adminID,
			}); err != nil {
				return err
			}
		}
		paying = u
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 2. 调用转账网关（对公渠道由后台确认线下打款后直接视为成功）
	success := true
	transferID := ""
	failReason := ""
	if paying.PayoutChannel == ChannelWxTransfer {
		// 微信商家转账姓名规则：0.3 元以下不允许传 user_name；2000 元及以上必须传真实姓名。
		payeeName, nameErr := transferPayeeName(paying.ActualAmount, paying.PayoutName)
		if nameErr != nil {
			success = false
			failReason = nameErr.Error()
		} else if uc.gateway == nil {
			success = false
			failReason = "transfer gateway not configured"
		} else {
			req := &TransferRequest{
				WithdrawalID: paying.ID,
				WxTransferNo: paying.WxTransferNo,
				Channel:      paying.PayoutChannel,
				WxAppID:      extractWxAppID(paying.PayoutInfo),
				OpenID:       conv.DerefString(paying.PayoutOpenID),
				PayeeName:    payeeName,
				Amount:       paying.ActualAmount,
				Remark:       conv.DerefString(paying.Remark),
				Attempt:      paying.Attempts,
			}
			res, gwErr := uc.gateway.Transfer(ctx, req)
			switch {
			case gwErr != nil:
				success = false
				failReason = gwErr.Error()
			case res == nil:
				success = false
				failReason = "empty transfer result"
			case strings.EqualFold(res.State, TransferStateSuccess):
				success = true
				transferID = res.TransferID
			default:
				success = false
				failReason = strings.TrimSpace(res.FailReason)
				if failReason == "" {
					failReason = "transfer state: " + res.State
				}
			}
		}
	}

	now := time.Now().UTC()
	var finished *InstitutionWithdrawal
	if success {
		err = uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
			u, ok, err := uc.repo.MarkPaid(txCtx, id, transferID, now)
			if err != nil {
				return err
			}
			if !ok {
				return ErrInvalidInstitutionWithdrawalStatus
			}
			wid := u.ID
			if _, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
				InstitutionID:   u.InstitutionID,
				Type:            BalanceLogTypeWithdrawSuccess,
				Amount:          u.Amount,
				ActualAmount:    u.ActualAmount,
				RefID:           &wid,
				IdempotencyKey:  "withdraw_success:" + u.ID.String(),
				OperatorAdminID: &adminID,
			}); err != nil {
				return err
			}
			finished = u
			return nil
		})
		if err != nil {
			return nil, err
		}
	} else {
		if failReason == "" {
			failReason = "transfer failed"
		}
		err = uc.repo.RunInTx(ctx, func(txCtx context.Context) error {
			u, ok, err := uc.repo.MarkFailed(txCtx, id, failReason, now)
			if err != nil {
				return err
			}
			if !ok {
				return ErrInvalidInstitutionWithdrawalStatus
			}
			wid := u.ID
			remark := failReason
			if _, _, _, err := uc.balances.ApplyBalanceChange(txCtx, &BalanceRequest{
				InstitutionID:   u.InstitutionID,
				Type:            BalanceLogTypeWithdrawUnfreeze,
				Amount:          u.Amount,
				RefID:           &wid,
				IdempotencyKey:  fmt.Sprintf("withdraw_unfreeze:%s:fail:%d", u.ID.String(), u.Attempts),
				OperatorAdminID: &adminID,
				Remark:          &remark,
			}); err != nil {
				return err
			}
			finished = u
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	action := audit.ActionInstitutionWithdrawalPay
	if retry {
		action = audit.ActionInstitutionWithdrawalRetry
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: &adminID, Action: action,
		TargetType: withdrawalAuditTarget, TargetID: finished.ID.String(),
		Detail: map[string]any{
			"before":         withdrawalAuditView(current),
			"after":          withdrawalAuditView(finished),
			"retry":          retry,
			"attempt":        finished.Attempts,
			"fail_reason":    failReason,
			"wx_transfer_no": finished.WxTransferNo,
		},
	})
	return finished, nil
}

// 微信商家转账收款人姓名金额门槛（单位：分）：
//   - 实际转账金额 < 0.3 元（30 分）：不允许传 user_name，否则微信会拒绝请求；
//   - 实际转账金额 >= 2000 元（200000 分）：必须传与收款微信实名一致的真实姓名；
//   - 其余区间：可选传入，传入时须与微信实名一致。
const (
	wechatTransferNameHiddenBelow  int64 = 30
	wechatTransferNameRequiredFrom int64 = 200000
)

// transferPayeeName 按金额规则计算本次转账应传给微信的收款人姓名。
func transferPayeeName(amount int64, payeeName string) (string, error) {
	name := strings.TrimSpace(payeeName)
	if amount < wechatTransferNameHiddenBelow {
		return "", nil
	}
	if amount >= wechatTransferNameRequiredFrom && name == "" {
		return "", fmt.Errorf("单笔转账金额满 2000 元必须提供收款人真实姓名")
	}
	return name, nil
}

// extractWxAppID 从 payout_info 快照中读取微信 AppID。
func extractWxAppID(payoutInfo *string) string {
	if payoutInfo == nil || strings.TrimSpace(*payoutInfo) == "" {
		return ""
	}
	var info map[string]string
	if err := json.Unmarshal([]byte(*payoutInfo), &info); err != nil {
		return ""
	}
	return strings.TrimSpace(info["wx_app_id"])
}
