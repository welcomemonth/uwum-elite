package auth

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/transport"
	httpm "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
)

// Error reasons reported by this middleware. They mirror the wire-visible names
// in api/<domain>/<version>/error_reason.proto, but are declared here so `pkg`
// does not depend on a domain's generated proto. TestReasonsMatchAPIEnum pins
// the two together so they cannot drift.
const (
	reasonUnauthenticated  = "UNAUTHENTICATED"
	reasonPermissionDenied = "PERMISSION_DENIED"
)

var (
	// noAuthPaths defines the paths that do not require authentication.
	noAuthPaths = map[string]struct{}{
		"/v1/admins/login":        {},
		"/v1/auth/wx-login":       {},
		"/v1/ranking":             {},
		"/v1/institution/ranking": {},
	}
	// userAuthPaths 使用 Authorization: Bearer 小程序用户 token 鉴权的路径。
	userAuthPaths = map[string]struct{}{
		"/v1/auth/phone": {},
	}
	// authSecretKey is the secret key used for signing JWT tokens.
	authSecretKey = authSecretFromEnv("KRATOS_AUTH_SECRET")
	// cookieName is the name of the cookie that stores the authorization token.
	cookieName = cookieNameFromEnv("KRATOS_AUTH_COOKIE")
	// ErrUnauthenticated indicates that the request carried no usable credential.
	ErrUnauthenticated = errors.Unauthorized(reasonUnauthenticated, "Token is invalid")
	// ErrPermissionDenied indicates that the caller lacks the required access.
	ErrPermissionDenied = errors.Forbidden(reasonPermissionDenied, "Access denied")
)

// Middleware is an authentication middleware for HTTP servers.
func Middleware() httpm.FilterFunc {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := noAuthPaths[r.URL.Path]; ok {
				next.ServeHTTP(w, r)
				return
			}
			// 静态资源、H5 免登录页、公开榜单与公开内容（仅 GET）免登录访问
			if strings.HasPrefix(r.URL.Path, "/static/") || strings.HasPrefix(r.URL.Path, "/h5/") ||
				strings.HasPrefix(r.URL.Path, "/v1/dancers/") ||
				(strings.HasPrefix(r.URL.Path, "/v1/contents/") && r.Method == http.MethodGet) {
				next.ServeHTTP(w, r)
				return
			}
			// This filter runs outside the kratos handler chain, so the error
			// encoder has to be invoked explicitly. Writing plain text here
			// instead would leave clients unable to read code / reason.
			tokenStr, err := requestToken(r)
			if err != nil {
				httpm.DefaultErrorEncoder(w, r, err)
				return
			}
			auth, err := ParseToken(tokenStr, authSecretKey)
			if err != nil {
				httpm.DefaultErrorEncoder(w, r, err)
				return
			}
			if _, userPath := userAuthPaths[r.URL.Path]; userPath && !auth.HasUserAccess() {
				httpm.DefaultErrorEncoder(w, r, ErrPermissionDenied)
				return
			}
			ctx := NewContext(r.Context(), auth)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// requestToken 从请求中提取凭证：用户接口读取 Bearer token，其余读取登录 cookie。
func requestToken(r *http.Request) (string, error) {
	if _, ok := userAuthPaths[r.URL.Path]; ok {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		if len(header) < len("Bearer ") || !strings.EqualFold(header[:len("Bearer ")], "Bearer ") {
			return "", ErrUnauthenticated
		}
		tokenStr := strings.TrimSpace(header[len("Bearer "):])
		if tokenStr == "" {
			return "", ErrUnauthenticated
		}
		return tokenStr, nil
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		return "", ErrUnauthenticated
	}
	return cookie.Value, nil
}

// SetCookie sets the login cookie in the HTTP response.
func SetCookie(ctx context.Context, userID uuid.UUID, access string, expiresAt time.Time) error {
	tr, ok := transport.FromServerContext(ctx)
	if !ok {
		return fmt.Errorf("failed to get transport from context")
	}
	token, err := GenerateToken(userID, access, authSecretKey, expiresAt)
	if err != nil {
		return err
	}
	cookie := &http.Cookie{
		Name:    cookieName,
		Value:   token,
		Path:    "/",
		Expires: expiresAt,
	}
	tr.ReplyHeader().Add("Set-Cookie", cookie.String())
	return nil
}

// DeleteCookie clears the login cookie in the HTTP response.
func DeleteCookie(ctx context.Context) error {
	tr, ok := transport.FromServerContext(ctx)
	if !ok {
		return fmt.Errorf("failed to get transport from context")
	}
	expires := time.Now().AddDate(0, 0, -1)
	cookie := &http.Cookie{
		Name:    cookieName,
		Value:   "",
		Path:    "/",
		Expires: expires,
	}
	tr.ReplyHeader().Add("Set-Cookie", cookie.String())
	return nil
}
