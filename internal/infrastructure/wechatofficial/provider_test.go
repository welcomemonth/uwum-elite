package wechatofficial

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	biz "github.com/welcomemonth/uwum-elite/internal/biz/wechatofficial"
)

// ---- 测试辅助 ----

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock(t time.Time) *testClock {
	return &testClock{now: t}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func requireReason(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", kratoserrors.Reason(want))
	}
	if got := kratoserrors.Reason(err); got != kratoserrors.Reason(want) {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", kratoserrors.Reason(want), got, err)
	}
	if !errors.Is(err, want) {
		t.Fatalf("errors.Is 应匹配目标错误: %v", err)
	}
}

func clearWechatEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"WECHAT_OFFICIAL_APPID",
		"WECHAT_OFFICIAL_SECRET",
		"WECHAT_MP_APPID",
		"WECHAT_MP_SECRET",
		"WECHAT_OFFICIAL_REDIRECT_DOMAIN",
		"WECHAT_OAUTH_MOCK",
		"APP_ENV",
	} {
		t.Setenv(key, "")
	}
}

func writeJSON(t *testing.T, w http.ResponseWriter, payload any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		t.Errorf("写响应失败: %v", err)
	}
}

// ---- 授权 URL 与签名 ----

func TestBuildAuthorizeURL(t *testing.T) {
	p := NewProvider(Config{
		AppID:          "wx-official",
		RedirectDomain: "h5.example.com",
	})

	raw := p.BuildAuthorizeURL("https://h5.example.com/h5/lottery/abc/auth/callback", "state-1")
	if !strings.HasPrefix(raw, "https://open.weixin.qq.com/connect/oauth2/authorize?") {
		t.Fatalf("授权地址前缀异常: %s", raw)
	}
	if !strings.HasSuffix(raw, "#wechat_redirect") {
		t.Fatalf("授权地址缺少 #wechat_redirect: %s", raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("解析授权地址失败: %v", err)
	}
	q := u.Query()
	if q.Get("appid") != "wx-official" || q.Get("response_type") != "code" ||
		q.Get("scope") != "snsapi_userinfo" || q.Get("state") != "state-1" {
		t.Fatalf("授权查询参数异常: %v", q)
	}
	if got := q.Get("redirect_uri"); got != "https://h5.example.com/h5/lottery/abc/auth/callback" {
		t.Fatalf("redirect_uri 异常: %s", got)
	}

	// 相对路径按回调域名补全，且不重复添加 https
	raw2 := p.BuildAuthorizeURL("/h5/cb", "state-2")
	u2, _ := url.Parse(raw2)
	if got := u2.Query().Get("redirect_uri"); got != "https://h5.example.com/h5/cb" {
		t.Fatalf("相对路径补全异常: %s", got)
	}
	// 已是完整地址时保持原样
	raw3 := p.BuildAuthorizeURL("http://other/cb", "state-3")
	u3, _ := url.Parse(raw3)
	if got := u3.Query().Get("redirect_uri"); got != "http://other/cb" {
		t.Fatalf("完整地址不应改写: %s", got)
	}
}

func TestComputeJSAPISignature_OfficialSample(t *testing.T) {
	// 微信官方文档校验样例
	const (
		ticket    = "sM4AOVdWfPE4DxkXGEs8VMCPGGVi4C3VM0P37wVUCFvkVAy_90u5h9nbSlYy3-Sl-HhTdfl2fzFy1AOcHKP7qg"
		nonce     = "Wm3WZYTPz0wzccnW"
		timestamp = int64(1414587457)
		pageURL   = "http://mp.weixin.qq.com?params=value"
		want      = "0f9de62fce790f9a083d5c99e95740ceb90c27ed"
	)
	if got := ComputeJSAPISignature(ticket, nonce, timestamp, pageURL); got != want {
		t.Fatalf("官方样例签名不一致: got=%s want=%s", got, want)
	}
	// url 的 # 片段应被去掉
	if got := ComputeJSAPISignature(ticket, nonce, timestamp, pageURL+"#wechat_redirect"); got != want {
		t.Fatalf("应忽略 # 片段: got=%s want=%s", got, want)
	}
}

// ---- mock 模式与环境变量 ----

func TestMockModeFromEnv(t *testing.T) {
	clearWechatEnv(t)
	t.Setenv("WECHAT_OAUTH_MOCK", "1")
	p := NewFromEnv()
	ctx := context.Background()

	if p.AppID() != DefaultMockAppID {
		t.Fatalf("默认 mock appid 异常: %s", p.AppID())
	}
	profile, err := p.ExchangeCode(ctx, "mock:openid-1:union-1:n1")
	if err != nil {
		t.Fatalf("mock 换取身份失败: %v", err)
	}
	if profile.AppID != DefaultMockAppID || profile.OpenID != "openid-1" || profile.UnionID != "union-1" ||
		profile.Nickname == "" || profile.AvatarURL == "" {
		t.Fatalf("mock profile 字段异常: %+v", profile)
	}
	// 同一 code 只能使用一次
	_, err = p.ExchangeCode(ctx, "mock:openid-1:union-1:n1")
	requireReason(t, err, biz.ErrCodeInvalid)
	// 换 nonce 可再次使用同一身份
	if _, err := p.ExchangeCode(ctx, "mock:openid-1:union-1:n2"); err != nil {
		t.Fatalf("不同 nonce 应可用: %v", err)
	}
	// unionid 可为空
	noUnion, err := p.ExchangeCode(ctx, "mock:openid-2::n1")
	if err != nil || noUnion.OpenID != "openid-2" || noUnion.UnionID != "" {
		t.Fatalf("空 unionid mock 身份异常: %+v err=%v", noUnion, err)
	}
	for _, bad := range []string{"", "bad", "mock:", "mock:openid-only", "mock::union:n1"} {
		_, err := p.ExchangeCode(ctx, bad)
		requireReason(t, err, biz.ErrCodeInvalid)
	}
}

func TestEnvCredentialsAndMockFallback(t *testing.T) {
	// 显式配置 AppID 的 mock 模式使用配置 AppID
	clearWechatEnv(t)
	t.Setenv("WECHAT_OAUTH_MOCK", "1")
	t.Setenv("WECHAT_OFFICIAL_APPID", "wx-custom")
	p := NewFromEnv()
	if p.AppID() != "wx-custom" {
		t.Fatalf("应使用配置 AppID: %s", p.AppID())
	}
	profile, err := p.ExchangeCode(context.Background(), "mock:oid:uid:1")
	if err != nil || profile.AppID != "wx-custom" {
		t.Fatalf("mock profile AppID 异常: %+v err=%v", profile, err)
	}

	// APP_ENV=dev 且未配置 AppID -> 自动 mock
	clearWechatEnv(t)
	t.Setenv("APP_ENV", "dev")
	p = NewFromEnv()
	if _, err := p.ExchangeCode(context.Background(), "mock:oid2:uid2:1"); err != nil {
		t.Fatalf("dev 未配置 AppID 应回退 mock: %v", err)
	}

	// 非 mock 且未配置凭据 -> ErrNotConfigured
	clearWechatEnv(t)
	t.Setenv("APP_ENV", "prod")
	p = NewFromEnv()
	if p.AppID() != "" {
		t.Fatalf("未配置 AppID 应为空: %s", p.AppID())
	}
	_, err = p.ExchangeCode(context.Background(), "code-1")
	requireReason(t, err, biz.ErrNotConfigured)
	_, err = p.SignJSAPI(context.Background(), "https://h5.example.com/p")
	requireReason(t, err, biz.ErrNotConfigured)

	// 配置了公众号凭据但不是 dev -> 非 mock
	t.Setenv("WECHAT_OFFICIAL_APPID", "wx-prod")
	t.Setenv("WECHAT_OFFICIAL_SECRET", "secret")
	p = NewFromEnv()
	if p.AppID() != "wx-prod" {
		t.Fatalf("应使用生产 AppID: %s", p.AppID())
	}
}

func TestMockSignJSAPI(t *testing.T) {
	clock := newTestClock(time.Unix(1700000000, 0).UTC())
	p := NewProvider(Config{
		AppID: "wx-mock",
		Mock:  true,
		Now:   clock.Now,
	})
	cfg, err := p.SignJSAPI(context.Background(), "https://h5.example.com/page?a=1#section")
	if err != nil {
		t.Fatalf("mock 签名失败: %v", err)
	}
	if cfg.AppID != "wx-mock" || cfg.Timestamp != clock.Now().Unix() || cfg.NonceStr == "" {
		t.Fatalf("mock 签名参数异常: %+v", cfg)
	}
	want := ComputeJSAPISignature(DefaultMockTicket, cfg.NonceStr, cfg.Timestamp, "https://h5.example.com/page?a=1")
	if cfg.Signature != want {
		t.Fatalf("mock 签名不一致: got=%s want=%s", cfg.Signature, want)
	}
	_, err = p.SignJSAPI(context.Background(), "  #frag ")
	requireReason(t, err, biz.ErrInvalidURL)
}

// ---- 真实 OAuth 流程（httptest） ----

func TestExchangeCode_Success(t *testing.T) {
	var tokenHits, userInfoHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sns/oauth2/access_token":
			tokenHits.Add(1)
			q := r.URL.Query()
			if q.Get("appid") != "wx-app" || q.Get("secret") != "wx-secret" ||
				q.Get("code") != "code-ok" || q.Get("grant_type") != "authorization_code" {
				t.Errorf("access_token 参数异常: %v", q)
			}
			writeJSON(t, w, map[string]any{
				"access_token": "user-access-token",
				"expires_in":   7200,
				"openid":       "oid-1",
				"unionid":      "uid-1",
				"scope":        "snsapi_userinfo",
			})
		case "/sns/userinfo":
			userInfoHits.Add(1)
			q := r.URL.Query()
			if q.Get("access_token") != "user-access-token" || q.Get("openid") != "oid-1" {
				t.Errorf("userinfo 参数异常: %v", q)
			}
			writeJSON(t, w, map[string]any{
				"openid":     "oid-1",
				"unionid":    "uid-1",
				"nickname":   "小雨",
				"headimgurl": "https://img.example.com/1.png",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	p := NewProvider(Config{
		AppID:      "wx-app",
		Secret:     "wx-secret",
		APIBaseURL: server.URL,
		HTTPClient: server.Client(),
	})
	profile, err := p.ExchangeCode(context.Background(), " code-ok ")
	if err != nil {
		t.Fatalf("换取身份失败: %v", err)
	}
	if profile.AppID != "wx-app" || profile.OpenID != "oid-1" || profile.UnionID != "uid-1" ||
		profile.Nickname != "小雨" || profile.AvatarURL != "https://img.example.com/1.png" {
		t.Fatalf("profile 异常: %+v", profile)
	}
	if tokenHits.Load() != 1 || userInfoHits.Load() != 1 {
		t.Fatalf("接口调用次数异常: token=%d userinfo=%d", tokenHits.Load(), userInfoHits.Load())
	}
}

func TestExchangeCode_UnionIDFromUserInfoAndUserInfoFailureNonBlocking(t *testing.T) {
	mode := "union-from-info"
	var userInfoHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sns/oauth2/access_token":
			writeJSON(t, w, map[string]any{
				"access_token": "user-token",
				"expires_in":   7200,
				"openid":       "oid-1",
			})
		case "/sns/userinfo":
			userInfoHits.Add(1)
			if mode == "err" {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			if mode == "errcode" {
				writeJSON(t, w, map[string]any{"errcode": 40003, "errmsg": "invalid openid"})
				return
			}
			writeJSON(t, w, map[string]any{
				"openid":     "oid-1",
				"unionid":    "union-from-info",
				"nickname":   "昵称",
				"headimgurl": "https://img/1.png",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := NewProvider(Config{AppID: "wx-app", Secret: "s", APIBaseURL: server.URL, HTTPClient: server.Client()})

	profile, err := p.ExchangeCode(context.Background(), "code-1")
	if err != nil || profile.UnionID != "union-from-info" {
		t.Fatalf("应回填 userinfo 返回的 unionid: %+v err=%v", profile, err)
	}

	// userinfo 接口异常不阻断授权
	for _, m := range []string{"err", "errcode"} {
		mode = m
		profile, err = p.ExchangeCode(context.Background(), "code-2")
		if err != nil {
			t.Fatalf("userinfo 失败不应阻断授权(%s): %v", m, err)
		}
		if profile.OpenID != "oid-1" || profile.Nickname != "" || profile.AvatarURL != "" {
			t.Fatalf("降级 profile 异常(%s): %+v", m, profile)
		}
	}
	if userInfoHits.Load() != 3 {
		t.Fatalf("userinfo 调用次数异常: %d", userInfoHits.Load())
	}
}

func TestExchangeCode_ErrorCodes(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{"invalid code 40029", 200, `{"errcode":40029,"errmsg":"invalid code"}`, biz.ErrCodeInvalid},
		{"code used 40163", 200, `{"errcode":40163,"errmsg":"code been used"}`, biz.ErrCodeInvalid},
		{"missing code 41008", 200, `{"errcode":41008,"errmsg":"missing code"}`, biz.ErrCodeInvalid},
		{"appid invalid 40013", 200, `{"errcode":40013,"errmsg":"invalid appid"}`, biz.ErrAPIError},
		{"missing openid", 200, `{"access_token":"tok"}`, biz.ErrAPIError},
		{"missing access_token", 200, `{"openid":"oid"}`, biz.ErrAPIError},
		{"invalid json", 200, `not-json`, biz.ErrAPIError},
		{"http 500", 500, `internal error`, biz.ErrAPIError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/sns/oauth2/access_token" {
					http.NotFound(w, r)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			p := NewProvider(Config{AppID: "wx-app", Secret: "s", APIBaseURL: server.URL, HTTPClient: server.Client()})
			_, err := p.ExchangeCode(context.Background(), "code-x")
			requireReason(t, err, tc.wantErr)
		})
	}

	// 空 code 直接判定无效，不访问网络
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("不应访问网络")
	}))
	defer server.Close()
	p := NewProvider(Config{AppID: "wx-app", Secret: "s", APIBaseURL: server.URL, HTTPClient: server.Client()})
	_, err := p.ExchangeCode(context.Background(), "  ")
	requireReason(t, err, biz.ErrCodeInvalid)

	// 网络不可达
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	p = NewProvider(Config{AppID: "wx-app", Secret: "s", APIBaseURL: closedURL, HTTPClient: &http.Client{Timeout: time.Second}})
	_, err = p.ExchangeCode(context.Background(), "code-net")
	requireReason(t, err, biz.ErrAPIError)
}

// ---- JS-SDK 缓存与签名（httptest） ----

type jsapiServer struct {
	server      *httptest.Server
	tokenCalls  atomic.Int32
	ticketCalls atomic.Int32
	tokenSeq    atomic.Int32
	ticketSeq   atomic.Int32
	tokenExp    int
	ticketExp   int
	tokenErr    string
	ticketErr   string
	failTicket  atomic.Int32 // 首次返回 40001 的次数
	mu          sync.Mutex
}

func newJSAPIServer(t *testing.T, tokenExp, ticketExp int) *jsapiServer {
	t.Helper()
	s := &jsapiServer{tokenExp: tokenExp, ticketExp: ticketExp}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/token":
			s.tokenCalls.Add(1)
			q := r.URL.Query()
			if q.Get("grant_type") != "client_credential" || q.Get("appid") != "wx-app" || q.Get("secret") != "wx-secret" {
				t.Errorf("token 参数异常: %v", q)
			}
			if s.tokenErr != "" {
				writeJSON(t, w, map[string]any{"errcode": 40013, "errmsg": s.tokenErr})
				return
			}
			n := s.tokenSeq.Add(1)
			writeJSON(t, w, map[string]any{
				"access_token": "access-token-" + string(rune('0'+n)),
				"expires_in":   s.tokenExp,
			})
		case "/cgi-bin/ticket/getticket":
			s.ticketCalls.Add(1)
			q := r.URL.Query()
			if q.Get("type") != "jsapi" || !strings.HasPrefix(q.Get("access_token"), "access-token-") {
				t.Errorf("ticket 参数异常: %v", q)
			}
			if s.ticketErr != "" {
				writeJSON(t, w, map[string]any{"errcode": 48001, "errmsg": s.ticketErr})
				return
			}
			if s.failTicket.Load() > 0 {
				s.failTicket.Add(-1)
				writeJSON(t, w, map[string]any{"errcode": 40001, "errmsg": "invalid credential"})
				return
			}
			s.mu.Lock()
			s.ticketSeq.Add(1)
			n := s.ticketSeq.Load()
			// 等待令牌刷新后 ticket 序号变化用于校验重试
			s.mu.Unlock()
			writeJSON(t, w, map[string]any{
				"ticket":     "ticket-" + string(rune('0'+n)),
				"expires_in": s.ticketExp,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *jsapiServer) provider(clock *testClock) *Provider {
	return NewProvider(Config{
		AppID:      "wx-app",
		Secret:     "wx-secret",
		APIBaseURL: s.server.URL,
		HTTPClient: s.server.Client(),
		Now:        clock.Now,
	})
}

func TestSignJSAPI_CacheAndRefresh(t *testing.T) {
	clock := newTestClock(time.Unix(1700000000, 0).UTC())
	srv := newJSAPIServer(t, 7200, 7200)
	p := srv.provider(clock)
	ctx := context.Background()

	first, err := p.SignJSAPI(ctx, "https://h5.example.com/page?a=1#section")
	if err != nil {
		t.Fatalf("首次签名失败: %v", err)
	}
	if first.AppID != "wx-app" || first.Timestamp != clock.Now().Unix() || first.NonceStr == "" {
		t.Fatalf("签名参数异常: %+v", first)
	}
	want := ComputeJSAPISignature("ticket-1", first.NonceStr, first.Timestamp, "https://h5.example.com/page?a=1")
	if first.Signature != want {
		t.Fatalf("签名不一致: got=%s want=%s", first.Signature, want)
	}
	if srv.tokenCalls.Load() != 1 || srv.ticketCalls.Load() != 1 {
		t.Fatalf("首次应获取 token/ticket 各一次: token=%d ticket=%d", srv.tokenCalls.Load(), srv.ticketCalls.Load())
	}

	// 缓存期内不重复请求（提前 5 分钟刷新，即 115 分钟有效）
	clock.Advance(114*time.Minute + 59*time.Second)
	second, err := p.SignJSAPI(ctx, "https://h5.example.com/page?a=1")
	if err != nil {
		t.Fatalf("缓存期签名失败: %v", err)
	}
	if second.Timestamp != clock.Now().Unix() {
		t.Fatalf("签名时间戳应为当前时间: %d", second.Timestamp)
	}
	if srv.tokenCalls.Load() != 1 || srv.ticketCalls.Load() != 1 {
		t.Fatalf("缓存期内不应刷新: token=%d ticket=%d", srv.tokenCalls.Load(), srv.ticketCalls.Load())
	}

	// 到达提前刷新点：token 与 ticket 重新获取
	clock.Advance(time.Second)
	third, err := p.SignJSAPI(ctx, "https://h5.example.com/page?a=1")
	if err != nil {
		t.Fatalf("刷新后签名失败: %v", err)
	}
	if srv.tokenCalls.Load() != 2 || srv.ticketCalls.Load() != 2 {
		t.Fatalf("到期前应刷新: token=%d ticket=%d", srv.tokenCalls.Load(), srv.ticketCalls.Load())
	}
	want3 := ComputeJSAPISignature("ticket-2", third.NonceStr, third.Timestamp, "https://h5.example.com/page?a=1")
	if third.Signature != want3 {
		t.Fatalf("刷新后签名不一致: got=%s want=%s", third.Signature, want3)
	}
}

func TestSignJSAPI_TicketExpiresIndependently(t *testing.T) {
	clock := newTestClock(time.Unix(1700000000, 0).UTC())
	// ticket 10 分钟有效，提前 5 分钟刷新 -> 缓存 5 分钟；token 7200 秒
	srv := newJSAPIServer(t, 7200, 600)
	p := srv.provider(clock)
	ctx := context.Background()

	if _, err := p.SignJSAPI(ctx, "https://h5.example.com/p"); err != nil {
		t.Fatalf("首次签名失败: %v", err)
	}
	clock.Advance(4*time.Minute + 59*time.Second)
	if _, err := p.SignJSAPI(ctx, "https://h5.example.com/p"); err != nil {
		t.Fatalf("缓存期签名失败: %v", err)
	}
	if srv.tokenCalls.Load() != 1 || srv.ticketCalls.Load() != 1 {
		t.Fatalf("ticket 缓存期内不应刷新: token=%d ticket=%d", srv.tokenCalls.Load(), srv.ticketCalls.Load())
	}
	clock.Advance(2 * time.Second)
	if _, err := p.SignJSAPI(ctx, "https://h5.example.com/p"); err != nil {
		t.Fatalf("ticket 刷新后签名失败: %v", err)
	}
	if srv.tokenCalls.Load() != 1 || srv.ticketCalls.Load() != 2 {
		t.Fatalf("应仅刷新 ticket，不重复获取 token: token=%d ticket=%d", srv.tokenCalls.Load(), srv.ticketCalls.Load())
	}
}

func TestSignJSAPI_AccessTokenInvalidRetryOnce(t *testing.T) {
	clock := newTestClock(time.Unix(1700000000, 0).UTC())
	srv := newJSAPIServer(t, 7200, 7200)
	srv.failTicket.Store(1)
	p := srv.provider(clock)
	ctx := context.Background()

	cfg, err := p.SignJSAPI(ctx, "https://h5.example.com/p")
	if err != nil {
		t.Fatalf("token 失效后重试应成功: %v", err)
	}
	if srv.tokenCalls.Load() != 2 || srv.ticketCalls.Load() != 2 {
		t.Fatalf("应强制刷新 token 并重试 ticket 一次: token=%d ticket=%d", srv.tokenCalls.Load(), srv.ticketCalls.Load())
	}
	want := ComputeJSAPISignature("ticket-1", cfg.NonceStr, cfg.Timestamp, "https://h5.example.com/p")
	if cfg.Signature != want {
		t.Fatalf("重试后签名不一致: got=%s want=%s", cfg.Signature, want)
	}

	// 连续两次 token 失效：只重试一次后失败
	srv2 := newJSAPIServer(t, 7200, 7200)
	srv2.failTicket.Store(2)
	p2 := srv2.provider(clock)
	_, err = p2.SignJSAPI(ctx, "https://h5.example.com/p")
	requireReason(t, err, biz.ErrAPIError)
	if srv2.tokenCalls.Load() != 2 || srv2.ticketCalls.Load() != 2 {
		t.Fatalf("重试次数异常: token=%d ticket=%d", srv2.tokenCalls.Load(), srv2.ticketCalls.Load())
	}
}

func TestSignJSAPI_Errors(t *testing.T) {
	ctx := context.Background()
	clock := newTestClock(time.Unix(1700000000, 0).UTC())

	// token 获取失败
	srv := newJSAPIServer(t, 7200, 7200)
	srv.tokenErr = "invalid appid"
	p := srv.provider(clock)
	_, err := p.SignJSAPI(ctx, "https://h5.example.com/p")
	requireReason(t, err, biz.ErrAPIError)

	// ticket 返回其他错误码
	srv2 := newJSAPIServer(t, 7200, 7200)
	srv2.ticketErr = "api unauthorized"
	p2 := srv2.provider(clock)
	_, err = p2.SignJSAPI(ctx, "https://h5.example.com/p")
	requireReason(t, err, biz.ErrAPIError)

	// 空 URL 直接拒绝
	_, err = p2.SignJSAPI(ctx, "   ")
	requireReason(t, err, biz.ErrInvalidURL)
}

func TestSignJSAPI_ConcurrentCache(t *testing.T) {
	clock := newTestClock(time.Unix(1700000000, 0).UTC())
	srv := newJSAPIServer(t, 7200, 7200)
	p := srv.provider(clock)
	ctx := context.Background()

	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			cfg, err := p.SignJSAPI(ctx, "https://h5.example.com/p#frag")
			if err != nil {
				errs <- err
				return
			}
			want := ComputeJSAPISignature("ticket-1", cfg.NonceStr, cfg.Timestamp, "https://h5.example.com/p")
			if cfg.Signature != want {
				errs <- errors.New("签名不一致")
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("并发签名失败: %v", err)
	}
	if srv.tokenCalls.Load() != 1 || srv.ticketCalls.Load() != 1 {
		t.Fatalf("并发场景应只请求一次 token/ticket: token=%d ticket=%d", srv.tokenCalls.Load(), srv.ticketCalls.Load())
	}
}

func TestProvider_States(t *testing.T) {
	p := NewProvider(Config{AppID: "wx-app", Mock: true})
	state, err := p.CreateState()
	if err != nil || state == "" {
		t.Fatalf("创建 state 失败: %q err=%v", state, err)
	}
	if !p.ConsumeState(state) {
		t.Fatal("首次消费应成功")
	}
	if p.ConsumeState(state) {
		t.Fatal("重复消费应失败")
	}
}
