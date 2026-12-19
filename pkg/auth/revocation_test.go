package auth

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

func tokenJTI(t *testing.T, token string) string {
	t.Helper()
	claims := decodeTokenPayload(t, token)
	jti, _ := claims["jti"].(string)
	if jti == "" {
		t.Fatalf("token 缺少 jti: %v", claims)
	}
	return jti
}

func TestMemoryRevocationStore_AdminAndTokenRevocation(t *testing.T) {
	store := NewMemoryRevocationStore()
	adminA := uuid.New()
	adminB := uuid.New()
	exp := time.Now().Add(time.Hour)

	tokenA1, err := GenerateToken(adminA, AccessAdmin, authSecretKey, exp)
	if err != nil {
		t.Fatal(err)
	}
	tokenA2, err := GenerateToken(adminA, AccessAdmin, authSecretKey, exp)
	if err != nil {
		t.Fatal(err)
	}
	tokenB, err := GenerateToken(adminB, AccessCS, authSecretKey, exp)
	if err != nil {
		t.Fatal(err)
	}
	jtiA1, jtiA2, jtiB := tokenJTI(t, tokenA1), tokenJTI(t, tokenA2), tokenJTI(t, tokenB)

	store.RegisterToken(jtiA1, adminA, exp)
	store.RegisterToken(jtiA2, adminA, exp)
	store.RegisterToken(jtiB, adminB, exp)

	for _, jti := range []string{jtiA1, jtiA2, jtiB} {
		if store.IsTokenRevoked(jti) {
			t.Fatalf("注册后未吊销的 token %s 不应被标记为失效", jti)
		}
	}

	// 原停用账号：吊销其全部已签发 token
	store.RevokeAdminTokens(adminA)
	if !store.IsTokenRevoked(jtiA1) || !store.IsTokenRevoked(jtiA2) {
		t.Fatal("停用管理员后其全部 token 应被吊销")
	}
	if store.IsTokenRevoked(jtiB) {
		t.Fatal("吊销管理员 A 不应误伤管理员 B 的 token")
	}

	// 登出：仅吊销当前 token
	store.RevokeToken(jtiB, exp)
	if !store.IsTokenRevoked(jtiB) {
		t.Fatal("登出后当前 token 应被吊销")
	}
}

func TestMiddlewareWithRevocationStore(t *testing.T) {
	store := NewMemoryRevocationStore()
	adminID := uuid.New()
	csID := uuid.New()
	exp := time.Now().Add(time.Hour)

	adminToken, err := GenerateToken(adminID, AccessAdmin, authSecretKey, exp)
	if err != nil {
		t.Fatal(err)
	}
	csToken, err := GenerateToken(csID, AccessCS, authSecretKey, exp)
	if err != nil {
		t.Fatal(err)
	}
	store.RegisterToken(tokenJTI(t, adminToken), adminID, exp)
	csJTI := tokenJTI(t, csToken)
	store.RegisterToken(csJTI, csID, exp)

	call := func(token string) (*httptest.ResponseRecorder, bool) {
		reached := false
		h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
			w.WriteHeader(http.StatusNoContent)
		})
		req := httptest.NewRequest(http.MethodGet, "/v1/admins/current", nil)
		req.Header.Set("Accept", "application/protojson")
		req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
		rec := httptest.NewRecorder()
		MiddlewareWithRevocationStore(store)(h).ServeHTTP(rec, req)
		return rec, reached
	}

	if rec, reached := call(adminToken); !reached {
		t.Fatalf("未吊销的管理员 token 应放行，status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 停用管理员：旧 token 立即返回 401 UNAUTHENTICATED
	store.RevokeAdminTokens(adminID)
	rec, reached := call(adminToken)
	if reached {
		t.Fatal("已吊销的管理员 token 不应到达 handler")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("已吊销 token 应返回 401，实际=%d", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应体不是 JSON: %v %s", err, rec.Body.String())
	}
	if body.Reason != "UNAUTHENTICATED" {
		t.Fatalf("已吊销 token reason=%q，期望 UNAUTHENTICATED", body.Reason)
	}

	// 其他角色（客服）不受误伤
	if rec, reached := call(csToken); !reached {
		t.Fatalf("未吊销的客服 token 应放行，status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 登出黑名单：仅吊销客服当前 token
	store.RevokeToken(csJTI, exp)
	if rec, reached := call(csToken); reached || rec.Code != http.StatusUnauthorized {
		t.Fatalf("登出后旧客服 cookie 应 401，reached=%v status=%d", reached, rec.Code)
	}
}

func TestMiddlewareRevocationDoesNotAffectUserAndInstitutionTokens(t *testing.T) {
	store := NewMemoryRevocationStore()
	// 主动在吊销表里放一条记录，确认不会误伤用户/机构 token 路径
	store.RevokeToken("unrelated-jti", time.Now().Add(time.Hour))

	userToken, err := GenerateUserToken(uuid.New(), uuid.New(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	instToken, err := GenerateInstitutionToken(uuid.New(), uuid.New(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}

	userReached, instReached := false, false
	filter := MiddlewareWithRevocationStore(store)

	req := httptest.NewRequest(http.MethodGet, "/v1/miniapp/registrations/mine", nil)
	req.Header.Set("Authorization", "Bearer "+userToken)
	filter(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { userReached = true })).ServeHTTP(httptest.NewRecorder(), req)
	if !userReached {
		t.Fatal("用户 token 不应受管理员吊销表影响")
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/institution/auth/current", nil)
	req.Header.Set("Authorization", "Bearer "+instToken)
	filter(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { instReached = true })).ServeHTTP(httptest.NewRecorder(), req)
	if !instReached {
		t.Fatal("机构 token 不应受管理员吊销表影响")
	}
}

// 用户 token（即使被放进后台 cookie）也不能访问管理端接口。
func TestMiddlewareRejectsNonStaffTokenOnAdminRoute(t *testing.T) {
	store := NewMemoryRevocationStore()
	userToken, err := GenerateUserToken(uuid.New(), uuid.New(), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/admins/current", nil)
	req.Header.Set("Accept", "application/protojson")
	req.AddCookie(&http.Cookie{Name: cookieName, Value: userToken})
	reached := false
	rec := httptest.NewRecorder()
	MiddlewareWithRevocationStore(store)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true })).ServeHTTP(rec, req)
	if reached || rec.Code != http.StatusUnauthorized {
		t.Fatalf("用户 token 访问管理端应 401，reached=%v status=%d body=%s", reached, rec.Code, rec.Body.String())
	}
}

func TestDefaultRevocationStoreIsInjectable(t *testing.T) {
	old := DefaultRevocationStore()
	custom := NewMemoryRevocationStore()
	SetDefaultRevocationStore(custom)
	defer SetDefaultRevocationStore(old)
	if DefaultRevocationStore() != custom {
		t.Fatal("SetDefaultRevocationStore 应可注入自定义吊销存储")
	}
}
