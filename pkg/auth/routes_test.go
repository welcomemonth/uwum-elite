package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// TestRouteClassification 固定公开免登录白名单与小程序用户接口前缀约定。
func TestRouteClassification(t *testing.T) {
	publicCases := []struct {
		method string
		path   string
		want   bool
	}{
		{http.MethodPost, "/v1/admins/login", true},
		{http.MethodGet, "/v1/admins/login", false},
		{http.MethodPost, "/v1/auth/wx-login", true},
		{http.MethodPost, "/v1/institution/auth/wechat/login", true},
		{http.MethodPost, "/v1/institution/auth/wechat/exchange", true},
		{http.MethodGet, "/h5/institution/wechat/callback", true},
		{http.MethodGet, "/v1/auth/wx-login", false},
		{http.MethodPost, "/v1/payments/wechat/notify", true},
		{http.MethodGet, "/v1/payments/wechat/notify", false},
		{http.MethodPost, "/v1/payments/wechat/refund-notify", true},
		{http.MethodGet, "/v1/payments/wechat/refund-notify", false},
		{http.MethodGet, "/v1/ranking", true},
		{http.MethodPost, "/v1/ranking", false},
		{http.MethodGet, "/v1/institution/ranking", true},
		{http.MethodPost, "/v1/institution/ranking", false},
		{http.MethodGet, "/v1/dancers/entry-1", true},
		{http.MethodPost, "/v1/dancers/entry-1", false},
		{http.MethodGet, "/v1/dancers/entry-1/extra", false},
		{http.MethodGet, "/v1/contents/announcement", true},
		{http.MethodPost, "/v1/contents/announcement", false},
		{http.MethodPut, "/v1/contents/announcement", false},
		{http.MethodGet, "/v1/contents/a/b", false},
		{http.MethodGet, "/v1/config", true},
		{http.MethodPost, "/v1/config", false},
		{http.MethodGet, "/v1/site-config", true},
		{http.MethodPost, "/v1/site-config", false},
		{http.MethodGet, "/v1/miniapp/events", true},
		{http.MethodGet, "/v1/miniapp/events/01920000-0000-7000-8000-000000000001", true},
		{http.MethodGet, "/v1/miniapp/add-ons", true},
		{http.MethodPost, "/v1/miniapp/events", false},
		{http.MethodGet, "/v1/miniapp/events/a/b", false},
		{http.MethodGet, "/static/events/1/cover.jpg", true},
		{http.MethodPost, "/static/events/1/cover.jpg", false},
		{http.MethodGet, "/h5/abc123", true},
		{http.MethodGet, "/h5/lottery/abc123", true},
		{http.MethodGet, "/h5/lottery/abc123/auth/start", true},
		{http.MethodGet, "/h5/lottery/abc123/auth/callback", true},
		{http.MethodPost, "/h5/lottery/abc123/lookup", true},
		{http.MethodPost, "/h5/lottery/abc123/query", true},
		{http.MethodPost, "/h5/lottery/abc123/draw", true},
		{http.MethodPost, "/h5/lottery/abc123/other", false},
		{http.MethodPost, "/h5/lottery/abc123/auth/start", false},
		{http.MethodPost, "/h5/lottery/abc123/lookup/extra", false},
		{http.MethodPost, "/h5/audio-review/abc123", false},
		// 管理端路径不得被公开白名单放开
		{http.MethodGet, "/v1/events", false},
		{http.MethodGet, "/v1/events/01920000-0000-7000-8000-000000000001", false},
		{http.MethodGet, "/v1/institutions", false},
		{http.MethodGet, "/v1/registrations", false},
		{http.MethodGet, "/v1/orders", false},
		{http.MethodGet, "/v1/admin-logs", false},
	}
	for _, tc := range publicCases {
		if got := IsPublicRoute(tc.method, tc.path); got != tc.want {
			t.Errorf("IsPublicRoute(%s, %s) = %v，期望 %v", tc.method, tc.path, got, tc.want)
		}
	}

	userCases := []struct {
		path string
		want bool
	}{
		{"/v1/auth/phone", true},
		{"/v1/miniapp/events", true},
		{"/v1/miniapp/events/abc", true},
		{"/v1/miniapp/registrations", true},
		{"/v1/miniapp/registrations/1/materials", true},
		{"/v1/miniapp/orders/1/prepay", true},
		{"/v1/events", false},
		{"/v1/registrations", false},
		{"/v1/institution/ranking", false},
		{"/v1/institutions", false},
		{"/v1/contents/announcement", false},
	}
	for _, tc := range userCases {
		if got := IsUserRoute(tc.path); got != tc.want {
			t.Errorf("IsUserRoute(%s) = %v，期望 %v", tc.path, got, tc.want)
		}
	}
}

func TestMiddlewarePublicGETOnly(t *testing.T) {
	// 公开 GET 接口免登录
	for _, path := range []string{
		"/v1/ranking", "/v1/institution/ranking", "/v1/dancers/entry-1",
		"/v1/contents/announcement", "/v1/config", "/v1/site-config",
		"/v1/miniapp/events", "/v1/miniapp/events/01920000-0000-7000-8000-000000000001",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec, reached := serve(t, req)
		if !reached {
			t.Fatalf("GET %s 应免登录放行，status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}
	// 同一路径非 GET 方法不放行
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/v1/ranking"},
		{http.MethodPut, "/v1/contents/announcement"},
		{http.MethodPost, "/v1/miniapp/events"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec, reached := serve(t, req)
		if reached || rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s 不应免登录，reached=%v status=%d", tc.method, tc.path, reached, rec.Code)
		}
	}
	// 管理端路径保持鉴权
	adminToken, err := GenerateToken(uuid.New(), AccessAdmin, authSecretKey, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/events", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: adminToken})
	if _, reached := serve(t, req); !reached {
		t.Fatal("携带有效管理员 cookie 应可访问管理端 /v1/events")
	}
	req = httptest.NewRequest(http.MethodGet, "/v1/events", nil)
	rec, reached := serve(t, req)
	if reached || rec.Code != http.StatusUnauthorized {
		t.Fatalf("管理端 /v1/events 不应免登录，reached=%v status=%d", reached, rec.Code)
	}
}

func TestMiddlewareUserRoutesRejectNonUserTokens(t *testing.T) {
	userToken, err := GenerateUserToken(uuid.New(), uuid.New(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	adminToken, err := GenerateToken(uuid.New(), AccessAdmin, authSecretKey, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	institutionToken, err := GenerateToken(uuid.New(), "institution", authSecretKey, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	// 构造 access=user 但 audience 非 miniapp 的伪造 token，确认校验 audience。
	now := time.Now()
	wrongAudienceToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, Auth{
		UserID: uuid.New(), Access: AccessUser,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)), Audience: []string{"institution"},
		},
	}).SignedString([]byte(authSecretKey))
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		"/v1/auth/phone",
		"/v1/miniapp/registrations/mine",
		"/v1/miniapp/orders/01920000-0000-7000-8000-000000000001/prepay",
		"/v1/miniapp/registrations/01920000-0000-7000-8000-000000000001/materials",
	} {
		// 合法用户 Bearer 放行
		req := httptest.NewRequest(http.MethodPut, path, nil)
		req.Header.Set("Authorization", "Bearer "+userToken)
		if _, reached := serve(t, req); !reached {
			t.Fatalf("合法用户 token 应放行 %s", path)
		}
		// 无凭证 401
		req = httptest.NewRequest(http.MethodGet, path, nil)
		rec, reached := serve(t, req)
		if reached || rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s 缺少用户 token 应 401，reached=%v status=%d", path, reached, rec.Code)
		}
		// 仅有管理员 cookie 401（用户接口只认 Bearer）
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: adminToken})
		rec, reached = serve(t, req)
		if reached || rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s 携带管理员 cookie 应 401，reached=%v status=%d", path, reached, rec.Code)
		}
		// 管理端 token / 机构 token / 错误 audience 403
		for name, tok := range map[string]string{
			"admin": adminToken, "institution": institutionToken, "wrong-audience": wrongAudienceToken,
		} {
			req = httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			rec, reached = serve(t, req)
			if reached || rec.Code != http.StatusForbidden {
				t.Fatalf("%s 携带 %s token 应 403，reached=%v status=%d", path, name, reached, rec.Code)
			}
		}
	}
}

func TestMiddlewarePublicRouteOptionalUserContext(t *testing.T) {
	userID := uuid.New()
	userToken, err := GenerateUserToken(userID, uuid.New(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	run := func(token string) (*Auth, bool) {
		var got *Auth
		var ok bool
		handler := Middleware()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got, ok = FromContext(r.Context())
		}))
		req := httptest.NewRequest(http.MethodGet, "/v1/miniapp/events", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		handler.ServeHTTP(httptest.NewRecorder(), req)
		return got, ok
	}
	if a, ok := run(userToken); !ok || a == nil || a.UserID != userID {
		t.Fatalf("公开接口携带用户 token 应写入用户上下文: ok=%v auth=%+v", ok, a)
	}
	if _, ok := run(""); ok {
		t.Fatal("公开接口匿名访问不应写入用户上下文")
	}
	if _, ok := run("not-a-jwt"); ok {
		t.Fatal("公开接口携带非法 token 应按匿名处理")
	}
}
