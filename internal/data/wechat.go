package data

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	"github.com/welcomemonth/uwum-elite/internal/conf"
)

const (
	defaultMockAppID = "mock-miniapp-appid"
	wechatAPIBaseURL = "https://api.weixin.qq.com"
)

var phonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// wechatProvider 实现 userbiz.WechatProvider。
// WECHAT_AUTH_MOCK=1（或 APP_ENV=dev 且未配置 AppID）时启用本地 mock：
//   - code 格式：mock:<openid>:<unionid>[:<nonce>]（unionid 可为空）
//   - phone_code 格式：mock:<11 位手机号>
//   - code 与 phone_code 均一次性使用
type wechatProvider struct {
	appID  string
	secret string
	mock   bool
	client *http.Client

	mu   sync.Mutex
	used map[string]struct{}
}

// NewWechatProvider 创建微信接口适配器：
// AppID / auth_mock 来自 config.yaml 的 wechat_miniapp（回退旧环境变量），AppSecret 只读 WECHAT_MP_SECRET。
func NewWechatProvider(miniapp *conf.WechatMiniapp, app *conf.App) userbiz.WechatProvider {
	appID := pickStr(miniapp.GetAppId(), "WECHAT_MP_APPID")
	secret := strings.TrimSpace(os.Getenv("WECHAT_MP_SECRET"))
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
	return &wechatProvider{
		appID:  appID,
		secret: secret,
		mock:   mock,
		client: &http.Client{Timeout: 5 * time.Second},
		used:   make(map[string]struct{}),
	}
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
		return "", fmt.Errorf("wechat miniapp credentials not configured")
	}
	accessToken, err := p.fetchAccessToken(ctx)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]string{"code": phoneCode})
	if err != nil {
		return "", err
	}
	endpoint := wechatAPIBaseURL + "/wxa/business/getuserphonenumber?access_token=" + url.QueryEscape(accessToken)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var payload struct {
		ErrCode   int    `json:"errcode"`
		ErrMsg    string `json:"errmsg"`
		PhoneInfo struct {
			PhoneNumber     string `json:"phone_number"`
			PurePhoneNumber string `json:"pure_phone_number"`
		} `json:"phone_info"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", err
	}
	if payload.ErrCode != 0 {
		if payload.ErrCode == 40029 {
			return "", userbiz.ErrWechatCodeInvalid
		}
		return "", fmt.Errorf("wechat phone error %d: %s", payload.ErrCode, payload.ErrMsg)
	}
	phone := payload.PhoneInfo.PurePhoneNumber
	if phone == "" {
		phone = payload.PhoneInfo.PhoneNumber
	}
	if phone == "" {
		return "", fmt.Errorf("wechat phone response empty")
	}
	return phone, nil
}

// fetchAccessToken 获取小程序接口调用凭证（真实微信模式）。
func (p *wechatProvider) fetchAccessToken(ctx context.Context) (string, error) {
	q := url.Values{}
	q.Set("grant_type", "client_credential")
	q.Set("appid", p.appID)
	q.Set("secret", p.secret)
	endpoint := wechatAPIBaseURL + "/cgi-bin/token?" + q.Encode()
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
		ErrCode     int    `json:"errcode"`
		ErrMsg      string `json:"errmsg"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", err
	}
	if payload.ErrCode != 0 || payload.AccessToken == "" {
		return "", fmt.Errorf("wechat access token error %d: %s", payload.ErrCode, payload.ErrMsg)
	}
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
