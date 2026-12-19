package auth

import (
	"context"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// 访问身份类型。
const (
	// AccessAdmin 表示后台管理员身份。
	AccessAdmin = "admin"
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

// HasAdminAccess checks if the user has admin access.
func (a *Auth) HasAdminAccess() bool {
	return a.Access == AccessAdmin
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
	if !ok || !a.HasAdminAccess() {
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
