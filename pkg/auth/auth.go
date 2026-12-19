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

// HasUserAccess 判断是否为普通微信用户身份。
func (a *Auth) HasUserAccess() bool {
	return a.Access == AccessUser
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

type authKey struct{}

// NewContext returns a new Context that carries value.
func NewContext(ctx context.Context, auth *Auth) context.Context {
	return context.WithValue(ctx, authKey{}, auth)
}

// FromContext returns the Auth value stored in ctx, if any.
func FromContext(ctx context.Context) (auth *Auth, ok bool) {
	auth, ok = ctx.Value(authKey{}).(*Auth)
	return
}
