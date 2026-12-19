package auth

import (
	"context"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// 访问身份类型（后台角色复用 Access 字段存储）。
const (
	// AccessSuperAdmin 超级管理员。
	AccessSuperAdmin = "super_admin"
	// AccessAdmin 管理员。
	AccessAdmin = "admin"
	// AccessCS 客服。
	AccessCS = "cs"
	// AccessUser 表示小程序/微信用户身份。
	AccessUser = "user"
)

// JWT audience 常量：不同端使用独立 audience，避免跨端 token 混用。
const (
	// AudienceAdmin 后台管理员 token。
	AudienceAdmin = "admin"
	// AudienceUser 小程序/微信用户 token。
	AudienceUser = "miniapp"
	// AudienceInstitution 机构端 token。
	AudienceInstitution = "institution"
)

// Auth user auth.
type Auth struct {
	UserID     uuid.UUID `json:"id"`
	IdentityID uuid.UUID `json:"identity_id,omitempty"`
	Access     string    `json:"access"`
	jwt.RegisteredClaims
}

// HasAdminAccess 判断后台管理员权限（admin / super_admin）。
func (a *Auth) HasAdminAccess() bool {
	return a.Access == AccessAdmin || a.Access == AccessSuperAdmin
}

// HasStaffAccess 判断是否具备后台工作人员身份（含 cs 客服）。
func (a *Auth) HasStaffAccess() bool {
	return a.HasAdminAccess() || a.Access == AccessCS
}

// IsSuperAdmin 判断是否为超级管理员。
func (a *Auth) IsSuperAdmin() bool {
	return a.Access == AccessSuperAdmin
}

// AudienceMiniapp 是小程序用户 token 的 audience 标识。
const AudienceMiniapp = "miniapp"

// HasUserAccess 判断是否为普通微信用户身份。
func (a *Auth) HasUserAccess() bool {
	return a.Access == AccessUser
}

// HasMiniappAudience 判断 token 的 audience 是否包含 miniapp。
func (a *Auth) HasMiniappAudience() bool {
	if a == nil {
		return false
	}
	for _, aud := range a.Audience {
		if aud == AudienceMiniapp {
			return true
		}
	}
	return false
}

// RequireAdmin 校验当前上下文已登录且具备管理员权限。
func RequireAdmin(ctx context.Context) error {
	a, ok := FromContext(ctx)
	if !ok {
		return ErrUnauthenticated
	}
	if !a.HasAdminAccess() {
		return ErrPermissionDenied
	}
	return nil
}

// RequireStaff 校验当前上下文为后台工作人员（super_admin / admin / cs）。
func RequireStaff(ctx context.Context) error {
	a, ok := FromContext(ctx)
	if !ok {
		return ErrUnauthenticated
	}
	if !a.HasStaffAccess() {
		return ErrPermissionDenied
	}
	return nil
}

// RequireSuperAdmin 校验当前上下文为超级管理员。
func RequireSuperAdmin(ctx context.Context) error {
	a, ok := FromContext(ctx)
	if !ok {
		return ErrUnauthenticated
	}
	if !a.IsSuperAdmin() {
		return ErrPermissionDenied
	}
	return nil
}

// AdminRole 返回当前后台角色；非工作人员返回空串。
func AdminRole(ctx context.Context) string {
	a, ok := FromContext(ctx)
	if !ok || !a.HasStaffAccess() {
		return ""
	}
	return a.Access
}

// RequireUser 校验当前上下文已登录为普通微信用户。
func RequireUser(ctx context.Context) error {
	a, ok := FromContext(ctx)
	if !ok {
		return ErrUnauthenticated
	}
	if !a.HasUserAccess() {
		return ErrPermissionDenied
	}
	return nil
}

// UserID 返回当前上下文中的普通用户 ID；未登录或非用户身份返回 nil。
func UserID(ctx context.Context) *uuid.UUID {
	a, ok := FromContext(ctx)
	if !ok || !a.HasUserAccess() {
		return nil
	}
	id := a.UserID
	return &id
}

// AdminID 返回当前上下文中的管理员 ID；未登录或非管理员返回 nil。
func AdminID(ctx context.Context) *uuid.UUID {
	a, ok := FromContext(ctx)
	if !ok || !a.HasStaffAccess() {
		return nil
	}
	id := a.UserID
	return &id
}

// InstitutionAuth 是机构端 JWT 的身份声明。
// 仅包含 institution_id、account_id 与标准注册声明，不携带手机号/密码等敏感信息。
type InstitutionAuth struct {
	InstitutionID uuid.UUID `json:"institution_id"`
	AccountID     uuid.UUID `json:"account_id"`
	jwt.RegisteredClaims
}

// HasInstitutionAccess 判断当前上下文是否携带机构身份。
func HasInstitutionAccess(ctx context.Context) bool {
	_, ok := InstitutionFromContext(ctx)
	return ok
}

// RequireInstitution 校验当前上下文已登录为机构账号身份。
func RequireInstitution(ctx context.Context) error {
	if _, ok := InstitutionFromContext(ctx); ok {
		return nil
	}
	// 管理员/用户身份访问机构接口按权限不足处理，其余按未认证处理
	if _, ok := FromContext(ctx); ok {
		return ErrPermissionDenied
	}
	return ErrUnauthenticated
}

// InstitutionID 返回当前上下文中的机构 ID；未登录或非机构身份返回 nil。
func InstitutionID(ctx context.Context) *uuid.UUID {
	ia, ok := InstitutionFromContext(ctx)
	if !ok || ia.InstitutionID == uuid.Nil {
		return nil
	}
	id := ia.InstitutionID
	return &id
}

// InstitutionAccountID 返回当前上下文中的机构账号 ID；未登录或非机构身份返回 nil。
func InstitutionAccountID(ctx context.Context) *uuid.UUID {
	ia, ok := InstitutionFromContext(ctx)
	if !ok || ia.AccountID == uuid.Nil {
		return nil
	}
	id := ia.AccountID
	return &id
}

type authKey struct{}

// NewContext returns a new Context that carries value.
func NewContext(ctx context.Context, auth *Auth) context.Context {
	return context.WithValue(ctx, authKey{}, auth)
}

// FromContext returns the Auth value stored in ctx, if any.
// 仅返回管理员/用户身份，机构身份请使用 InstitutionFromContext。
func FromContext(ctx context.Context) (auth *Auth, ok bool) {
	auth, ok = ctx.Value(authKey{}).(*Auth)
	return
}

type institutionAuthKey struct{}

// NewInstitutionContext 将机构身份写入上下文（独立于管理员/用户身份 key，避免越权读取）。
func NewInstitutionContext(ctx context.Context, auth *InstitutionAuth) context.Context {
	return context.WithValue(ctx, institutionAuthKey{}, auth)
}

// InstitutionFromContext 读取当前上下文中的机构身份。
func InstitutionFromContext(ctx context.Context) (auth *InstitutionAuth, ok bool) {
	auth, ok = ctx.Value(institutionAuthKey{}).(*InstitutionAuth)
	return
}
