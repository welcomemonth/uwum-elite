package institution

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

// 收款渠道枚举，与数据库 institution_payout_accounts.channel 保持一致。
const (
	ChannelWxTransfer   = "wx_transfer"
	ChannelBankTransfer = "bank_transfer"
)

// 收款账户状态枚举，与数据库 institution_payout_accounts.status 保持一致。
const (
	PayoutStatusActive   = "active"
	PayoutStatusDisabled = "disabled"
)

// 收款账户字段校验限制。
const (
	maxPayoutWxAppIDRunes     = 64
	maxPayoutWxOpenIDRunes    = 128
	maxPayoutPayeeNameRunes   = 50
	maxPayoutBankNameRunes    = 100
	maxPayoutBankAccountRunes = 64
	maxPayoutBankHolderRunes  = 50
)

// 收款账户审计目标类型。
const payoutAccountTargetType = "institution_payout_account"

// InstitutionPayoutAccount 是机构收款账户领域模型（DO），不依赖 proto 与存储结构。
// 同一机构最多仅有一条 active 默认收款账户；收款敏感字段仅在 DO 内保存原始值，
// 对外响应与审计详情统一脱敏。
type InstitutionPayoutAccount struct {
	ID            uuid.UUID
	InstitutionID uuid.UUID
	Channel       string
	WxAppID       *string
	WxOpenID      *string
	PayeeName     string
	BankName      *string
	BankAccount   *string
	BankHolder    *string
	Verified      bool
	IsDefault     bool
	Status        string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// IsActive 判断收款账户是否处于 active 状态。
func (a *InstitutionPayoutAccount) IsActive() bool {
	return a != nil && a.Status == PayoutStatusActive
}

// InstitutionPayoutAccountRepo 是机构收款账户的持久化接口，由 data 层实现。
type InstitutionPayoutAccountRepo interface {
	FindByID(context.Context, uuid.UUID) (*InstitutionPayoutAccount, error)
	// FindDefaultByInstitution 查询机构当前 active 默认收款账户，不存在返回 ErrInstitutionPayoutAccountNotFound。
	FindDefaultByInstitution(context.Context, uuid.UUID) (*InstitutionPayoutAccount, error)
	ListAll(context.Context, ...biz.ListOption) ([]*InstitutionPayoutAccount, error)
	ListByInstitution(context.Context, uuid.UUID, ...biz.ListOption) ([]*InstitutionPayoutAccount, error)
	// Create 创建账户；IsDefault=true 时在事务内取消该机构原 active 默认后再创建。
	Create(context.Context, *InstitutionPayoutAccount) (*InstitutionPayoutAccount, error)
	Update(context.Context, *InstitutionPayoutAccount) (*InstitutionPayoutAccount, error)
	// Disable 在同一机构范围内停用账户，置 status=disabled 且 is_default=false；幂等。
	Disable(context.Context, uuid.UUID, uuid.UUID, time.Time) (*InstitutionPayoutAccount, error)
	// SetDefault 在事务内取消该机构旧 active 默认并设置目标账户为默认；目标非 active 返回 ErrInstitutionPayoutAccountDisabled。
	SetDefault(context.Context, uuid.UUID, uuid.UUID, time.Time) (*InstitutionPayoutAccount, error)
	SetVerified(context.Context, uuid.UUID, bool, time.Time) (*InstitutionPayoutAccount, error)
}

// InstitutionPayoutAccountUsecase 负责机构收款账户的维护、默认切换与后台核验。
type InstitutionPayoutAccountUsecase struct {
	repo     InstitutionPayoutAccountRepo
	accounts *InstitutionAccountUsecase
	recorder audit.Recorder
}

// NewInstitutionPayoutAccountUsecase 创建机构收款账户用例。
func NewInstitutionPayoutAccountUsecase(
	repo InstitutionPayoutAccountRepo,
	accounts *InstitutionAccountUsecase,
	recorder audit.Recorder,
) *InstitutionPayoutAccountUsecase {
	return &InstitutionPayoutAccountUsecase{repo: repo, accounts: accounts, recorder: recorder}
}

// payoutAccountAuditView 构造写入 admin_logs.detail 的脱敏快照。
// 不包含 wx_openid / bank_account / bank_holder / payee_name 明文。
func payoutAccountAuditView(a *InstitutionPayoutAccount) map[string]any {
	if a == nil {
		return nil
	}
	return map[string]any{
		"id":                  a.ID.String(),
		"institution_id":      a.InstitutionID.String(),
		"channel":             a.Channel,
		"wx_app_id":           conv.DerefString(a.WxAppID),
		"wx_openid_masked":    mask.OpenID(conv.DerefString(a.WxOpenID)),
		"payee_name_masked":   mask.Name(a.PayeeName),
		"bank_name":           conv.DerefString(a.BankName),
		"bank_account_masked": mask.BankAccount(conv.DerefString(a.BankAccount)),
		"bank_holder_masked":  mask.Name(conv.DerefString(a.BankHolder)),
		"verified":            a.Verified,
		"is_default":          a.IsDefault,
		"status":              a.Status,
	}
}

// emitAudit 写入机构收款账户操作审计；审计失败由 audit.Emit 吞掉，不阻断主流程。
func (uc *InstitutionPayoutAccountUsecase) emitAudit(
	ctx context.Context,
	action string,
	before, after *InstitutionPayoutAccount,
	extra map[string]any,
) {
	target := after
	if target == nil {
		target = before
	}
	if target == nil {
		return
	}
	detail := map[string]any{
		"institution_id": target.InstitutionID.String(),
		"before":         payoutAccountAuditView(before),
		"after":          payoutAccountAuditView(after),
	}
	for k, v := range extra {
		detail[k] = v
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, action, payoutAccountTargetType, target.ID.String(), detail))
}

// normalizePayoutAccount 校验并归一化收款账户字段：
// 裁剪空白、清理银行账号内空白、清空与当前渠道无关的字段。
func normalizePayoutAccount(in *InstitutionPayoutAccount) error {
	if in == nil {
		return invalidPayoutParam("收款账户信息不能为空")
	}
	in.Channel = strings.TrimSpace(in.Channel)
	switch in.Channel {
	case ChannelWxTransfer:
		in.WxAppID = conv.TrimStringPtr(in.WxAppID)
		in.WxOpenID = conv.TrimStringPtr(in.WxOpenID)
		if in.WxAppID == nil {
			return invalidPayoutParam("微信转账渠道必须填写 wx_app_id")
		}
		if utf8.RuneCountInString(*in.WxAppID) > maxPayoutWxAppIDRunes {
			return invalidPayoutParam("wx_app_id 不能超过 %d 字", maxPayoutWxAppIDRunes)
		}
		if in.WxOpenID == nil {
			return invalidPayoutParam("微信转账渠道必须填写 wx_openid")
		}
		if utf8.RuneCountInString(*in.WxOpenID) > maxPayoutWxOpenIDRunes {
			return invalidPayoutParam("wx_openid 不能超过 %d 字", maxPayoutWxOpenIDRunes)
		}
		in.PayeeName = strings.TrimSpace(in.PayeeName)
		if in.PayeeName == "" {
			return invalidPayoutParam("微信转账渠道必须填写收款人姓名")
		}
		if utf8.RuneCountInString(in.PayeeName) > maxPayoutPayeeNameRunes {
			return invalidPayoutParam("收款人姓名不能超过 %d 字", maxPayoutPayeeNameRunes)
		}
		// 清理与渠道无关的对公字段
		in.BankName = nil
		in.BankAccount = nil
		in.BankHolder = nil
	case ChannelBankTransfer:
		in.BankName = conv.TrimStringPtr(in.BankName)
		in.BankHolder = conv.TrimStringPtr(in.BankHolder)
		in.BankAccount = normalizeBankAccount(in.BankAccount)
		in.PayeeName = strings.TrimSpace(in.PayeeName)
		if in.PayeeName == "" {
			return invalidPayoutParam("收款人姓名不能为空")
		}
		if utf8.RuneCountInString(in.PayeeName) > maxPayoutPayeeNameRunes {
			return invalidPayoutParam("收款人姓名不能超过 %d 字", maxPayoutPayeeNameRunes)
		}
		if in.BankName == nil {
			return invalidPayoutParam("对公渠道必须填写开户行")
		}
		if utf8.RuneCountInString(*in.BankName) > maxPayoutBankNameRunes {
			return invalidPayoutParam("开户行不能超过 %d 字", maxPayoutBankNameRunes)
		}
		if in.BankAccount == nil {
			return invalidPayoutParam("对公渠道必须填写银行账号")
		}
		if utf8.RuneCountInString(*in.BankAccount) > maxPayoutBankAccountRunes {
			return invalidPayoutParam("银行账号不能超过 %d 位", maxPayoutBankAccountRunes)
		}
		if in.BankHolder == nil {
			return invalidPayoutParam("对公渠道必须填写对公户名")
		}
		if utf8.RuneCountInString(*in.BankHolder) > maxPayoutBankHolderRunes {
			return invalidPayoutParam("对公户名不能超过 %d 字", maxPayoutBankHolderRunes)
		}
		// 清理与渠道无关的微信字段
		in.WxAppID = nil
		in.WxOpenID = nil
	default:
		return invalidPayoutParam("收款渠道不合法（仅支持 %s / %s）", ChannelWxTransfer, ChannelBankTransfer)
	}
	return nil
}

// normalizeBankAccount 去除银行卡号中的全部空白字符，空值返回 nil。
func normalizeBankAccount(raw *string) *string {
	if raw == nil {
		return nil
	}
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, *raw)
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return nil
	}
	return &cleaned
}

// sameOptionalString 判断两个可空字符串是否完全相同。
func sameOptionalString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// payoutFieldsChanged 判断更新前后收款字段是否发生变化（决定是否重置 verified）。
func payoutFieldsChanged(a, b *InstitutionPayoutAccount) bool {
	return a.Channel != b.Channel ||
		!sameOptionalString(a.WxAppID, b.WxAppID) ||
		!sameOptionalString(a.WxOpenID, b.WxOpenID) ||
		a.PayeeName != b.PayeeName ||
		!sameOptionalString(a.BankName, b.BankName) ||
		!sameOptionalString(a.BankAccount, b.BankAccount) ||
		!sameOptionalString(a.BankHolder, b.BankHolder)
}

// Create 机构端创建收款账户。
// 仅 active 账号 + active 机构可写；institution_id 强制取自 token；
// verified 恒由后台核验接口维护，创建时为 false；is_default 可由创建请求指定。
func (uc *InstitutionPayoutAccountUsecase) Create(
	ctx context.Context,
	accountID, institutionID uuid.UUID,
	in *InstitutionPayoutAccount,
) (*InstitutionPayoutAccount, error) {
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	if err := normalizePayoutAccount(in); err != nil {
		return nil, err
	}
	created, err := uc.repo.Create(ctx, &InstitutionPayoutAccount{
		InstitutionID: institutionID,
		Channel:       in.Channel,
		WxAppID:       in.WxAppID,
		WxOpenID:      in.WxOpenID,
		PayeeName:     in.PayeeName,
		BankName:      in.BankName,
		BankAccount:   in.BankAccount,
		BankHolder:    in.BankHolder,
		Verified:      false,
		IsDefault:     in.IsDefault,
		Status:        PayoutStatusActive,
	})
	if err != nil {
		return nil, err
	}
	uc.emitAudit(ctx, audit.ActionInstitutionPayoutAccountCreate, nil, created, map[string]any{
		"operator_account_id": accountID.String(),
	})
	return created, nil
}

// GetForUpdate 机构端更新前读取本机构收款账户原始字段（供 service 层 fieldmask 合并），
// 仅 active 账号 + active 机构可调用；跨机构统一返回 NotFound。
func (uc *InstitutionPayoutAccountUsecase) GetForUpdate(
	ctx context.Context,
	accountID, institutionID, id uuid.UUID,
) (*InstitutionPayoutAccount, error) {
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionPayoutAccountID
	}
	acct, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if acct.InstitutionID != institutionID {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	return acct, nil
}

// Update 机构端更新收款账户收款字段；不允许越权操作其他机构账户，不支持修改状态/默认/核验。
// 收款字段发生变化时重置 verified=false，需后台重新核验。
func (uc *InstitutionPayoutAccountUsecase) Update(
	ctx context.Context,
	accountID, institutionID, id uuid.UUID,
	in *InstitutionPayoutAccount,
) (*InstitutionPayoutAccount, error) {
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionPayoutAccountID
	}
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.InstitutionID != institutionID {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	if !current.IsActive() {
		return nil, ErrInstitutionPayoutAccountDisabled
	}
	if err := normalizePayoutAccount(in); err != nil {
		return nil, err
	}
	next := &InstitutionPayoutAccount{
		ID:            current.ID,
		InstitutionID: current.InstitutionID,
		Channel:       in.Channel,
		WxAppID:       in.WxAppID,
		WxOpenID:      in.WxOpenID,
		PayeeName:     in.PayeeName,
		BankName:      in.BankName,
		BankAccount:   in.BankAccount,
		BankHolder:    in.BankHolder,
		Verified:      current.Verified,
		IsDefault:     current.IsDefault,
		Status:        current.Status,
	}
	if payoutFieldsChanged(current, next) {
		next.Verified = false
	}
	updated, err := uc.repo.Update(ctx, next)
	if err != nil {
		return nil, err
	}
	uc.emitAudit(ctx, audit.ActionInstitutionPayoutAccountUpdate, current, updated, map[string]any{
		"operator_account_id": accountID.String(),
	})
	return updated, nil
}

// Disable 机构端停用收款账户并取消默认标记；重复停用幂等。
func (uc *InstitutionPayoutAccountUsecase) Disable(
	ctx context.Context,
	accountID, institutionID, id uuid.UUID,
) (*InstitutionPayoutAccount, error) {
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionPayoutAccountID
	}
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.InstitutionID != institutionID {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	if !current.IsActive() {
		return current, nil
	}
	updated, err := uc.repo.Disable(ctx, institutionID, id, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	uc.emitAudit(ctx, audit.ActionInstitutionPayoutAccountDisable, current, updated, map[string]any{
		"operator_account_id": accountID.String(),
	})
	return updated, nil
}

// SetDefault 机构端设置默认收款账户：事务内取消旧默认并设新默认，仅 active 账户可设为默认。
func (uc *InstitutionPayoutAccountUsecase) SetDefault(
	ctx context.Context,
	accountID, institutionID, id uuid.UUID,
) (*InstitutionPayoutAccount, error) {
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionPayoutAccountID
	}
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.InstitutionID != institutionID {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	if !current.IsActive() {
		return nil, ErrInstitutionPayoutAccountDisabled
	}
	updated, err := uc.repo.SetDefault(ctx, institutionID, id, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	uc.emitAudit(ctx, audit.ActionInstitutionPayoutAccountSetDefault, current, updated, map[string]any{
		"operator_account_id": accountID.String(),
	})
	return updated, nil
}

// List 机构端查询本机构收款账户列表；pending 机构可读，停用机构/账号拒绝。
func (uc *InstitutionPayoutAccountUsecase) List(
	ctx context.Context,
	accountID, institutionID uuid.UUID,
	opts ...biz.ListOption,
) ([]*InstitutionPayoutAccount, error) {
	if _, _, err := uc.accounts.Current(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	return uc.repo.ListByInstitution(ctx, institutionID, opts...)
}

// Get 机构端查询本机构收款账户详情；跨机构账户统一返回 NotFound。
func (uc *InstitutionPayoutAccountUsecase) Get(
	ctx context.Context,
	accountID, institutionID, id uuid.UUID,
) (*InstitutionPayoutAccount, error) {
	if _, _, err := uc.accounts.Current(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionPayoutAccountID
	}
	acct, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if acct.InstitutionID != institutionID {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	return acct, nil
}

// ListAll 后台查询全部机构收款账户（鉴权由 service 层 requireAdmin 负责）。
func (uc *InstitutionPayoutAccountUsecase) ListAll(ctx context.Context, opts ...biz.ListOption) ([]*InstitutionPayoutAccount, error) {
	return uc.repo.ListAll(ctx, opts...)
}

// GetByID 后台按 ID 查询收款账户详情；亦供 T10 提现记录查询使用。
func (uc *InstitutionPayoutAccountUsecase) GetByID(ctx context.Context, id uuid.UUID) (*InstitutionPayoutAccount, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionPayoutAccountID
	}
	return uc.repo.FindByID(ctx, id)
}

// Verify 后台核验收款账户（verified true/false），写入管理员审计日志。
func (uc *InstitutionPayoutAccountUsecase) Verify(ctx context.Context, id uuid.UUID, verified bool) (*InstitutionPayoutAccount, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionPayoutAccountID
	}
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	updated, err := uc.repo.SetVerified(ctx, id, verified, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	uc.emitAudit(ctx, audit.ActionInstitutionPayoutAccountVerify, current, updated, map[string]any{
		"verified": verified,
	})
	return updated, nil
}

// FindDefaultByInstitution 供 T10 提现生成收款快照：
// 返回机构当前 active 默认收款账户（原始未脱敏 DO），不存在返回 ErrInstitutionPayoutAccountNotFound。
func (uc *InstitutionPayoutAccountUsecase) FindDefaultByInstitution(ctx context.Context, institutionID uuid.UUID) (*InstitutionPayoutAccount, error) {
	if institutionID == uuid.Nil {
		return nil, ErrInvalidInstitutionID
	}
	return uc.repo.FindDefaultByInstitution(ctx, institutionID)
}
