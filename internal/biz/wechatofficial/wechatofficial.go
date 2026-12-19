// Package wechatofficial 定义微信公众号网页授权与 JS-SDK 的领域接口与模型。
// 具体实现位于 internal/infrastructure/wechatofficial，biz 只依赖本包接口。
package wechatofficial

import (
	"context"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
)

// 授权范围与默认配置。
const (
	// ScopeUserInfo 网页授权作用域：可读取用户昵称、头像。
	ScopeUserInfo = "snsapi_userinfo"
	// DefaultStateTTL 授权 state 默认有效期。
	DefaultStateTTL = 10 * time.Minute
	// DefaultRefreshAhead 凭证缓存提前刷新时间。
	DefaultRefreshAhead = 5 * time.Minute
)

var (
	// ErrCodeInvalid 表示公众号授权 code 为空、无效或已使用。
	ErrCodeInvalid = errors.BadRequest("WECHAT_OFFICIAL_CODE_INVALID", "微信公众号授权 code 无效或已使用")
	// ErrAPIError 表示微信公众号接口调用失败。
	ErrAPIError = errors.ServiceUnavailable("WECHAT_OFFICIAL_API_ERROR", "微信公众号接口调用失败")
	// ErrStateInvalid 表示授权 state 无效、已过期或已使用。
	ErrStateInvalid = errors.BadRequest("WECHAT_OFFICIAL_STATE_INVALID", "微信公众号授权 state 无效或已过期")
	// ErrNotConfigured 表示公众号 AppID/Secret 未配置。
	ErrNotConfigured = errors.ServiceUnavailable("WECHAT_OFFICIAL_NOT_CONFIGURED", "微信公众号未配置")
	// ErrInvalidURL 表示 JS-SDK 签名 URL 为空或非法。
	ErrInvalidURL = errors.BadRequest("WECHAT_OFFICIAL_INVALID_URL", "签名 URL 不能为空")
)

// Profile 是公众号网页授权换取的微信用户资料。
type Profile struct {
	AppID     string
	OpenID    string
	UnionID   string
	Nickname  string
	AvatarURL string
}

// JSAPIConfig 是 JS-SDK 的 wx.config 所需签名参数。
type JSAPIConfig struct {
	AppID     string
	Timestamp int64
	NonceStr  string
	Signature string
}

// Provider 封装微信公众号网页授权与 JS-SDK 能力，便于测试与替换。
type Provider interface {
	// AppID 返回当前公众号 AppID。
	AppID() string
	// BuildAuthorizeURL 生成 snsapi_userinfo 网页授权跳转地址。
	BuildAuthorizeURL(redirectURI, state string) string
	// CreateState 生成一次性、带有效期的授权 state。
	CreateState() (string, error)
	// ConsumeState 校验并消费 state；无效、过期或重复消费返回 false。
	ConsumeState(state string) bool
	// ExchangeCode 用授权 code 换取用户 openid/unionid/昵称/头像。
	ExchangeCode(ctx context.Context, code string) (*Profile, error)
	// SignJSAPI 返回指定页面 URL 的 JS-SDK 签名参数。
	SignJSAPI(ctx context.Context, rawURL string) (*JSAPIConfig, error)
}
