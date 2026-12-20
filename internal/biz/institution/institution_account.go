package institution

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"golang.org/x/crypto/bcrypt"
)

// 机构登录账号状态枚举。
const (
	AccountStatusActive   = "active"
	AccountStatusDisabled = "disabled"
)

// 机构账号字段校验限制。
const (
	minInstitutionPasswordLength = 8
	maxInstitutionPasswordBytes  = 72 // bcrypt 最大输入长度
	maxDisplayNameRunes          = 50
)

// 大陆手机号格式：1 开头，第二位 3-9，共 11 位数字。
var mainlandPhonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// InstitutionAccount 是机构登录账号领域模型（DO），不依赖 proto 与存储结构。
type InstitutionAccount struct {
	ID            uuid.UUID
	InstitutionID uuid.UUID
	LoginPhone    string
	PasswordHash  string
	// Password 仅在创建/重置密码时承载明文输入，不落库、不返回。
	Password    string
	DisplayName *string
	Status      string
	LastLoginAt *time.Time
	// 微信公众号登录绑定信息（为空表示未绑定）
	WechatAppID     *string
	WechatOpenID    *string
	WechatUnionID   *string
	WechatNickname  *string
	WechatAvatarURL *string
	WechatBoundAt   *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// WechatBinding 是机构账号绑定微信公众号的身份信息。
type WechatBinding struct {
	AppID     string
	OpenID    string
	UnionID   *string
	Nickname  *string
	AvatarURL *string
	BoundAt   time.Time
}

// HasWechatBinding 判断账号是否已绑定微信。
func (a *InstitutionAccount) HasWechatBinding() bool {
	return a != nil && a.WechatAppID != nil && *a.WechatAppID != "" && a.WechatOpenID != nil && *a.WechatOpenID != ""
}

// IsActive 判断账号是否处于 active 状态。
func (a *InstitutionAccount) IsActive() bool {
	return a != nil && a.Status == AccountStatusActive
}

// InstitutionAccountRepo 是机构登录账号的持久化接口，由 data 层实现。
type InstitutionAccountRepo interface {
	FindByID(context.Context, uuid.UUID) (*InstitutionAccount, error)
	FindByLoginPhone(context.Context, string) (*InstitutionAccount, error)
	ListAccounts(context.Context, ...biz.ListOption) ([]*InstitutionAccount, error)
	CreateAccount(context.Context, *InstitutionAccount) (*InstitutionAccount, error)
	UpdateAccount(context.Context, *InstitutionAccount) (*InstitutionAccount, error)
	UpdateLastLogin(context.Context, uuid.UUID, time.Time) error
	FindByWechat(context.Context, string, string) (*InstitutionAccount, error)
	UpdateWechatBinding(context.Context, uuid.UUID, *WechatBinding) (*InstitutionAccount, error)
}

// InstitutionAccountUsecase 负责机构账号登录、账号管理与机构状态校验。
type InstitutionAccountUsecase struct {
	accounts     InstitutionAccountRepo
	institutions InstitutionRepo
	recorder     audit.Recorder
}

// NewInstitutionAccountUsecase 创建机构账号用例。
func NewInstitutionAccountUsecase(repo InstitutionAccountRepo, institutions InstitutionRepo, recorder audit.Recorder) *InstitutionAccountUsecase {
	return &InstitutionAccountUsecase{accounts: repo, institutions: institutions, recorder: recorder}
}

// accountSnapshot 构造审计详情快照；手机号字段由 audit 适配器统一脱敏，不含密码哈希。
func accountSnapshot(a *InstitutionAccount) map[string]any {
	if a == nil {
		return nil
	}
	return map[string]any{
		"id":             a.ID.String(),
		"institution_id": a.InstitutionID.String(),
		"login_phone":    a.LoginPhone,
		"display_name":   a.DisplayName,
		"status":         a.Status,
	}
}

// recordLogin 记录机构登录审计（成功与失败均记录，不阻断主流程）。
func (uc *InstitutionAccountUsecase) recordLogin(ctx context.Context, acct *InstitutionAccount, phone string, success bool, reason string, extra map[string]any) {
	detail := map[string]any{
		"login_phone": phone,
		"success":     success,
	}
	if reason != "" {
		detail["reason"] = reason
	}
	targetID := ""
	if acct != nil {
		targetID = acct.ID.String()
		detail["account_id"] = acct.ID.String()
		detail["institution_id"] = acct.InstitutionID.String()
	}
	for k, v := range extra {
		detail[k] = v
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionInstitutionLogin, "institution_account", targetID, detail))
}

// Login 机构账号手机号密码登录。
// 错误手机号与错误密码统一返回 ErrInvalidInstitutionCredentials；停用账号/停用机构禁止登录；
// pending 机构允许登录查看审核状态，但不能发起业务（业务接口需调用 EnsureInstitutionActive）。
func (uc *InstitutionAccountUsecase) Login(ctx context.Context, loginPhone, password string) (*InstitutionAccount, *Institution, error) {
	phone := strings.TrimSpace(loginPhone)
	if phone == "" || password == "" {
		uc.recordLogin(ctx, nil, phone, false, "invalid_credentials", nil)
		return nil, nil, ErrInvalidInstitutionCredentials
	}
	acct, err := uc.accounts.FindByLoginPhone(ctx, phone)
	if err != nil {
		// 不区分账号不存在与查询异常，统一返回凭证错误，避免枚举手机号
		uc.recordLogin(ctx, nil, phone, false, "invalid_credentials", nil)
		return nil, nil, ErrInvalidInstitutionCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(acct.PasswordHash), []byte(password)); err != nil {
		uc.recordLogin(ctx, acct, phone, false, "invalid_credentials", nil)
		return nil, nil, ErrInvalidInstitutionCredentials
	}
	if acct.Status != AccountStatusActive {
		uc.recordLogin(ctx, acct, phone, false, "account_disabled", nil)
		return nil, nil, ErrInstitutionAccountDisabled
	}
	inst, err := uc.institutions.FindByID(ctx, acct.InstitutionID)
	if err != nil {
		return nil, nil, err
	}
	if inst.Status == StatusDisabled {
		uc.recordLogin(ctx, acct, phone, false, "institution_disabled", map[string]any{"institution_id": inst.ID.String()})
		return nil, nil, ErrInstitutionDisabled
	}
	now := time.Now().UTC()
	if err := uc.accounts.UpdateLastLogin(ctx, acct.ID, now); err == nil {
		acct.LastLoginAt = &now
		acct.UpdatedAt = now
	}
	uc.recordLogin(ctx, acct, phone, true, "", map[string]any{"institution_status": inst.Status})
	return acct, inst, nil
}

// Logout 机构账号登出。机构 token 为无状态 JWT，由客户端丢弃 token，此处记录审计。
func (uc *InstitutionAccountUsecase) Logout(ctx context.Context, accountID, institutionID uuid.UUID) error {
	if accountID == uuid.Nil {
		return ErrInvalidInstitutionAccountID
	}
	acct, err := uc.accounts.FindByID(ctx, accountID)
	if err != nil {
		return err
	}
	if institutionID != uuid.Nil && acct.InstitutionID != institutionID {
		return ErrInstitutionAccountNotFound
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionInstitutionLogout, "institution_account", acct.ID.String(),
		map[string]any{
			"account_id":     acct.ID.String(),
			"institution_id": acct.InstitutionID.String(),
			"login_phone":    acct.LoginPhone,
		}))
	return nil
}

// EnsureAccountActive 校验账号存在、归属机构一致且处于 active 状态。
func (uc *InstitutionAccountUsecase) EnsureAccountActive(ctx context.Context, accountID, institutionID uuid.UUID) (*InstitutionAccount, error) {
	if accountID == uuid.Nil {
		return nil, ErrInvalidInstitutionAccountID
	}
	if institutionID == uuid.Nil {
		return nil, ErrInvalidInstitutionID
	}
	acct, err := uc.accounts.FindByID(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if acct.InstitutionID != institutionID {
		return nil, ErrInstitutionAccountNotFound
	}
	if acct.Status != AccountStatusActive {
		return nil, ErrInstitutionAccountDisabled
	}
	return acct, nil
}

// Current 查询当前登录机构账号与所属机构信息；pending 机构允许查看，停用账号/停用机构拒绝。
func (uc *InstitutionAccountUsecase) Current(ctx context.Context, accountID, institutionID uuid.UUID) (*InstitutionAccount, *Institution, error) {
	acct, err := uc.EnsureAccountActive(ctx, accountID, institutionID)
	if err != nil {
		return nil, nil, err
	}
	inst, err := uc.institutions.FindByID(ctx, institutionID)
	if err != nil {
		return nil, nil, err
	}
	if inst.Status == StatusDisabled {
		return nil, nil, ErrInstitutionDisabled
	}
	return acct, inst, nil
}

// EnsureActiveAccountAndInstitution 校验账号与所属机构均处于 active 状态。
// 供机构业务接口（收款账户、认领、提现等）统一拦截停用账号与 pending/disabled 机构。
func (uc *InstitutionAccountUsecase) EnsureActiveAccountAndInstitution(ctx context.Context, accountID, institutionID uuid.UUID) (*InstitutionAccount, *Institution, error) {
	acct, err := uc.EnsureAccountActive(ctx, accountID, institutionID)
	if err != nil {
		return nil, nil, err
	}
	inst, err := uc.EnsureInstitutionActive(ctx, institutionID)
	if err != nil {
		return nil, nil, err
	}
	return acct, inst, nil
}

// EnsureInstitutionActive 校验机构处于 active 状态；供机构业务接口拦截 pending/disabled 机构。
func (uc *InstitutionAccountUsecase) EnsureInstitutionActive(ctx context.Context, institutionID uuid.UUID) (*Institution, error) {
	return ensureInstitutionActive(ctx, uc.institutions, institutionID)
}

// ensureInstitutionActive 是机构状态校验的共享实现。
func ensureInstitutionActive(ctx context.Context, repo InstitutionRepo, institutionID uuid.UUID) (*Institution, error) {
	if institutionID == uuid.Nil {
		return nil, ErrInvalidInstitutionID
	}
	inst, err := repo.FindByID(ctx, institutionID)
	if err != nil {
		return nil, err
	}
	if err := inst.EnsureActive(); err != nil {
		return nil, err
	}
	return inst, nil
}

// GetAccount 按 ID 查询机构账号。
func (uc *InstitutionAccountUsecase) GetAccount(ctx context.Context, id uuid.UUID) (*InstitutionAccount, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionAccountID
	}
	return uc.accounts.FindByID(ctx, id)
}

// ListAccounts 按 ListOption 查询机构账号列表。
func (uc *InstitutionAccountUsecase) ListAccounts(ctx context.Context, opts ...biz.ListOption) ([]*InstitutionAccount, error) {
	return uc.accounts.ListAccounts(ctx, opts...)
}

// CreateAccount 后台创建机构账号：校验机构、手机号、密码与显示名称并哈希密码。
func (uc *InstitutionAccountUsecase) CreateAccount(ctx context.Context, in *InstitutionAccount) (*InstitutionAccount, error) {
	if in == nil {
		return nil, invalidInstitutionAccountParam("机构账号信息不能为空")
	}
	if in.InstitutionID == uuid.Nil {
		return nil, ErrInvalidInstitutionID
	}
	phone, err := normalizeInstitutionAccountPhone(in.LoginPhone)
	if err != nil {
		return nil, err
	}
	if err := validateInstitutionAccountPassword(in.Password); err != nil {
		return nil, err
	}
	displayName, err := normalizeAccountDisplayName(in.DisplayName)
	if err != nil {
		return nil, err
	}
	if _, err := uc.institutions.FindByID(ctx, in.InstitutionID); err != nil {
		return nil, err
	}
	hash, err := hashInstitutionPassword(in.Password)
	if err != nil {
		return nil, err
	}
	created, err := uc.accounts.CreateAccount(ctx, &InstitutionAccount{
		InstitutionID: in.InstitutionID,
		LoginPhone:    phone,
		PasswordHash:  hash,
		DisplayName:   displayName,
		Status:        AccountStatusActive,
	})
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionInstitutionAccountCreate, "institution_account", created.ID.String(),
		audit.Change(nil, accountSnapshot(created))))
	return created, nil
}

// UpdateAccount 后台更新机构账号登录手机号与显示名称；机构归属与状态不可通过该接口修改。
func (uc *InstitutionAccountUsecase) UpdateAccount(ctx context.Context, in *InstitutionAccount) (*InstitutionAccount, error) {
	if in == nil {
		return nil, invalidInstitutionAccountParam("机构账号信息不能为空")
	}
	if in.ID == uuid.Nil {
		return nil, ErrInvalidInstitutionAccountID
	}
	current, err := uc.accounts.FindByID(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	phone, err := normalizeInstitutionAccountPhone(in.LoginPhone)
	if err != nil {
		return nil, err
	}
	displayName, err := normalizeAccountDisplayName(in.DisplayName)
	if err != nil {
		return nil, err
	}
	before := accountSnapshot(current)
	updatedIn := *current
	updatedIn.LoginPhone = phone
	updatedIn.DisplayName = displayName
	updated, err := uc.accounts.UpdateAccount(ctx, &updatedIn)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionInstitutionAccountUpdate, "institution_account", updated.ID.String(),
		audit.Change(before, accountSnapshot(updated))))
	return updated, nil
}

// DisableAccount 停用机构账号。
func (uc *InstitutionAccountUsecase) DisableAccount(ctx context.Context, id uuid.UUID) (*InstitutionAccount, error) {
	return uc.setAccountStatus(ctx, id, AccountStatusDisabled, audit.ActionInstitutionAccountDisable)
}

// EnableAccount 启用机构账号。
func (uc *InstitutionAccountUsecase) EnableAccount(ctx context.Context, id uuid.UUID) (*InstitutionAccount, error) {
	return uc.setAccountStatus(ctx, id, AccountStatusActive, audit.ActionInstitutionAccountEnable)
}

// setAccountStatus 修改账号状态并记录审计。
func (uc *InstitutionAccountUsecase) setAccountStatus(ctx context.Context, id uuid.UUID, status, action string) (*InstitutionAccount, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionAccountID
	}
	current, err := uc.accounts.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	before := accountSnapshot(current)
	current.Status = status
	updated, err := uc.accounts.UpdateAccount(ctx, current)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, action, "institution_account", updated.ID.String(),
		audit.Change(before, accountSnapshot(updated))))
	return updated, nil
}

// ResetPassword 重置机构账号密码（bcrypt 哈希后落库）。
func (uc *InstitutionAccountUsecase) ResetPassword(ctx context.Context, id uuid.UUID, newPassword string) error {
	if id == uuid.Nil {
		return ErrInvalidInstitutionAccountID
	}
	if err := validateInstitutionAccountPassword(newPassword); err != nil {
		return err
	}
	current, err := uc.accounts.FindByID(ctx, id)
	if err != nil {
		return err
	}
	hash, err := hashInstitutionPassword(newPassword)
	if err != nil {
		return err
	}
	current.PasswordHash = hash
	if _, err := uc.accounts.UpdateAccount(ctx, current); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionInstitutionAccountResetPassword, "institution_account", id.String(),
		map[string]any{
			"account_id":       id.String(),
			"institution_id":   current.InstitutionID.String(),
			"password_changed": true,
		}))
	return nil
}

// normalizeInstitutionAccountPhone 校验并归一化大陆手机号。
func normalizeInstitutionAccountPhone(raw string) (string, error) {
	phone := strings.TrimSpace(raw)
	if phone == "" || !mainlandPhonePattern.MatchString(phone) {
		return "", invalidInstitutionAccountParam("手机号格式不合法（需为 11 位大陆手机号）")
	}
	return phone, nil
}

// validateInstitutionAccountPassword 校验登录/重置密码长度。
func validateInstitutionAccountPassword(password string) error {
	if utf8.RuneCountInString(password) < minInstitutionPasswordLength {
		return invalidInstitutionAccountParam("密码长度不能少于 %d 位", minInstitutionPasswordLength)
	}
	if len(password) > maxInstitutionPasswordBytes {
		return invalidInstitutionAccountParam("密码长度不能超过 %d 字节", maxInstitutionPasswordBytes)
	}
	return nil
}

// normalizeAccountDisplayName 归一化可选显示名称。
func normalizeAccountDisplayName(raw *string) (*string, error) {
	name := conv.TrimStringPtr(raw)
	if name != nil && utf8.RuneCountInString(*name) > maxDisplayNameRunes {
		return nil, invalidInstitutionAccountParam("显示名称不能超过 %d 字", maxDisplayNameRunes)
	}
	return name, nil
}

// hashInstitutionPassword 使用 bcrypt 哈希明文密码。
func hashInstitutionPassword(password string) (string, error) {
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hashed), nil
}
