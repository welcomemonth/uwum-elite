package data

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	"github.com/welcomemonth/uwum-elite/internal/conf"
)

const (
	defaultMockAppID        = "mock-miniapp-appid"
	wechatAPIBaseURL        = "https://api.weixin.qq.com"
	wechatTokenRefreshAhead = 5 * time.Minute
)

var phonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// wechatProvider 实现 userbiz.WechatProvider。
// WECHAT_AUTH_MOCK=1（或 APP_ENV=dev 且未配置 AppID）时启用本地 mock：
//   - code 格式：mock:<openid>:<unionid>[:<nonce>]（unionid 可为空）
//   - phone_code 格式：mock:<11 位手机号>
//   - code 与 phone_code 均一次性使用
type wechatProvider struct {
	appID   string
	secret  string
	mock    bool
	client  *http.Client
	baseURL string
	now     func() time.Time

	mu   sync.Mutex
	used map[string]struct{}

	// access_token 缓存：避免每次绑定手机号都重新获取导致配额耗尽或旧 token 被覆盖。
	tokenMu              sync.Mutex
	accessToken          string
	accessTokenExpiresAt time.Time
}

// NewWechatProvider 创建微信接口适配器：
// AppID/AppSecret 来自 .env 的 WECHAT_APPID / WECHAT_SECRET，auth_mock 来自 config.yaml 的 wechat_miniapp。
func NewWechatProvider(miniapp *conf.WechatMiniapp, app *conf.App) userbiz.WechatProvider {
	appID := wechatMiniappAppID()
	secret := wechatMiniappSecret()
	var mockPtr *bool
	if miniapp != nil {
		mockPtr = miniapp.AuthMock
	}
	mock := pickBool(mockPtr, "WECHAT_AUTH_MOCK")
	if mockPtr == nil && !mock && appEnvOf(app) == "dev" && appID == "" {
		mock = true
	}
	if mock && appID == "" {
		appID = defaultMockAppID
	}
	if !mock && (appID == "" || secret == "") {
		slog.Warn("wechat.miniapp_credentials_missing",
			slog.String("event", "wechat.miniapp_credentials_missing"),
			slog.String("hint", "请在 .env 配置 WECHAT_APPID 与 WECHAT_SECRET"),
		)
	}
	return &wechatProvider{
		appID:   appID,
		secret:  secret,
		mock:    mock,
		client:  &http.Client{Timeout: 5 * time.Second},
		baseURL: wechatAPIBaseURL,
		now:     time.Now,
		used:    make(map[string]struct{}),
	}
}

func (p *wechatProvider) apiBaseURL() string {
	if strings.TrimSpace(p.baseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(p.baseURL), "/")
	}
	return wechatAPIBaseURL
}

func (p *wechatProvider) nowTime() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

// markUsed 原子标记一次性 code；已使用返回 false。
func (p *wechatProvider) markUsed(key string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.used[key]; ok {
		return false
	}
	p.used[key] = struct{}{}
	return true
}

// Code2Session 用 code 换取微信会话信息。
func (p *wechatProvider) Code2Session(ctx context.Context, code string) (*userbiz.WechatSession, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, userbiz.ErrWechatCodeInvalid
	}
	if p.mock {
		return p.mockCode2Session(code)
	}
	if p.appID == "" || p.secret == "" {
		return nil, fmt.Errorf("wechat miniapp credentials not configured")
	}
	q := url.Values{}
	q.Set("appid", p.appID)
	q.Set("secret", p.secret)
	q.Set("js_code", code)
	q.Set("grant_type", "authorization_code")
	endpoint := wechatAPIBaseURL + "/sns/jscode2session?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var payload struct {
		OpenID     string `json:"openid"`
		UnionID    string `json:"unionid"`
		SessionKey string `json:"session_key"`
		ErrCode    int    `json:"errcode"`
		ErrMsg     string `json:"errmsg"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	if payload.ErrCode != 0 {
		// 40029: 无效 code；40163: code 已被使用
		if payload.ErrCode == 40029 || payload.ErrCode == 40163 {
			return nil, userbiz.ErrWechatCodeInvalid
		}
		return nil, fmt.Errorf("wechat code2session error %d: %s", payload.ErrCode, payload.ErrMsg)
	}
	if payload.OpenID == "" {
		return nil, userbiz.ErrWechatCodeInvalid
	}
	return &userbiz.WechatSession{
		AppID:      p.appID,
		OpenID:     payload.OpenID,
		UnionID:    payload.UnionID,
		SessionKey: payload.SessionKey,
	}, nil
}

// mockCode2Session 解析 mock code：mock:<openid>:<unionid>[:<nonce>]。
func (p *wechatProvider) mockCode2Session(code string) (*userbiz.WechatSession, error) {
	if !strings.HasPrefix(code, "mock:") {
		return nil, userbiz.ErrWechatCodeInvalid
	}
	parts := strings.Split(strings.TrimPrefix(code, "mock:"), ":")
	if len(parts) < 2 || strings.TrimSpace(parts[0]) == "" {
		return nil, userbiz.ErrWechatCodeInvalid
	}
	if !p.markUsed("code:" + code) {
		return nil, userbiz.ErrWechatCodeInvalid
	}
	return &userbiz.WechatSession{
		AppID:   p.appID,
		OpenID:  strings.TrimSpace(parts[0]),
		UnionID: strings.TrimSpace(parts[1]),
	}, nil
}

// GetPhoneNumber 用手机号授权 code 换取明文手机号。
func (p *wechatProvider) GetPhoneNumber(ctx context.Context, phoneCode string) (string, error) {
	phoneCode = strings.TrimSpace(phoneCode)
	if phoneCode == "" {
		return "", userbiz.ErrWechatCodeInvalid
	}
	if p.mock {
		return p.mockGetPhoneNumber(phoneCode)
	}
	if p.appID == "" || p.secret == "" {
		return "", fmt.Errorf("wechat miniapp credentials not configured (WECHAT_APPID/WECHAT_SECRET)")
	}
	accessToken, err := p.fetchAccessToken(ctx, false)
	if err != nil {
		slog.WarnContext(ctx, "wechat.phone_access_token_failed",
			slog.String("event", "wechat.phone_access_token_failed"),
			slog.String("error", err.Error()),
		)
		return "", err
	}
	phone, errcode, errmsg, err := p.requestPhoneNumber(ctx, accessToken, phoneCode)
	// 微信 access_token 失效时强制刷新并重试一次。
	if err != nil && isWechatTokenInvalid(errcode) {
		accessToken, err = p.fetchAccessToken(ctx, true)
		if err != nil {
			slog.WarnContext(ctx, "wechat.phone_access_token_refresh_failed",
				slog.String("event", "wechat.phone_access_token_refresh_failed"),
				slog.String("error", err.Error()),
			)
			return "", err
		}
		phone, errcode, errmsg, err = p.requestPhoneNumber(ctx, accessToken, phoneCode)
	}
	if err != nil {
		slog.WarnContext(ctx, "wechat.phone_request_failed",
			slog.String("event", "wechat.phone_request_failed"),
			slog.Int("errcode", errcode),
			slog.String("errmsg", errmsg),
			slog.String("error", err.Error()),
		)
		return "", err
	}
	return phone, nil
}

func isWechatTokenInvalid(errcode int) bool {
	switch errcode {
	case 40001, 40014, 42001:
		return true
	default:
		return false
	}
}

// requestPhoneNumber 调用微信手机号接口并解析结果。
// 返回值中的 errcode/errmsg 供调用方判断是否需要刷新 access_token。
func (p *wechatProvider) requestPhoneNumber(ctx context.Context, accessToken, phoneCode string) (string, int, string, error) {
	body, err := json.Marshal(map[string]string{"code": phoneCode})
	if err != nil {
		return "", 0, "", err
	}
	endpoint := p.apiBaseURL() + "/wxa/business/getuserphonenumber?access_token=" + url.QueryEscape(accessToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", 0, "", err
	}
	defer resp.Body.Close()
	var payload struct {
		ErrCode   int    `json:"errcode"`
		ErrMsg    string `json:"errmsg"`
		PhoneInfo struct {
			// 微信手机号接口返回的是驼峰字段 phoneNumber / purePhoneNumber
			PhoneNumber     string `json:"phoneNumber"`
			PurePhoneNumber string `json:"purePhoneNumber"`
		} `json:"phone_info"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", 0, "", fmt.Errorf("wechat phone response decode error (http %d): %w", resp.StatusCode, err)
	}
	if payload.ErrCode != 0 {
		if payload.ErrCode == 40029 || payload.ErrCode == 40163 {
			return "", payload.ErrCode, payload.ErrMsg, userbiz.ErrWechatCodeInvalid
		}
		return "", payload.ErrCode, payload.ErrMsg,
			fmt.Errorf("wechat phone error %d: %s", payload.ErrCode, payload.ErrMsg)
	}
	phone := payload.PhoneInfo.PurePhoneNumber
	if phone == "" {
		phone = payload.PhoneInfo.PhoneNumber
	}
	if phone == "" {
		return "", 0, "", fmt.Errorf("wechat phone response empty")
	}
	return phone, 0, "", nil
}

// fetchAccessToken 获取小程序接口调用凭证，进程内缓存并在过期前 5 分钟自动刷新。
// forceRefresh=true 时忽略缓存强制重新获取（用于 40001/42001 等失效重试）。
func (p *wechatProvider) fetchAccessToken(ctx context.Context, forceRefresh bool) (string, error) {
	p.tokenMu.Lock()
	defer p.tokenMu.Unlock()

	now := p.nowTime()
	if !forceRefresh && p.accessToken != "" && now.Before(p.accessTokenExpiresAt.Add(-wechatTokenRefreshAhead)) {
		return p.accessToken, nil
	}

	q := url.Values{}
	q.Set("grant_type", "client_credential")
	q.Set("appid", p.appID)
	q.Set("secret", p.secret)
	endpoint := p.apiBaseURL() + "/cgi-bin/token?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var payload struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int64  `json:"expires_in"`
		ErrCode     int    `json:"errcode"`
		ErrMsg      string `json:"errmsg"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", fmt.Errorf("wechat access token response decode error (http %d): %w", resp.StatusCode, err)
	}
	if payload.ErrCode != 0 || payload.AccessToken == "" {
		return "", fmt.Errorf("wechat access token error %d: %s", payload.ErrCode, payload.ErrMsg)
	}
	expiresIn := payload.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 7200
	}
	p.accessToken = payload.AccessToken
	p.accessTokenExpiresAt = now.Add(time.Duration(expiresIn) * time.Second)
	return payload.AccessToken, nil
}

// mockGetPhoneNumber 解析 mock phone_code：mock:<11 位手机号>。
func (p *wechatProvider) mockGetPhoneNumber(phoneCode string) (string, error) {
	if !strings.HasPrefix(phoneCode, "mock:") {
		return "", userbiz.ErrWechatCodeInvalid
	}
	phone := strings.TrimSpace(strings.TrimPrefix(phoneCode, "mock:"))
	if !phonePattern.MatchString(phone) {
		return "", userbiz.ErrWechatCodeInvalid
	}
	if !p.markUsed("phone:" + phoneCode) {
		return "", userbiz.ErrWechatCodeInvalid
	}
	return phone, nil
}
