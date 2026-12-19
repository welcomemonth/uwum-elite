package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
)

func decodeTokenPayload(t *testing.T, token string) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token 格式异常: %q", token)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("解码 payload 失败: %v", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("解析 payload 失败: %v", err)
	}
	return claims
}

func TestGenerateAndParseInstitutionToken(t *testing.T) {
	instID := uuid.New()
	acctID := uuid.New()
	exp := time.Now().Add(time.Hour)
	token, err := GenerateInstitutionToken(instID, acctID, exp)
	if err != nil {
		t.Fatalf("签发机构 token 失败: %v", err)
	}

	// claims 仅包含机构标识与标准声明，不含敏感或管理员/用户字段
	claims := decodeTokenPayload(t, token)
	if claims["institution_id"] != instID.String() || claims["account_id"] != acctID.String() {
		t.Fatalf("机构 claims 异常: %v", claims)
	}
	allowed := map[string]bool{
		"institution_id": true, "account_id": true, "aud": true, "exp": true,
		"nbf": true, "iat": true, "iss": true, "sub": true, "jti": true,
	}
	for key := range claims {
		if !allowed[key] {
			t.Fatalf("机构 token 含多余 claim %q: %v", key, claims)
		}
	}
	for _, forbidden := range []string{"access", "password", "phone", "login_phone", "identity_id", "id"} {
		if _, ok := claims[forbidden]; ok {
			t.Fatalf("机构 token 不应含 %q: %v", forbidden, claims)
		}
	}
	aud, ok := claims["aud"].([]any)
	if !ok || len(aud) != 1 || aud[0] != AudienceInstitution {
		t.Fatalf("aud 应为 [%s]，实际=%v", AudienceInstitution, claims["aud"])
	}

	parsed, err := ParseInstitutionToken(token, authSecretKey)
	if err != nil {
		t.Fatalf("解析机构 token 失败: %v", err)
	}
	if parsed.InstitutionID != instID || parsed.AccountID != acctID {
		t.Fatalf("解析结果异常: %+v", parsed)
	}
	if len(parsed.Audience) != 1 || parsed.Audience[0] != AudienceInstitution {
		t.Fatalf("解析 aud 异常: %+v", parsed.Audience)
	}
}

func TestParseInstitutionTokenRejectsCrossTokens(t *testing.T) {
	instID := uuid.New()
	acctID := uuid.New()
	instToken, err := GenerateInstitutionToken(instID, acctID, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	adminToken, err := GenerateToken(uuid.New(), AccessAdmin, authSecretKey, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	userToken, err := GenerateUserToken(uuid.New(), uuid.New(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	expiredToken, err := GenerateInstitutionToken(instID, acctID, time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}

	// 机构解析器拒绝管理员/用户/过期/错误密钥 token
	for name, tok := range map[string]string{
		"管理员 token": adminToken,
		"用户 token":  userToken,
		"过期 token":  expiredToken,
		"错误密钥":      strings.Join([]string{strings.Split(instToken, ".")[0], strings.Split(instToken, ".")[1], "bad"}, "."),
	} {
		if _, err := ParseInstitutionToken(tok, authSecretKey); err == nil {
			t.Fatalf("%s 应被 ParseInstitutionToken 拒绝", name)
		} else if errors.Reason(err) != reasonUnauthenticated {
			t.Fatalf("%s 应返回 UNAUTHENTICATED，实际=%v", name, err)
		}
	}
	if _, err := ParseInstitutionToken(instToken, "other-secret"); err == nil {
		t.Fatal("错误密钥应解析失败")
	}

	// 既有 ParseToken 拒绝机构 token，避免被管理员/用户接口接受
	if _, err := ParseToken(instToken, authSecretKey); err == nil {
		t.Fatal("ParseToken 不应接受 aud=institution 的 token")
	} else if errors.Reason(err) != reasonUnauthenticated {
		t.Fatalf("ParseToken 拒绝机构 token 应返回 UNAUTHENTICATED，实际=%v", err)
	}
}

func TestInstitutionContextHelpers(t *testing.T) {
	if err := RequireInstitution(context.Background()); err != ErrUnauthenticated {
		t.Fatalf("未登录应返回 ErrUnauthenticated，实际=%v", err)
	}
	if InstitutionFromContextOK(context.Background()) {
		t.Fatal("未登录不应有机构身份")
	}
	if InstitutionID(context.Background()) != nil || InstitutionAccountID(context.Background()) != nil {
		t.Fatal("未登录机构 ID 应为 nil")
	}

	// 管理员身份访问机构 helper 应 403
	adminCtx := NewContext(context.Background(), &Auth{UserID: uuid.New(), Access: AccessAdmin})
	if err := RequireInstitution(adminCtx); err != ErrPermissionDenied {
		t.Fatalf("管理员上下文应返回 ErrPermissionDenied，实际=%v", err)
	}

	instID := uuid.New()
	acctID := uuid.New()
	instCtx := NewInstitutionContext(context.Background(), &InstitutionAuth{
		InstitutionID: instID,
		AccountID:     acctID,
	})
	if err := RequireInstitution(instCtx); err != nil {
		t.Fatalf("机构身份校验失败: %v", err)
	}
	got, ok := InstitutionFromContext(instCtx)
	if !ok || got.InstitutionID != instID || got.AccountID != acctID {
		t.Fatalf("InstitutionFromContext 异常: %+v ok=%v", got, ok)
	}
	if id := InstitutionID(instCtx); id == nil || *id != instID {
		t.Fatalf("InstitutionID 异常: %v", id)
	}
	if id := InstitutionAccountID(instCtx); id == nil || *id != acctID {
		t.Fatalf("InstitutionAccountID 异常: %v", id)
	}
	// 机构上下文不是管理员/用户身份
	if err := RequireAdmin(instCtx); err != ErrUnauthenticated && err != ErrPermissionDenied {
		t.Fatalf("机构上下文访问管理员 helper 应被拒绝，实际=%v", err)
	}
	if err := RequireUser(instCtx); err != ErrUnauthenticated && err != ErrPermissionDenied {
		t.Fatalf("机构上下文访问用户 helper 应被拒绝，实际=%v", err)
	}
}

func InstitutionFromContextOK(ctx context.Context) bool {
	_, ok := InstitutionFromContext(ctx)
	return ok
}

func TestMiddlewareInstitutionPathRules(t *testing.T) {
	instID := uuid.New()
	acctID := uuid.New()
	instToken, err := GenerateInstitutionToken(instID, acctID, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	adminToken, err := GenerateToken(uuid.New(), AccessAdmin, authSecretKey, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	userToken, err := GenerateUserToken(uuid.New(), uuid.New(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	// 免登录路径：机构登录仅 login 免登录
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/v1/institution/auth/login"},
		{http.MethodGet, "/v1/institution/ranking"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		rec, reached := serve(t, req)
		if !reached {
			t.Fatalf("%s %s 应免登录，实际 status=%d body=%s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// 受保护机构路径缺少凭证 / 携带管理员或用户 token 均应拒绝
	protectedPaths := []string{"/v1/institution/auth/current", "/v1/institution/auth/logout", "/v1/institution/business"}
	for _, path := range protectedPaths {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec, reached := serve(t, req)
		if reached || rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s 无凭证应 401，reached=%v status=%d", path, reached, rec.Code)
		}

		// 管理员 cookie 不可访问机构接口
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: adminToken})
		rec, reached = serve(t, req)
		if reached || rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s 管理员 cookie 应 401，reached=%v status=%d", path, reached, rec.Code)
		}
		// 管理员 Bearer 不可访问机构接口
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+adminToken)
		rec, reached = serve(t, req)
		if reached || rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s 管理员 Bearer 应 401，reached=%v status=%d", path, reached, rec.Code)
		}
		// 用户 Bearer 不可访问机构接口
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+userToken)
		rec, reached = serve(t, req)
		if reached || rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s 用户 Bearer 应 401，reached=%v status=%d", path, reached, rec.Code)
		}
		// 合法机构 Bearer 可访问
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+instToken)
		rec, reached = serve(t, req)
		if !reached {
			t.Fatalf("%s 合法机构 token 应通过，status=%d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	// 机构 token 不可访问管理员/用户接口
	req := httptest.NewRequest(http.MethodGet, "/v1/institutions", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: instToken})
	rec, reached := serve(t, req)
	if reached || rec.Code != http.StatusUnauthorized {
		t.Fatalf("机构 token 作为管理员 cookie 应 401，reached=%v status=%d", reached, rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/v1/institutions", nil)
	req.Header.Set("Authorization", "Bearer "+instToken)
	rec, reached = serve(t, req)
	if reached || rec.Code != http.StatusUnauthorized {
		t.Fatalf("机构 Bearer 访问管理员接口应 401，reached=%v status=%d", reached, rec.Code)
	}
	req = httptest.NewRequest(http.MethodPut, "/v1/auth/phone", nil)
	req.Header.Set("Authorization", "Bearer "+instToken)
	rec, reached = serve(t, req)
	if reached || rec.Code != http.StatusUnauthorized {
		t.Fatalf("机构 Bearer 访问用户接口应 401，reached=%v status=%d", reached, rec.Code)
	}
}

// 验证中间件写入机构上下文，handler 可读取机构身份。
func TestMiddlewareInstitutionContextInjected(t *testing.T) {
	instID := uuid.New()
	acctID := uuid.New()
	token, err := GenerateInstitutionToken(instID, acctID, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var got *InstitutionAuth
	handler := Middleware()(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if err := RequireInstitution(r.Context()); err != nil {
			t.Errorf("RequireInstitution 失败: %v", err)
		}
		got, _ = InstitutionFromContext(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "/v1/institution/auth/current", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK && rec.Code != http.StatusNoContent && rec.Code != 0 {
		t.Fatalf("合法请求不应被中间件拒绝，status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got == nil || got.InstitutionID != instID || got.AccountID != acctID {
		t.Fatalf("handler 未获取到机构身份: %+v", got)
	}
}
