package user

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

// 用户状态枚举。
const (
	StatusActive  = "active"
	StatusBlocked = "blocked"
)

// 微信身份端类型枚举。
const (
	AppTypeMiniapp         = "miniapp"
	AppTypeOfficialAccount = "official_account"
)

var phonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// User 是跨 AppID 唯一的主用户领域模型。
type User struct {
	ID                uuid.UUID
	UnionID           *string
	Nickname          string
	AvatarURL         string
	Phone             *string
	Status            string
	LastLoginAt       *time.Time
	RegistrationCount int
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// WechatIdentity 是某个 AppID 下的微信子身份领域模型。
type WechatIdentity struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	AppType   string
	AppID     string
	OpenID    string
	UnionID   *string
	Nickname  *string
	AvatarURL *string
	Meta      *string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// WechatIdentityInput 是统一身份解析的输入。
type WechatIdentityInput struct {
	AppType   string
	AppID     string
	OpenID    string
	UnionID   *string
	Nickname  *string
	AvatarURL *string
	Meta      *string
}

// ResolveResult 是统一身份解析的结果。
type ResolveResult struct {
	User          *User
	Identity      *WechatIdentity
	IsNewUser     bool
	IsNewIdentity bool
}

// ListUsersQuery 是后台用户列表查询条件。
type ListUsersQuery struct {
	// Keyword 匹配昵称或手机号。
	Keyword string
	// Status 可选 active / blocked。
	Status string
	Offset int
	Limit  int
}

// WechatSession 是微信 code2session 返回的会话信息。
type WechatSession struct {
	AppID      string
	OpenID     string
	UnionID    string
	SessionKey string
}

// WechatProvider 封装微信登录与手机号授权接口，便于测试与替换。
type WechatProvider interface {
	// Code2Session 用 wx.login code 换取 openid/unionid。
	Code2Session(context.Context, string) (*WechatSession, error)
	// GetPhoneNumber 用手机号授权 code 换取明文手机号。
	GetPhoneNumber(context.Context, string) (string, error)
}

// UserRepo 是用户与微信身份的持久化接口，由 data 层实现。
type UserRepo interface {
	FindByID(context.Context, uuid.UUID) (*User, error)
	ListUsers(context.Context, *ListUsersQuery) ([]*User, error)
	ListIdentities(context.Context, uuid.UUID) ([]*WechatIdentity, error)
	UpdateStatus(context.Context, uuid.UUID, string) (*User, error)
	UpdatePhone(context.Context, uuid.UUID, *string) (*User, error)
	// ResolveWechatIdentity 在事务内按统一身份解析规则查找或创建用户与子身份。
	ResolveWechatIdentity(context.Context, *WechatIdentityInput, time.Time) (*ResolveResult, error)
}

// UserUsecase 负责用户、微信身份解析与登录手机号绑定。
type UserUsecase struct {
	repo     UserRepo
	wechat   WechatProvider
	recorder audit.Recorder
}

// NewUserUsecase 创建用户用例。
func NewUserUsecase(repo UserRepo, wechat WechatProvider, recorder audit.Recorder) *UserUsecase {
	return &UserUsecase{repo: repo, wechat: wechat, recorder: recorder}
}

func userPhoneMasked(phone *string) string {
	if phone == nil {
		return ""
	}
	return mask.Phone(*phone)
}

// ListUsers 查询后台用户列表。
func (uc *UserUsecase) ListUsers(ctx context.Context, q *ListUsersQuery) ([]*User, error) {
	if q == nil {
		q = &ListUsersQuery{}
	}
	q.Keyword = strings.TrimSpace(q.Keyword)
	q.Status = strings.TrimSpace(q.Status)
	switch q.Status {
	case "", StatusActive, StatusBlocked:
	default:
		return nil, invalidUserParam("状态必须是 active、blocked 之一")
	}
	if q.Limit <= 0 {
		q.Limit = 20
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	return uc.repo.ListUsers(ctx, q)
}

// GetUser 查询用户详情与微信子身份列表。
func (uc *UserUsecase) GetUser(ctx context.Context, id uuid.UUID) (*User, []*WechatIdentity, error) {
	user, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	identities, err := uc.repo.ListIdentities(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return user, identities, nil
}

// setUserStatus 调整用户状态并记录审计日志。
func (uc *UserUsecase) setUserStatus(ctx context.Context, id uuid.UUID, status, action string) (*User, error) {
	before, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	updated, err := uc.repo.UpdateStatus(ctx, id, status)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, action, "user", id.String(),
		audit.Change(
			map[string]any{"status": before.Status},
			map[string]any{"status": updated.Status},
		)))
	return updated, nil
}

// BlockUser 封禁用户。
func (uc *UserUsecase) BlockUser(ctx context.Context, id uuid.UUID) (*User, error) {
	return uc.setUserStatus(ctx, id, StatusBlocked, audit.ActionUserBlock)
}

// UnblockUser 解封用户。
func (uc *UserUsecase) UnblockUser(ctx context.Context, id uuid.UUID) (*User, error) {
	return uc.setUserStatus(ctx, id, StatusActive, audit.ActionUserUnblock)
}

// UpdateUserPhone 后台绑定/换绑/清空手机号；空串或空白表示清空。
func (uc *UserUsecase) UpdateUserPhone(ctx context.Context, id uuid.UUID, phone *string) (*User, error) {
	normalized := conv.TrimStringPtr(phone)
	if normalized != nil && !phonePattern.MatchString(*normalized) {
		return nil, invalidUserParam("手机号必须是 11 位手机号")
	}
	before, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	updated, err := uc.repo.UpdatePhone(ctx, id, normalized)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionUserPhoneUpdate, "user", id.String(),
		audit.Change(
			map[string]any{"phone_masked": userPhoneMasked(before.Phone)},
			map[string]any{"phone_masked": userPhoneMasked(updated.Phone)},
		)))
	return updated, nil
}

// ResolveWechatIdentity 归一化并校验身份信息后执行统一身份解析。
func (uc *UserUsecase) ResolveWechatIdentity(ctx context.Context, input *WechatIdentityInput) (*ResolveResult, error) {
	if input == nil {
		return nil, invalidUserParam("微信身份信息不能为空")
	}
	normalized := *input
	normalized.AppType = strings.TrimSpace(normalized.AppType)
	normalized.AppID = strings.TrimSpace(normalized.AppID)
	normalized.OpenID = strings.TrimSpace(normalized.OpenID)
	switch normalized.AppType {
	case AppTypeMiniapp, AppTypeOfficialAccount:
	default:
		return nil, invalidUserParam("app_type 必须是 miniapp、official_account 之一")
	}
	if normalized.AppID == "" {
		return nil, invalidUserParam("app_id 不能为空")
	}
	if normalized.OpenID == "" {
		return nil, invalidUserParam("openid 不能为空")
	}
	normalized.UnionID = conv.TrimStringPtr(normalized.UnionID)
	normalized.Nickname = conv.TrimStringPtr(normalized.Nickname)
	normalized.AvatarURL = conv.TrimStringPtr(normalized.AvatarURL)
	normalized.Meta = conv.TrimStringPtr(normalized.Meta)
	if normalized.Meta != nil && !json.Valid([]byte(*normalized.Meta)) {
		return nil, invalidUserParam("meta 必须是合法 JSON")
	}
	return uc.repo.ResolveWechatIdentity(ctx, &normalized, time.Now().UTC())
}

// ResolveOfficialAccountIdentity 以公众号子身份（app_type=official_account）
// 执行统一身份解析：按 (app_id, openid) 幂等复用，未命中时按 unionid 合并或新建主用户。
func (uc *UserUsecase) ResolveOfficialAccountIdentity(ctx context.Context, input *WechatIdentityInput) (*ResolveResult, error) {
	if input == nil {
		return nil, invalidUserParam("微信身份信息不能为空")
	}
	normalized := *input
	normalized.AppType = AppTypeOfficialAccount
	return uc.ResolveWechatIdentity(ctx, &normalized)
}

// WechatLogin 小程序静默登录：用 code 换取微信会话并解析用户身份。
func (uc *UserUsecase) WechatLogin(ctx context.Context, code string, nickname, avatarURL *string) (*ResolveResult, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, ErrWechatCodeInvalid
	}
	session, err := uc.wechat.Code2Session(ctx, code)
	if err != nil {
		if errors.Is(err, ErrWechatCodeInvalid) {
			return nil, ErrWechatCodeInvalid
		}
		return nil, ErrWechatAPIError
	}
	if session == nil {
		return nil, ErrWechatCodeInvalid
	}
	openID := strings.TrimSpace(session.OpenID)
	appID := strings.TrimSpace(session.AppID)
	if openID == "" {
		return nil, ErrWechatCodeInvalid
	}
	if appID == "" {
		return nil, ErrWechatAPIError
	}
	var unionID *string
	if v := strings.TrimSpace(session.UnionID); v != "" {
		unionID = &v
	}
	return uc.ResolveWechatIdentity(ctx, &WechatIdentityInput{
		AppType:   AppTypeMiniapp,
		AppID:     appID,
		OpenID:    openID,
		UnionID:   unionID,
		Nickname:  nickname,
		AvatarURL: avatarURL,
	})
}

// BindPhone 通过微信手机号授权 code 为当前用户绑定/换绑手机号。
func (uc *UserUsecase) BindPhone(ctx context.Context, userID uuid.UUID, phoneCode string) (*User, error) {
	phoneCode = strings.TrimSpace(phoneCode)
	if phoneCode == "" {
		return nil, ErrWechatCodeInvalid
	}
	user, err := uc.repo.FindByID(ctx, userID)
	if err != nil {
		return nil, err
	}
	if user.Status == StatusBlocked {
		return nil, ErrUserBlocked
	}
	phone, err := uc.wechat.GetPhoneNumber(ctx, phoneCode)
	if err != nil {
		if errors.Is(err, ErrWechatCodeInvalid) {
			return nil, ErrWechatCodeInvalid
		}
		return nil, ErrWechatAPIError
	}
	phone = strings.TrimSpace(phone)
	if !phonePattern.MatchString(phone) {
		return nil, ErrWechatAPIError
	}
	return uc.repo.UpdatePhone(ctx, userID, &phone)
}
