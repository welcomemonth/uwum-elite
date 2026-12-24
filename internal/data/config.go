package data

import (
	"os"
	"strings"

	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// 本文件集中把 config.yaml 中的行为开关转换为各基础设施库的 Config，并统一读取环境变量中的
// “账户/密钥组”。划分原则：
//   - config.yaml：mock、回调地址、限流、授权模式等非敏感行为配置；
//   - .env：密钥以及使用密钥必需配套的 AppID、商户号、证书序列号/文件路径等整组配置。

// appEnvOf 读取运行环境（config.yaml 的 app.env 优先，回退 APP_ENV 环境变量）。
func appEnvOf(app *conf.App) string {
	if app != nil {
		if v := strings.ToLower(strings.TrimSpace(app.GetEnv())); v != "" {
			return v
		}
	}
	return strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
}

// pickStr 配置值优先，空值时回退环境变量（仅用于非密钥字段，如回调域名/授权模式）。
func pickStr(configValue, envKey string) string {
	if v := strings.TrimSpace(configValue); v != "" {
		return v
	}
	return strings.TrimSpace(os.Getenv(envKey))
}

// pickBool 布尔配置：显式配置（非 nil）优先，否则回退环境变量是否为 "1"。
func pickBool(configValue *bool, envKey string) bool {
	if configValue != nil {
		return *configValue
	}
	return os.Getenv(envKey) == "1"
}

// callbackURL 用前端基础地址拼接后端回调路径；base 为空返回空串。
func callbackURL(base, path string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return ""
	}
	return base + path
}

// wechatMiniappAppID / wechatMiniappSecret 读取小程序凭据组（登录与 JSAPI 支付共用 AppID）。
func wechatMiniappAppID() string  { return strings.TrimSpace(os.Getenv("WECHAT_APPID")) }
func wechatMiniappSecret() string { return strings.TrimSpace(os.Getenv("WECHAT_SECRET")) }

// wechatOfficialAppID / wechatOfficialSecret 读取公众号凭据组（新变量名优先，兼容旧 WECHAT_OFFICIAL_*）。
func wechatOfficialAppID() string {
	return firstNonEmpty(os.Getenv("WECHAT_MP_APPID"), os.Getenv("WECHAT_OFFICIAL_APPID"))
}
func wechatOfficialSecret() string {
	return firstNonEmpty(os.Getenv("WECHAT_MP_SECRET"), os.Getenv("WECHAT_OFFICIAL_SECRET"))
}

// NewWechatPayConfig 合并 .env 中的支付凭据组（AppID/商户号/证书/APIv3 密钥）与
// config.yaml 的 wechat_pay 行为开关，生成微信支付配置。
// 回调地址优先级：wechat_pay 显式配置 > dashboard_base_url 自动拼接 > 旧环境变量。
// 注意：微信支付/退款回调真实路由为 /v1/payments/wechat/*（不是 /api/v1/...）。
func NewWechatPayConfig(server *conf.Server, wp *conf.WechatPay) *wechatpay.Config {
	cfg := wechatpay.LoadConfigFromEnv()
	if wp != nil {
		if wp.Mock != nil {
			cfg.Mock = *wp.Mock
		}
		if wp.AutoFetchCert != nil {
			cfg.AutoFetchPlatformCert = *wp.AutoFetchCert
		}
		if wp.ProfitSharingEnabled != nil {
			cfg.ProfitSharingEnabled = *wp.ProfitSharingEnabled
		}
		if wp.RefundWatchdogEnableMock != nil {
			cfg.RefundWatchdogEnableMock = *wp.RefundWatchdogEnableMock
		}
		overrideStr := func(dst *string, v string) {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				*dst = trimmed
			}
		}
		overrideStr(&cfg.TransferSceneID, wp.GetTransferSceneId())
		if infos := wp.GetTransferSceneReportInfos(); len(infos) > 0 {
			reportInfos := make([]wechatpay.TransferSceneReportInfo, 0, len(infos))
			for _, info := range infos {
				infoType := strings.TrimSpace(info.GetInfoType())
				infoContent := strings.TrimSpace(info.GetInfoContent())
				if infoType == "" || infoContent == "" {
					continue
				}
				reportInfos = append(reportInfos, wechatpay.TransferSceneReportInfo{
					InfoType:    infoType,
					InfoContent: infoContent,
				})
			}
			if len(reportInfos) > 0 {
				cfg.TransferSceneReportInfos = reportInfos
			}
		}
		overrideStr(&cfg.SubMchID, wp.GetSubMchId())
		overrideStr(&cfg.ProxyHost, wp.GetProxyHost())
		overrideStr(&cfg.TransferNotifyURL, wp.GetTransferNotifyUrl())
	}
	base := ""
	if server != nil {
		base = firstNonEmpty(server.GetDashboardBaseUrl(), server.GetPublicBaseUrl())
	}
	cfg.NotifyURL = firstNonEmpty(
		wp.GetNotifyUrl(),
		callbackURL(base, "/v1/payments/wechat/notify"),
		cfg.NotifyURL,
	)
	cfg.RefundNotifyURL = firstNonEmpty(
		wp.GetRefundNotifyUrl(),
		callbackURL(base, "/v1/payments/wechat/refund-notify"),
		cfg.RefundNotifyURL,
	)
	return cfg
}
