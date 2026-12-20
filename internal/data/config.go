package data

import (
	"os"
	"strings"

	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// 本文件集中把 config.yaml 中的非密钥配置转换为各基础设施库的 Config。
// 规则：config.yaml 优先；字段为空（或布尔字段未显式配置）时回退旧环境变量，
// 兼容已有本地 .env 与测试脚本；密钥（APIv3Key、各种 Secret、AccessKey）只从环境变量读取。

// appEnvOf 读取运行环境（config.yaml 的 app.env 优先，回退 APP_ENV 环境变量）。
func appEnvOf(app *conf.App) string {
	if app != nil {
		if v := strings.ToLower(strings.TrimSpace(app.GetEnv())); v != "" {
			return v
		}
	}
	return strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
}

// pickStr 配置值优先，空值时回退环境变量。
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

// NewWechatPayConfig 合并 config.yaml（wechat_pay）与环境变量，生成微信支付配置。
// 回调地址优先级：wechat_pay 显式配置 > dashboard_base_url 自动拼接 > 旧环境变量。
// 注意：微信支付/退款回调真实路由为 /v1/payments/wechat/*（不是 /api/v1/...）。
func NewWechatPayConfig(server *conf.Server, wp *conf.WechatPay) *wechatpay.Config {
	var mock, autoFetch, profitSharing, watchdogMock *bool
	if wp != nil {
		mock = wp.Mock
		autoFetch = wp.AutoFetchCert
		profitSharing = wp.ProfitSharingEnabled
		watchdogMock = wp.RefundWatchdogEnableMock
	}
	publicKeyFile := pickStr(wp.GetPublicKeyFile(), wechatpay.EnvPublicKeyFile)
	if publicKeyFile == "" {
		// 兼容旧别名 WECHAT_PAY_PUBLIC_KEY_PATH
		publicKeyFile = strings.TrimSpace(os.Getenv("WECHAT_PAY_PUBLIC_KEY_PATH"))
	}
	base := ""
	if server != nil {
		base = firstNonEmpty(server.GetDashboardBaseUrl(), server.GetPublicBaseUrl())
	}
	cfg := &wechatpay.Config{
		MchID:                    pickStr(wp.GetMchId(), wechatpay.EnvMchID),
		AppID:                    pickStr(wp.GetAppId(), wechatpay.EnvAppID),
		APIv3Key:                 strings.TrimSpace(os.Getenv(wechatpay.EnvAPIv3Key)),
		MchCertSerialNo:          pickStr(wp.GetMchCertSerialNo(), wechatpay.EnvMchCertSerialNo),
		MchPrivateKeyPath:        pickStr(wp.GetMchPrivateKeyPath(), wechatpay.EnvMchPrivateKeyPath),
		PlatformCertPath:         pickStr(wp.GetPlatformCertPath(), wechatpay.EnvPlatformCertPath),
		PlatformCertSerialNo:     pickStr(wp.GetPlatformCertSerialNo(), wechatpay.EnvPlatformCertSerialNo),
		PublicKeyPath:            publicKeyFile,
		PublicKeyID:              pickStr(wp.GetPublicKeyId(), wechatpay.EnvPublicKeyID),
		NotifyURL:                firstNonEmpty(wp.GetNotifyUrl(), callbackURL(base, "/v1/payments/wechat/notify"), os.Getenv(wechatpay.EnvNotifyURL)),
		RefundNotifyURL:          firstNonEmpty(wp.GetRefundNotifyUrl(), callbackURL(base, "/v1/payments/wechat/refund-notify"), os.Getenv(wechatpay.EnvRefundNotifyURL)),
		TransferNotifyURL:        pickStr(wp.GetTransferNotifyUrl(), wechatpay.EnvTransferNotifyURL),
		TransferSceneID:          pickStr(wp.GetTransferSceneId(), wechatpay.EnvTransferSceneID),
		SubMchID:                 pickStr(wp.GetSubMchId(), wechatpay.EnvSubMchID),
		ProxyHost:                pickStr(wp.GetProxyHost(), wechatpay.EnvProxyHost),
		Mock:                     pickBool(mock, wechatpay.EnvMock),
		AutoFetchPlatformCert:    pickBool(autoFetch, wechatpay.EnvAutoFetchPlatformCert),
		ProfitSharingEnabled:     pickBool(profitSharing, wechatpay.EnvProfitSharingEnabled),
		RefundWatchdogEnableMock: pickBool(watchdogMock, wechatpay.EnvRefundWatchdogEnableMock),
	}
	return cfg
}
