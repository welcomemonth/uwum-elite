package auth

import (
	"context"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// Auth user auth.
type Auth struct {
	UserID uuid.UUID `json:"id"`
	Access string    `json:"access"`
	jwt.RegisteredClaims
}

// HasAdminAccess checks if the user has admin access.
func (a *Auth) HasAdminAccess() bool {
	return a.Access == "admin"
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
