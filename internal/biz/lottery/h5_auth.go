package lottery

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	wechatofficialbiz "github.com/welcomemonth/uwum-elite/internal/biz/wechatofficial"
)

// 抽签 H5 授权相关常量。
const (
	H5AuthCookieName  = "de_lottery_auth"
	H5StateCookieName = "de_lottery_state"
	H5AuthCookieTTL   = 7 * 24 * time.Hour
	H5AuthVersion     = 1

	H5AuthModeOpen   = "open"
	H5AuthModeWechat = "wechat"

	defaultH5CookieSecret = "uwum-elite-lottery-h5-dev-secret"
)

// H5Options 是抽签 H5 运行配置（由 data 层从后端配置与环境变量装配）。
type H5Options struct {
	// BaseURL 是 H5 前端访问地址（无尾斜杠），用于 OAuth 回调与回跳地址。
	BaseURL string
	// AuthMode 取值 open / wechat；默认 wechat（生产强制）。
	AuthMode string
	// CookieSecret 用于签名 de_lottery_auth Cookie。
	CookieSecret string
	// Now 可选时钟，测试用。
	Now func() time.Time
}

// H5AuthPayload 是 de_lottery_auth Cookie 的签名载荷。
type H5AuthPayload struct {
	Version    int       `json:"v"`
	TokenHash  string    `json:"th"`
	UserID     uuid.UUID `json:"uid"`
	IdentityID uuid.UUID `json:"iid"`
	OpenID     string    `json:"oid,omitempty"`
	UnionID    string    `json:"unid,omitempty"`
	Nickname   string    `json:"nick,omitempty"`
	AvatarURL  string    `json:"avatar,omitempty"`
	ExpiresAt  int64     `json:"exp"`
}

// H5AuthStartResult 是 H5 授权跳转准备结果。
type H5AuthStartResult struct {
	// Immediate 为 true 表示 open 调试模式，无需跳转微信，直接回跳 H5 页面。
	Immediate   bool
	RedirectURL string
	// State 是微信授权 state（需写入一次性双提交 Cookie）；open 模式为空。
	State string
}

// H5AuthMode 返回当前抽签 H5 授权模式。
func (uc *LotteryH5Usecase) H5AuthMode() string {
	if uc.options.AuthMode == H5AuthModeOpen {
		return H5AuthModeOpen
	}
	return H5AuthModeWechat
}

// H5OpenAuth 判断是否处于 open 调试模式（跳过公众号网页授权）。
func (uc *LotteryH5Usecase) H5OpenAuth() bool {
	return uc.H5AuthMode() == H5AuthModeOpen
}

func (uc *LotteryH5Usecase) nowTime() time.Time {
	if uc.options.Now != nil {
		return uc.options.Now()
	}
	return time.Now().UTC()
}

// H5PageURL 返回抽签 H5 页面完整地址。
func (uc *LotteryH5Usecase) H5PageURL(token string) string {
	return strings.TrimRight(uc.options.BaseURL, "/") + "/lottery/" + url.PathEscape(strings.TrimSpace(token))
}

// H5AuthErrorURL 返回授权失败回跳地址。
func (uc *LotteryH5Usecase) H5AuthErrorURL(token string) string {
	return uc.H5PageURL(token) + "?auth_error=1"
}

// H5CallbackURL 返回公众号网页授权回调地址（由 H5 地址派生，经反向代理转发到后端 /h5 接口）。
func (uc *LotteryH5Usecase) H5CallbackURL(token string) string {
	return strings.TrimRight(uc.options.BaseURL, "/") + "/h5/lottery/" + url.PathEscape(strings.TrimSpace(token)) + "/auth/callback"
}

// H5AuthStart 校验 token 并准备公众号授权跳转。
func (uc *LotteryH5Usecase) H5AuthStart(ctx context.Context, token string) (*H5AuthStartResult, error) {
	session, err := uc.resolveSession(ctx, token)
	if err != nil {
		return nil, err
	}
	if session.LinkStatus != "" && session.LinkStatus != linkbiz.StatusActive {
		return nil, ErrLotteryH5LinkDisabled
	}
	if uc.H5OpenAuth() {
		return &H5AuthStartResult{Immediate: true, RedirectURL: uc.H5PageURL(token)}, nil
	}
	if uc.official == nil {
		return nil, wechatofficialbiz.ErrNotConfigured
	}
	state, err := uc.official.CreateState()
	if err != nil {
		return nil, err
	}
	return &H5AuthStartResult{
		RedirectURL: uc.official.BuildAuthorizeURL(uc.H5CallbackURL(token), state),
		State:       state,
	}, nil
}

// H5AuthCallback 校验 state、用 code 换取公众号资料并解析统一用户身份，返回待签发的 Cookie 载荷。
func (uc *LotteryH5Usecase) H5AuthCallback(ctx context.Context, token, code, state string) (*H5AuthPayload, error) {
	session, err := uc.resolveSession(ctx, token)
	if err != nil {
		return nil, err
	}
	if session.LinkStatus != "" && session.LinkStatus != linkbiz.StatusActive {
		return nil, ErrLotteryH5LinkDisabled
	}
	if uc.official == nil {
		return nil, wechatofficialbiz.ErrNotConfigured
	}
	if !uc.official.ConsumeState(strings.TrimSpace(state)) {
		return nil, wechatofficialbiz.ErrStateInvalid
	}
	profile, err := uc.official.ExchangeCode(ctx, strings.TrimSpace(code))
	if err != nil {
		return nil, err
	}
	if profile == nil || strings.TrimSpace(profile.OpenID) == "" {
		return nil, wechatofficialbiz.ErrCodeInvalid
	}
	if uc.users == nil {
		return nil, fmt.Errorf("抽签 H5 用户身份解析器未配置")
	}
	input := &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeOfficialAccount,
		AppID:   strings.TrimSpace(profile.AppID),
		OpenID:  strings.TrimSpace(profile.OpenID),
	}
	if v := strings.TrimSpace(profile.UnionID); v != "" {
		input.UnionID = &v
	}
	if v := strings.TrimSpace(profile.Nickname); v != "" {
		input.Nickname = &v
	}
	if v := strings.TrimSpace(profile.AvatarURL); v != "" {
		input.AvatarURL = &v
	}
	resolved, err := uc.users.ResolveOfficialAccountIdentity(ctx, input)
	if err != nil {
		return nil, err
	}
	if resolved == nil || resolved.User == nil || resolved.Identity == nil {
		return nil, fmt.Errorf("抽签 H5 用户身份解析结果为空")
	}
	return &H5AuthPayload{
		UserID:     resolved.User.ID,
		IdentityID: resolved.Identity.ID,
		OpenID:     strings.TrimSpace(profile.OpenID),
		UnionID:    strings.TrimSpace(profile.UnionID),
		Nickname:   strings.TrimSpace(profile.Nickname),
		AvatarURL:  strings.TrimSpace(profile.AvatarURL),
	}, nil
}

func (uc *LotteryH5Usecase) cookieSecret() []byte {
	secret := strings.TrimSpace(uc.options.CookieSecret)
	if secret == "" {
		secret = defaultH5CookieSecret
	}
	return []byte(secret)
}

func h5TokenDigest(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

// IssueAuthCookie 签发绑定当前 token 摘要的签名授权 Cookie 值（有效期 7 天）。
func (uc *LotteryH5Usecase) IssueAuthCookie(token string, payload *H5AuthPayload, now time.Time) (string, error) {
	if payload == nil {
		return "", fmt.Errorf("授权载荷不能为空")
	}
	if now.IsZero() {
		now = uc.nowTime()
	}
	cp := *payload
	cp.Version = H5AuthVersion
	cp.TokenHash = h5TokenDigest(token)
	cp.ExpiresAt = now.Add(H5AuthCookieTTL).Unix()
	raw, err := json.Marshal(cp)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	mac := hmac.New(sha256.New, uc.cookieSecret())
	mac.Write([]byte(encoded))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return encoded + "." + sig, nil
}

// ParseAuthCookie 校验 Cookie 签名、版本、token 绑定与有效期。
func (uc *LotteryH5Usecase) ParseAuthCookie(token, value string, now time.Time) (*H5AuthPayload, bool) {
	if now.IsZero() {
		now = uc.nowTime()
	}
	parts := strings.Split(strings.TrimSpace(value), ".")
	if len(parts) != 2 {
		return nil, false
	}
	mac := hmac.New(sha256.New, uc.cookieSecret())
	mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || !hmac.Equal(expected, got) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false
	}
	var payload H5AuthPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, false
	}
	if payload.Version != H5AuthVersion || payload.TokenHash != h5TokenDigest(token) {
		return nil, false
	}
	if payload.ExpiresAt <= now.Unix() {
		return nil, false
	}
	return &payload, true
}
