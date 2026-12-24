package auth

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/transport"
	httpm "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/logging"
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
	return MiddlewareWithRevocationStore(DefaultRevocationStore())
}

// MiddlewareWithRevocationStore 使用指定吊销存储构造鉴权中间件（便于测试注入）。
func MiddlewareWithRevocationStore(store RevocationStore) httpm.FilterFunc {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 明确的公开只读路由（含管理端登录与 wx-login POST）免登录。
			// 公开接口携带有效用户 Bearer 时写入可选上下文，用于「已报名」等可选标记。
			if IsPublicRoute(r.Method, r.URL.Path) {
				if tokenStr, ok := bearerToken(r); ok {
					if a, err := ParseToken(tokenStr, authSecretKey); err == nil && isUserToken(a) {
						logging.SetActor(r.Context(), slog.String("user_id", a.UserID.String()))
						r = r.WithContext(NewContext(r.Context(), a))
					}
				}
				next.ServeHTTP(w, r)
				return
			}
			// This filter runs outside the kratos handler chain, so the error
			// encoder has to be invoked explicitly. Writing plain text here
			// instead would leave clients unable to read code / reason.
			// 机构端接口（/v1/institution/...，公开的 /v1/institution/ranking 已在上面放行）
			// 仅接受 Authorization: Bearer 机构 token，并校验 aud=institution。
			if isInstitutionPath(r.URL.Path) {
				tokenStr, ok := bearerToken(r)
				if !ok {
					httpm.DefaultErrorEncoder(w, r, ErrUnauthenticated)
					return
				}
				institutionAuth, err := ParseInstitutionToken(tokenStr, authSecretKey)
				if err != nil {
					httpm.DefaultErrorEncoder(w, r, err)
					return
				}
				logging.SetActor(r.Context(),
					slog.String("institution_id", institutionAuth.InstitutionID.String()),
					slog.String("institution_account_id", institutionAuth.AccountID.String()),
				)
				ctx := NewInstitutionContext(r.Context(), institutionAuth)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			// 小程序/用户接口只接受 user audience 的 Bearer token，拒绝 admin / institution token。
			if IsUserRoute(r.URL.Path) {
				tokenStr, ok := bearerToken(r)
				if !ok {
					httpm.DefaultErrorEncoder(w, r, ErrUnauthenticated)
					return
				}
				parsed, err := parseUserRouteToken(tokenStr)
				if err != nil {
					httpm.DefaultErrorEncoder(w, r, err)
					return
				}
				logging.SetActor(r.Context(), slog.String("user_id", parsed.UserID.String()))
				next.ServeHTTP(w, r.WithContext(NewContext(r.Context(), parsed)))
				return
			}
			tokenStr, err := requestToken(r)
			if err != nil {
				httpm.DefaultErrorEncoder(w, r, err)
				return
			}
			parsed, err := ParseToken(tokenStr, authSecretKey)
			if err != nil {
				httpm.DefaultErrorEncoder(w, r, err)
				return
			}
			// 管理端 cookie 只接受后台工作人员身份（super_admin / admin / cs），
			// 用户 token 即使被写入 cookie 也不得访问管理端接口。
			if !parsed.HasStaffAccess() {
				httpm.DefaultErrorEncoder(w, r, ErrUnauthenticated)
				return
			}
			// 账号停用 / 登出后吊销的 token 立即失效（401 UNAUTHENTICATED）。
			if store != nil && parsed.ID != "" && store.IsTokenRevoked(parsed.ID) {
				httpm.DefaultErrorEncoder(w, r, ErrUnauthenticated)
				return
			}
			logging.SetActor(r.Context(),
				slog.String("admin_id", parsed.UserID.String()),
				slog.String("admin_role", parsed.Access),
			)
			ctx := NewContext(r.Context(), parsed)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// IsPublicRoute 判断是否为明确公开的免登录路由（仅限白名单中的方法+路径）。
// 管理端路径严禁通过前缀或通配方式放开；公开接口只读，仅 GET（登录入口为 POST）。
func IsPublicRoute(method, path string) bool {
	if method == http.MethodPost {
		switch path {
		case "/v1/admins/login", "/v1/auth/wx-login", "/v1/institution/auth/login",
			"/v1/institution/auth/wechat/login", "/v1/institution/auth/wechat/exchange",
			"/v1/payments/wechat/notify", "/v1/payments/wechat/refund-notify":
			return true
		}
		return isH5LotteryPostPath(path) || isH5JudgePostPath(path)
	}
	if method != http.MethodGet {
		return false
	}
	if strings.HasPrefix(path, "/static/") || strings.HasPrefix(path, "/h5/") {
		return true
	}
	switch path {
	case "/v1/ranking", "/v1/institution/ranking", "/v1/config", "/v1/site-config", "/v1/miniapp/events", "/v1/miniapp/add-ons":
		return true
	}
	return singleSegment(path, "/v1/dancers/") ||
		singleSegment(path, "/v1/contents/") ||
		singleSegment(path, "/v1/miniapp/events/")
}

// isH5LotteryPostPath 判断是否为抽签 H5 免登录 POST 接口：
// /h5/lottery/{token}/lookup、/query、/draw（token 为单个非空路径段）。
func isH5LotteryPostPath(path string) bool {
	const prefix = "/h5/lottery/"
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	rest := strings.TrimPrefix(path, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" {
		return false
	}
	switch parts[1] {
	case "lookup", "query", "draw":
		return true
	default:
		return false
	}
}

// isH5JudgePostPath 判断是否为评委评分 H5 免登录 POST 接口：
// /h5/judge/{token}/register、enter、leave、scores（token 为单个非空路径段）。
func isH5JudgePostPath(path string) bool {
	const prefix = "/h5/judge/"
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	rest := strings.TrimPrefix(path, prefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 2 || parts[0] == "" {
		return false
	}
	switch parts[1] {
	case "register", "enter", "leave", "scores":
		return true
	default:
		return false
	}
}

// IsUserRoute 判断是否为小程序用户接口命名空间（/v1/auth/phone 与 /v1/miniapp/ 前缀）。
// T26-T29 的小程序用户接口统一挂在该前缀下，由中间件强制 Bearer user audience token。
func IsUserRoute(path string) bool {
	return path == "/v1/auth/phone" || path == "/v1/miniapp" || strings.HasPrefix(path, "/v1/miniapp/")
}

// singleSegment 判断 path 是否精确匹配 prefix + 单个非空路径段。
func singleSegment(path, prefix string) bool {
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	rest := strings.TrimPrefix(path, prefix)
	return rest != "" && !strings.Contains(rest, "/")
}

// isUserToken 校验 user 身份与 miniapp audience，拒绝 admin / institution 等非用户 token。
func isUserToken(a *Auth) bool {
	return a != nil && a.HasUserAccess() && a.HasMiniappAudience()
}

// bearerToken 从 Authorization 请求头提取 Bearer token。
func bearerToken(r *http.Request) (string, bool) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(header) < len("Bearer ") || !strings.EqualFold(header[:len("Bearer ")], "Bearer ") {
		return "", false
	}
	tokenStr := strings.TrimSpace(header[len("Bearer "):])
	if tokenStr == "" {
		return "", false
	}
	return tokenStr, true
}

// isInstitutionPath 判断路径是否属于机构端接口；公开机构榜已在免登录白名单提前放行。
func isInstitutionPath(path string) bool {
	return strings.HasPrefix(path, "/v1/institution/")
}

// parseUserRouteToken 解析用户命名空间的 Bearer token：
// 签名/过期校验复用 ParseToken 同等规则，但先区分「无 access 的机构 token（401）」
// 与「有效普通 token 但 audience 非 miniapp（403）」，避免弱化 ParseToken 自身的 audience 守卫。
func parseUserRouteToken(tokenStr string) (*Auth, error) {
	token, err := jwt.ParseWithClaims(tokenStr, &Auth{}, func(token *jwt.Token) (interface{}, error) {
		if err := verifySigningMethod(token); err != nil {
			return nil, err
		}
		return []byte(authSecretKey), nil
	})
	if err != nil || !token.Valid {
		return nil, ErrUnauthenticated
	}
	a, ok := token.Claims.(*Auth)
	if !ok || a.Access == "" {
		return nil, ErrUnauthenticated
	}
	if !isUserToken(a) {
		return nil, ErrPermissionDenied
	}
	return a, nil
}

// requestToken 从请求中提取凭证：用户接口读取 Bearer token，其余读取登录 cookie。
func requestToken(r *http.Request) (string, error) {
	if IsUserRoute(r.URL.Path) {
		tokenStr, ok := bearerToken(r)
		if !ok {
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
	token, jti, err := GenerateTokenWithID(userID, access, authSecretKey, expiresAt)
	if err != nil {
		return err
	}
	// 登记已签发 token，停用账号或登出时可按账号/jti 吊销。
	if store := DefaultRevocationStore(); store != nil && jti != "" {
		store.RegisterToken(jti, userID, expiresAt)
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
