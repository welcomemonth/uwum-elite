// Package wechatofficial 实现微信公众号网页授权与 JS-SDK Provider。
package wechatofficial

import (
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	biz "github.com/welcomemonth/uwum-elite/internal/biz/wechatofficial"
)

const (
	// DefaultMockAppID 是 mock 模式下未配置 AppID 时使用的公众号 AppID。
	DefaultMockAppID = "mock-official-appid"
	// DefaultMockTicket 是 mock 模式下 JS-SDK 签名使用的固定 ticket。
	DefaultMockTicket = "mock-jsapi-ticket"

	defaultAPIBaseURL      = "https://api.weixin.qq.com"
	defaultAuthorizeURL    = "https://open.weixin.qq.com/connect/oauth2/authorize"
	defaultHTTPTimeout     = 5 * time.Second
	defaultTicketExpiresIn = 7200
)

// 微信 access_token 失效/过期错误码，遇到时强制刷新后重试一次。
var errTokenExpired = errors.New("wechat access token invalid or expired")

// Config 描述公众号 Provider 的构造参数，便于测试注入时钟与 HTTP 客户端。
type Config struct {
	AppID          string
	Secret         string
	RedirectDomain string
	Mock           bool
	APIBaseURL     string
	AuthorizeURL   string
	HTTPClient     *http.Client
	Now            func() time.Time
	StateTTL       time.Duration
	RefreshAhead   time.Duration
	MockTicket     string
	MockAppID      string
	NonceGenerator func() string
}

// ConfigFromEnv 从环境变量读取公众号配置：
//   - WECHAT_OFFICIAL_APPID / WECHAT_OFFICIAL_SECRET：公众号凭据
//   - WECHAT_OFFICIAL_REDIRECT_DOMAIN：可选回调域名，用于补全相对回调路径
//   - WECHAT_OAUTH_MOCK=1 或（APP_ENV=dev 且未配置 AppID）：启用 mock 模式
func ConfigFromEnv() Config {
	appID := strings.TrimSpace(os.Getenv("WECHAT_OFFICIAL_APPID"))
	secret := strings.TrimSpace(os.Getenv("WECHAT_OFFICIAL_SECRET"))
	mock := os.Getenv("WECHAT_OAUTH_MOCK") == "1" ||
		(os.Getenv("APP_ENV") == "dev" && appID == "")
	return Config{
		AppID:          appID,
		Secret:         secret,
		RedirectDomain: strings.TrimSpace(os.Getenv("WECHAT_OFFICIAL_REDIRECT_DOMAIN")),
		Mock:           mock,
	}
}

// NewFromEnv 按环境变量创建 Provider，返回接口类型以保持依赖倒置。
func NewFromEnv() biz.Provider {
	return NewProvider(ConfigFromEnv())
}

// Provider 实现 biz.Provider。
type Provider struct {
	appID          string
	secret         string
	redirectDomain string
	mock           bool
	apiBaseURL     string
	authorizeURL   string
	client         *http.Client
	now            func() time.Time
	refreshAhead   time.Duration
	mockTicket     string
	nonceGenerator func() string
	states         *biz.StateStore

	mu                   sync.Mutex
	used                 map[string]struct{}
	accessToken          string
	accessTokenExpiresAt time.Time
	ticket               string
	ticketExpiresAt      time.Time
}

// NewProvider 创建公众号 Provider。
func NewProvider(cfg Config) *Provider {
	mock := cfg.Mock
	appID := strings.TrimSpace(cfg.AppID)
	if mock && appID == "" {
		appID = strings.TrimSpace(cfg.MockAppID)
		if appID == "" {
			appID = DefaultMockAppID
		}
	}
	apiBaseURL := strings.TrimSpace(cfg.APIBaseURL)
	if apiBaseURL == "" {
		apiBaseURL = defaultAPIBaseURL
	}
	authorizeURL := strings.TrimSpace(cfg.AuthorizeURL)
	if authorizeURL == "" {
		authorizeURL = defaultAuthorizeURL
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	refreshAhead := cfg.RefreshAhead
	if refreshAhead <= 0 {
		refreshAhead = biz.DefaultRefreshAhead
	}
	mockTicket := strings.TrimSpace(cfg.MockTicket)
	if mockTicket == "" {
		mockTicket = DefaultMockTicket
	}
	return &Provider{
		appID:          appID,
		secret:         strings.TrimSpace(cfg.Secret),
		redirectDomain: strings.TrimSpace(cfg.RedirectDomain),
		mock:           mock,
		apiBaseURL:     strings.TrimRight(apiBaseURL, "/"),
		authorizeURL:   authorizeURL,
		client:         httpClient,
		now:            now,
		refreshAhead:   refreshAhead,
		mockTicket:     mockTicket,
		nonceGenerator: cfg.NonceGenerator,
		states:         biz.NewStateStore(cfg.StateTTL, now),
		used:           make(map[string]struct{}),
	}
}

// AppID 返回当前公众号 AppID。
func (p *Provider) AppID() string {
	return p.appID
}

// BuildAuthorizeURL 生成 snsapi_userinfo 网页授权跳转地址。
// 当 redirectURI 为相对路径且配置了 RedirectDomain 时，自动补全为绝对地址。
func (p *Provider) BuildAuthorizeURL(redirectURI, state string) string {
	q := url.Values{}
	q.Set("appid", p.appID)
	q.Set("redirect_uri", p.resolveRedirectURI(redirectURI))
	q.Set("response_type", "code")
	q.Set("scope", biz.ScopeUserInfo)
	q.Set("state", state)
	return p.authorizeURL + "?" + q.Encode() + "#wechat_redirect"
}

// resolveRedirectURI 将相对回调路径补全为配置域名下的 HTTPS 地址。
func (p *Provider) resolveRedirectURI(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || p.redirectDomain == "" {
		return raw
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	domain := p.redirectDomain
	if !strings.HasPrefix(domain, "http://") && !strings.HasPrefix(domain, "https://") {
		domain = "https://" + domain
	}
	return strings.TrimRight(domain, "/") + raw
}

// CreateState 生成一次性、带有效期的授权 state。
func (p *Provider) CreateState() (string, error) {
	return p.states.Create()
}

// ConsumeState 校验并消费授权 state。
func (p *Provider) ConsumeState(state string) bool {
	return p.states.Consume(strings.TrimSpace(state))
}

// markUsed 原子标记一次性 code；已使用返回 false。
func (p *Provider) markUsed(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.used[key]; ok {
		return false
	}
	p.used[key] = struct{}{}
	return true
}

// ExchangeCode 用网页授权 code 换取 openid/unionid/昵称/头像。
// 真实模式下先调 sns/oauth2/access_token，再调 sns/userinfo；
// userinfo 失败不阻断授权，仅记录警告日志（与系统 API 约定一致）。
func (p *Provider) ExchangeCode(ctx context.Context, code string) (*biz.Profile, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, biz.ErrCodeInvalid
	}
	if p.mock {
		return p.mockExchangeCode(code)
	}
	if p.appID == "" || p.secret == "" {
		return nil, biz.ErrNotConfigured
	}
	tokenResp, err := p.fetchOAuthToken(ctx, code)
	if err != nil {
		return nil, err
	}
	profile := &biz.Profile{
		AppID:   p.appID,
		OpenID:  strings.TrimSpace(tokenResp.OpenID),
		UnionID: strings.TrimSpace(tokenResp.UnionID),
	}
	info, err := p.fetchUserInfo(ctx, tokenResp.AccessToken, profile.OpenID)
	if err != nil {
		slog.WarnContext(ctx, "wechat.official.userinfo_failed", "appid", p.appID, "error", err)
		return profile, nil
	}
	if info.OpenID != "" && profile.OpenID == "" {
		profile.OpenID = info.OpenID
	}
	if profile.UnionID == "" && info.UnionID != "" {
		profile.UnionID = strings.TrimSpace(info.UnionID)
	}
	profile.Nickname = strings.TrimSpace(info.Nickname)
	profile.AvatarURL = strings.TrimSpace(info.HeadImgURL)
	return profile, nil
}

// oauthTokenResponse 是 sns/oauth2/access_token 响应。
type oauthTokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
	OpenID      string `json:"openid"`
	UnionID     string `json:"unionid"`
	ErrCode     int    `json:"errcode"`
	ErrMsg      string `json:"errmsg"`
}

// fetchOAuthToken 调用微信网页授权 access_token 接口。
func (p *Provider) fetchOAuthToken(ctx context.Context, code string) (*oauthTokenResponse, error) {
	q := url.Values{}
	q.Set("appid", p.appID)
	q.Set("secret", p.secret)
	q.Set("code", code)
	q.Set("grant_type", "authorization_code")
	endpoint := p.apiBaseURL + "/sns/oauth2/access_token?" + q.Encode()
	var payload oauthTokenResponse
	if err := p.getJSON(ctx, endpoint, "sns/oauth2/access_token", &payload); err != nil {
		return nil, err
	}
	if payload.ErrCode != 0 {
		// 40029: 无效 code；40163: code 已被使用；41008: 缺少 code。
		if payload.ErrCode == 40029 || payload.ErrCode == 40163 || payload.ErrCode == 41008 {
			return nil, biz.ErrCodeInvalid
		}
		return nil, wechatAPIError("sns/oauth2/access_token", fmt.Errorf("errcode=%d errmsg=%s", payload.ErrCode, payload.ErrMsg))
	}
	if strings.TrimSpace(payload.OpenID) == "" || strings.TrimSpace(payload.AccessToken) == "" {
		return nil, wechatAPIError("sns/oauth2/access_token", errors.New("响应缺少 openid 或 access_token"))
	}
	return &payload, nil
}

// userInfoResponse 是 sns/userinfo 响应。
type userInfoResponse struct {
	OpenID     string `json:"openid"`
	UnionID    string `json:"unionid"`
	Nickname   string `json:"nickname"`
	HeadImgURL string `json:"headimgurl"`
	ErrCode    int    `json:"errcode"`
	ErrMsg     string `json:"errmsg"`
}

// fetchUserInfo 调用微信用户信息接口获取昵称与头像。
func (p *Provider) fetchUserInfo(ctx context.Context, accessToken, openid string) (*userInfoResponse, error) {
	q := url.Values{}
	q.Set("access_token", accessToken)
	q.Set("openid", openid)
	q.Set("lang", "zh_CN")
	endpoint := p.apiBaseURL + "/sns/userinfo?" + q.Encode()
	var payload userInfoResponse
	if err := p.getJSON(ctx, endpoint, "sns/userinfo", &payload); err != nil {
		return nil, err
	}
	if payload.ErrCode != 0 {
		return nil, wechatAPIError("sns/userinfo", fmt.Errorf("errcode=%d errmsg=%s", payload.ErrCode, payload.ErrMsg))
	}
	return &payload, nil
}

// mockExchangeCode 解析 mock code：mock:<openid>:<unionid>[:<nonce>]，一次性使用。
func (p *Provider) mockExchangeCode(code string) (*biz.Profile, error) {
	if !strings.HasPrefix(code, "mock:") {
		return nil, biz.ErrCodeInvalid
	}
	parts := strings.Split(strings.TrimPrefix(code, "mock:"), ":")
	if len(parts) < 2 || strings.TrimSpace(parts[0]) == "" {
		return nil, biz.ErrCodeInvalid
	}
	if !p.markUsed("official-code:" + code) {
		return nil, biz.ErrCodeInvalid
	}
	openid := strings.TrimSpace(parts[0])
	unionid := strings.TrimSpace(parts[1])
	return &biz.Profile{
		AppID:     p.appID,
		OpenID:    openid,
		UnionID:   unionid,
		Nickname:  "mock-" + openid,
		AvatarURL: "https://mock.local/avatar/" + url.PathEscape(openid) + ".png",
	}, nil
}

// getJSON 发起 GET 请求并解析 JSON 响应，非 200 或解析失败统一映射为微信接口错误。
func (p *Provider) getJSON(ctx context.Context, endpoint, action string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return wechatAPIError(action, err)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return wechatAPIError(action, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return wechatAPIError(action, fmt.Errorf("http status %d", resp.StatusCode))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
		return wechatAPIError(action, err)
	}
	return nil
}

// wechatAPIError 构造保留 ErrAPIError 错误码与原因的接口错误。
func wechatAPIError(action string, cause error) error {
	return biz.ErrAPIError.WithCause(fmt.Errorf("%s: %w", action, cause))
}

// ComputeJSAPISignature 按微信 JS-SDK 规则计算 SHA1 签名。
// 规则：jsapi_ticket、noncestr、timestamp、url 按字典序拼接，
// 其中 url 必须去掉 # 及之后的片段。
func ComputeJSAPISignature(ticket, nonceStr string, timestamp int64, rawURL string) string {
	if idx := strings.Index(rawURL, "#"); idx >= 0 {
		rawURL = rawURL[:idx]
	}
	plain := fmt.Sprintf("jsapi_ticket=%s&noncestr=%s&timestamp=%d&url=%s",
		ticket, nonceStr, timestamp, rawURL)
	sum := sha1.Sum([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// SignJSAPI 返回指定页面 URL 的 JS-SDK 签名参数。
func (p *Provider) SignJSAPI(ctx context.Context, rawURL string) (*biz.JSAPIConfig, error) {
	rawURL = strings.TrimSpace(rawURL)
	if idx := strings.Index(rawURL, "#"); idx >= 0 {
		rawURL = rawURL[:idx]
	}
	if rawURL == "" {
		return nil, biz.ErrInvalidURL
	}
	if p.mock {
		return p.signWithTicket(rawURL, p.mockTicket), nil
	}
	if p.appID == "" || p.secret == "" {
		return nil, biz.ErrNotConfigured
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	ticket, err := p.jsapiTicketLocked(ctx)
	if err != nil {
		return nil, err
	}
	return p.signWithTicket(rawURL, ticket), nil
}

// signWithTicket 生成时间戳、随机串并计算签名。
func (p *Provider) signWithTicket(rawURL, ticket string) *biz.JSAPIConfig {
	now := p.now()
	nonce := p.generateNonce()
	timestamp := now.Unix()
	return &biz.JSAPIConfig{
		AppID:     p.appID,
		Timestamp: timestamp,
		NonceStr:  nonce,
		Signature: ComputeJSAPISignature(ticket, nonce, timestamp, rawURL),
	}
}

// generateNonce 生成 32 位 hex 随机串，可通过 NonceGenerator 注入测试值。
func (p *Provider) generateNonce() string {
	if p.nonceGenerator != nil {
		return p.nonceGenerator()
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return fmt.Sprintf("%d", p.now().UnixNano())
	}
	return hex.EncodeToString(raw)
}

// getAccessTokenLocked 获取公众号接口调用凭证，带缓存与提前刷新；调用方需持有 p.mu。
func (p *Provider) getAccessTokenLocked(ctx context.Context, force bool) (string, error) {
	now := p.now()
	if !force && p.accessToken != "" && now.Before(p.accessTokenExpiresAt) {
		return p.accessToken, nil
	}
	token, expiresIn, err := p.fetchAccessToken(ctx)
	if err != nil {
		return "", err
	}
	p.accessToken = token
	p.accessTokenExpiresAt = cacheExpiry(now, expiresIn, p.refreshAhead)
	return token, nil
}

// accessTokenResponse 是 cgi-bin/token 响应。
type accessTokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
	ErrCode     int    `json:"errcode"`
	ErrMsg      string `json:"errmsg"`
}

// fetchAccessToken 调用 cgi-bin/token 获取公众号 access_token。
func (p *Provider) fetchAccessToken(ctx context.Context) (string, int, error) {
	q := url.Values{}
	q.Set("grant_type", "client_credential")
	q.Set("appid", p.appID)
	q.Set("secret", p.secret)
	endpoint := p.apiBaseURL + "/cgi-bin/token?" + q.Encode()
	var payload accessTokenResponse
	if err := p.getJSON(ctx, endpoint, "cgi-bin/token", &payload); err != nil {
		return "", 0, err
	}
	if payload.ErrCode != 0 {
		return "", 0, wechatAPIError("cgi-bin/token", fmt.Errorf("errcode=%d errmsg=%s", payload.ErrCode, payload.ErrMsg))
	}
	token := strings.TrimSpace(payload.AccessToken)
	if token == "" {
		return "", 0, wechatAPIError("cgi-bin/token", errors.New("响应缺少 access_token"))
	}
	expiresIn := payload.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = defaultTicketExpiresIn
	}
	return token, expiresIn, nil
}

// ticketResponse 是 cgi-bin/ticket/getticket 响应。
type ticketResponse struct {
	Ticket    string `json:"ticket"`
	ExpiresIn int    `json:"expires_in"`
	ErrCode   int    `json:"errcode"`
	ErrMsg    string `json:"errmsg"`
}

// fetchTicket 调用 cgi-bin/ticket/getticket 获取 jsapi_ticket。
func (p *Provider) fetchTicket(ctx context.Context, accessToken string) (string, int, error) {
	q := url.Values{}
	q.Set("access_token", accessToken)
	q.Set("type", "jsapi")
	endpoint := p.apiBaseURL + "/cgi-bin/ticket/getticket?" + q.Encode()
	var payload ticketResponse
	if err := p.getJSON(ctx, endpoint, "cgi-bin/ticket/getticket", &payload); err != nil {
		return "", 0, err
	}
	if payload.ErrCode != 0 {
		if payload.ErrCode == 40001 || payload.ErrCode == 40014 || payload.ErrCode == 42001 {
			return "", 0, fmt.Errorf("%w: errcode=%d errmsg=%s", errTokenExpired, payload.ErrCode, payload.ErrMsg)
		}
		return "", 0, wechatAPIError("cgi-bin/ticket/getticket", fmt.Errorf("errcode=%d errmsg=%s", payload.ErrCode, payload.ErrMsg))
	}
	ticket := strings.TrimSpace(payload.Ticket)
	if ticket == "" {
		return "", 0, wechatAPIError("cgi-bin/ticket/getticket", errors.New("响应缺少 ticket"))
	}
	expiresIn := payload.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = defaultTicketExpiresIn
	}
	return ticket, expiresIn, nil
}

// jsapiTicketLocked 获取 jsapi_ticket（带缓存）；access_token 失效时强制刷新并重试一次。
// 调用方需持有 p.mu。
func (p *Provider) jsapiTicketLocked(ctx context.Context) (string, error) {
	now := p.now()
	if p.ticket != "" && now.Before(p.ticketExpiresAt) {
		return p.ticket, nil
	}
	token, err := p.getAccessTokenLocked(ctx, false)
	if err != nil {
		return "", err
	}
	ticket, expiresIn, err := p.fetchTicket(ctx, token)
	if err != nil && errors.Is(err, errTokenExpired) {
		// 凭证失效：清空后强制刷新一次。
		p.accessToken = ""
		p.accessTokenExpiresAt = time.Time{}
		token, tokenErr := p.getAccessTokenLocked(ctx, true)
		if tokenErr != nil {
			return "", tokenErr
		}
		ticket, expiresIn, err = p.fetchTicket(ctx, token)
		if err != nil && errors.Is(err, errTokenExpired) {
			return "", wechatAPIError("cgi-bin/ticket/getticket", err)
		}
	}
	if err != nil {
		return "", err
	}
	p.ticket = ticket
	p.ticketExpiresAt = cacheExpiry(now, expiresIn, p.refreshAhead)
	return ticket, nil
}

// cacheExpiry 计算缓存失效时间；提前 refreshAhead 刷新，极短有效期按一半缓存。
func cacheExpiry(now time.Time, expiresIn int, refreshAhead time.Duration) time.Time {
	duration := time.Duration(expiresIn) * time.Second
	ttl := duration - refreshAhead
	if ttl <= 0 {
		ttl = duration / 2
	}
	if ttl <= 0 {
		return now
	}
	return now.Add(ttl)
}
