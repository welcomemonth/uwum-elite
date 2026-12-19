package ratelimit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

type fakeClock struct {
	now time.Time
}

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

func TestMemoryLimiter_WindowAndIsolation(t *testing.T) {
	clock := &fakeClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	l := NewMemoryLimiterWithClock(3, time.Minute, clock.Now)
	for i := 0; i < 3; i++ {
		if !l.Allow("ip:1") {
			t.Fatalf("窗口内第 %d 次应允许", i+1)
		}
	}
	if l.Allow("ip:1") {
		t.Fatal("超过窗口限额应拒绝")
	}
	if !l.Allow("ip:2") {
		t.Fatal("不同 key 不应互相影响")
	}
	clock.Advance(time.Minute)
	if !l.Allow("ip:1") {
		t.Fatal("新窗口应重新计数")
	}
}

func TestDefaultConfigAndEnvOverride(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.AdminLogin.Requests != 10 || cfg.AdminLogin.Window != time.Minute {
		t.Fatalf("管理员登录默认限流应为 10/min，实际=%+v", cfg.AdminLogin)
	}
	if cfg.InstitutionLogin.Requests != 30 || cfg.UserLogin.Requests != 30 {
		t.Fatalf("机构/小程序登录默认限流异常: institution=%+v user=%+v", cfg.InstitutionLogin, cfg.UserLogin)
	}
	if cfg.PublicH5.Requests != 60 || cfg.PublicRead.Requests != 120 {
		t.Fatalf("公开接口默认限流异常: h5=%+v read=%+v", cfg.PublicH5, cfg.PublicRead)
	}
	if cfg.SMSSend.Requests <= 0 || cfg.PhoneView.Requests <= 0 {
		t.Fatalf("短信/手机号查看默认限流应开启: sms=%+v phone=%+v", cfg.SMSSend, cfg.PhoneView)
	}

	t.Setenv("RATE_LIMIT_ADMIN_LOGIN", "2/5s")
	t.Setenv("RATE_LIMIT_SMS_SEND", "7/30s")
	override := ConfigFromEnv()
	if override.AdminLogin.Requests != 2 || override.AdminLogin.Window != 5*time.Second {
		t.Fatalf("环境变量覆盖管理员登录限流失败: %+v", override.AdminLogin)
	}
	if override.SMSSend.Requests != 7 || override.SMSSend.Window != 30*time.Second {
		t.Fatalf("环境变量覆盖短信限流失败: %+v", override.SMSSend)
	}
	if override.PublicH5 != cfg.PublicH5 {
		t.Fatalf("未覆盖的类别应保持默认: %+v", override.PublicH5)
	}

	t.Setenv("RATE_LIMIT_DISABLED", "true")
	if !ConfigFromEnv().Disabled {
		t.Fatal("RATE_LIMIT_DISABLED=true 应关闭限流")
	}
}

func TestErrReasonMatchesAdminEnum(t *testing.T) {
	if ReasonTooManyRequests != adminv1.ErrorReason_TOO_MANY_REQUESTS.String() {
		t.Fatalf("限流 reason=%q 应与 proto 枚举 %q 一致", ReasonTooManyRequests, adminv1.ErrorReason_TOO_MANY_REQUESTS.String())
	}
}

type errorBody struct {
	Code    int32  `json:"code"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

func doRequest(filter func(http.Handler) http.Handler, method, path string, setup func(*http.Request)) *httptest.ResponseRecorder {
	reached := false
	h := filter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.Header().Set("X-Reached", "1")
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Accept", "application/protojson")
	if setup != nil {
		setup(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if reached {
		rec.Header().Set("X-Reached", "1")
	}
	return rec
}

func TestMiddlewareLimitsLoginAndIsolatesRoutes(t *testing.T) {
	cfg := DefaultConfig()
	cfg.AdminLogin = Limit{Requests: 2, Window: time.Minute}
	filter := MiddlewareWithConfig(cfg)

	for i := 0; i < 2; i++ {
		rec := doRequest(filter, http.MethodPost, "/v1/admins/login", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("前 2 次登录应放行，status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
	rec := doRequest(filter, http.MethodPost, "/v1/admins/login", nil)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("第 3 次登录应 429，实际=%d body=%s", rec.Code, rec.Body.String())
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("429 响应应为 JSON: %v %s", err, rec.Body.String())
	}
	if body.Reason != ReasonTooManyRequests {
		t.Fatalf("429 reason=%q 期望 %q", body.Reason, ReasonTooManyRequests)
	}
	// 其他路由不受登录限流影响
	rec = doRequest(filter, http.MethodGet, "/v1/events", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("其他路由不应被登录限流误伤，status=%d body=%s", rec.Code, rec.Body.String())
	}
	// 公开 H5 路由单独计数
	rec = doRequest(filter, http.MethodGet, "/h5/audio-review/abc", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("H5 首次请求应放行，status=%d", rec.Code)
	}
}

func TestMiddlewareLimitsPublicH5AndRead(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PublicH5 = Limit{Requests: 2, Window: time.Minute}
	cfg.PublicRead = Limit{Requests: 3, Window: time.Minute}
	filter := MiddlewareWithConfig(cfg)

	for i := 0; i < 2; i++ {
		if rec := doRequest(filter, http.MethodGet, "/h5/audio-review/token", nil); rec.Code != http.StatusOK {
			t.Fatalf("H5 第 %d 次应放行: %d", i+1, rec.Code)
		}
	}
	if rec := doRequest(filter, http.MethodGet, "/h5/audio-review/token", nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("H5 超过限额应 429，实际=%d", rec.Code)
	}
	// 不同类别（公开只读）独立计数
	for i := 0; i < 3; i++ {
		if rec := doRequest(filter, http.MethodGet, "/v1/config", nil); rec.Code != http.StatusOK {
			t.Fatalf("公开只读第 %d 次应放行: %d", i+1, rec.Code)
		}
	}
	if rec := doRequest(filter, http.MethodGet, "/v1/config", nil); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("公开只读超过限额应 429，实际=%d", rec.Code)
	}
	// 管理端路由不被公开只读限流影响
	if rec := doRequest(filter, http.MethodGet, "/v1/events", nil); rec.Code != http.StatusOK {
		t.Fatalf("管理端路由不应被公开限流误伤: %d", rec.Code)
	}
}

func TestMiddlewareLimitsSensitiveRoutesPerAccount(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SMSSend = Limit{Requests: 2, Window: time.Minute}
	cfg.PhoneView = Limit{Requests: 2, Window: time.Minute}
	filter := MiddlewareWithConfig(cfg)
	adminA := uuid.New()
	adminB := uuid.New()

	// 模拟鉴权过滤器先写入管理员上下文
	withAdmin := func(id uuid.UUID) func(http.Handler) http.Handler {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := auth.NewContext(context.Background(), &auth.Auth{UserID: id, Access: auth.AccessAdmin})
				next.ServeHTTP(w, r.WithContext(ctx))
			})
		}
	}
	run := func(roleID uuid.UUID, method, path string) int {
		h := withAdmin(roleID)(filter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})))
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Accept", "application/protojson")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	// 短信发送：按账号限流，账号间隔离
	for i := 0; i < 2; i++ {
		if got := run(adminA, http.MethodPost, "/v1/messages/dispatch"); got != http.StatusOK {
			t.Fatalf("短信第 %d 次应放行: %d", i+1, got)
		}
	}
	if got := run(adminA, http.MethodPost, "/v1/messages/dispatch"); got != http.StatusTooManyRequests {
		t.Fatalf("同账号短信超限应 429，实际=%d", got)
	}
	if got := run(adminB, http.MethodPost, "/v1/messages/dispatch"); got != http.StatusOK {
		t.Fatalf("其他账号短信不应被误伤: %d", got)
	}
	// 手机号查看敏感接口按账号限流
	for i := 0; i < 2; i++ {
		if got := run(adminB, http.MethodGet, "/v1/materials/missing"); got != http.StatusOK {
			t.Fatalf("手机号查看第 %d 次应放行: %d", i+1, got)
		}
	}
	if got := run(adminB, http.MethodGet, "/v1/materials/missing"); got != http.StatusTooManyRequests {
		t.Fatalf("手机号查看超限应 429，实际=%d", got)
	}
	// 普通查询不受敏感接口限额影响
	if got := run(adminB, http.MethodGet, "/v1/orders"); got != http.StatusOK {
		t.Fatalf("普通路由不应被敏感接口限流误伤: %d", got)
	}
}
