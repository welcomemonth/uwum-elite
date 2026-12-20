package data

import (
	"testing"

	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"APP_ENV",
		"WECHAT_APPID", "WECHAT_SECRET",
		"WECHAT_MP_APPID", "WECHAT_MP_SECRET",
		"WECHAT_OFFICIAL_APPID", "WECHAT_OFFICIAL_SECRET",
		"WECHAT_AUTH_MOCK", "WECHAT_OAUTH_MOCK", "WECHAT_OFFICIAL_REDIRECT_DOMAIN",
		"SMS_ACCESS_KEY_ID", "SMS_ACCESS_KEY_SECRET", "SMS_SIGN_NAME", "SMS_MOCK",
		wechatpay.EnvMock, wechatpay.EnvMchID, wechatpay.EnvAppID,
		wechatpay.EnvAPIv3Key, wechatpay.EnvMchCertSerialNo,
		wechatpay.EnvMchPrivateKeyPath, wechatpay.EnvPlatformCertPath,
		wechatpay.EnvPlatformCertSerialNo, wechatpay.EnvPublicKeyFile,
		wechatpay.EnvPublicKeyID, wechatpay.EnvNotifyURL,
		wechatpay.EnvRefundNotifyURL, wechatpay.EnvTransferNotifyURL,
		wechatpay.EnvAutoFetchPlatformCert, wechatpay.EnvProfitSharingEnabled,
		wechatpay.EnvRefundWatchdogEnableMock, wechatpay.EnvTransferSceneID,
		wechatpay.EnvSubMchID, wechatpay.EnvProxyHost,
		wechatpay.LegacyEnvMchID, wechatpay.LegacyEnvAppID,
		wechatpay.LegacyEnvMchCertSerialNo, wechatpay.LegacyEnvMchPrivateKey,
		wechatpay.LegacyEnvPublicKeyPath,
	} {
		t.Setenv(key, "")
	}
}

func TestNewWechatPayConfig_DeriveCallbacksFromDashboardBaseURL(t *testing.T) {
	clearConfigEnv(t)
	server := &conf.Server{
		DashboardBaseUrl: "https://admin.example.com/",
		PublicBaseUrl:    "https://elite.example.com",
	}
	cfg := NewWechatPayConfig(server, nil)
	if cfg.NotifyURL != "https://admin.example.com/v1/payments/wechat/notify" {
		t.Fatalf("支付回调地址拼接错误: %q", cfg.NotifyURL)
	}
	if cfg.RefundNotifyURL != "https://admin.example.com/v1/payments/wechat/refund-notify" {
		t.Fatalf("退款回调地址拼接错误: %q", cfg.RefundNotifyURL)
	}
	if cfg.TransferNotifyURL != "" {
		t.Fatalf("转账回调未实现路由，不应自动拼接: %q", cfg.TransferNotifyURL)
	}
}

func TestNewWechatPayConfig_CredentialsFromEnvSwitchesFromConfig(t *testing.T) {
	clearConfigEnv(t)
	// 支付凭据组整体来自环境变量（含商户号、AppID、证书序列号/路径、APIv3 密钥）
	t.Setenv(wechatpay.EnvMchID, "env-mch")
	t.Setenv(wechatpay.EnvAppID, "env-app")
	t.Setenv(wechatpay.EnvAPIv3Key, "0123456789abcdef0123456789abcdef")
	t.Setenv(wechatpay.EnvMchCertSerialNo, "MCH-SERIAL")
	t.Setenv(wechatpay.EnvMchPrivateKeyPath, "/opt/uwum/apiclient_key.pem")
	t.Setenv(wechatpay.EnvPublicKeyFile, "/opt/uwum/pub_key.pem")
	t.Setenv(wechatpay.EnvPublicKeyID, "PUB_KEY_ID_TEST")
	t.Setenv(wechatpay.EnvMock, "1")
	t.Setenv(wechatpay.EnvNotifyURL, "https://old.example.com/notify")

	server := &conf.Server{DashboardBaseUrl: "https://admin.example.com"}
	wp := &conf.WechatPay{
		Mock:            boolPtr(false), // 显式 mock=false 应覆盖环境变量 WECHAT_PAY_MOCK=1
		NotifyUrl:       "https://custom.example.com/pay-notify",
		TransferSceneId: "1005",
	}
	cfg := NewWechatPayConfig(server, wp)
	if cfg.MchID != "env-mch" || cfg.AppID != "env-app" {
		t.Fatalf("商户号/AppID 应来自环境变量: mch=%q app=%q", cfg.MchID, cfg.AppID)
	}
	if cfg.MchCertSerialNo != "MCH-SERIAL" || cfg.MchPrivateKeyPath != "/opt/uwum/apiclient_key.pem" {
		t.Fatalf("证书配置应来自环境变量: %+v", cfg)
	}
	if cfg.APIv3Key != "0123456789abcdef0123456789abcdef" {
		t.Fatal("APIv3 密钥应来自环境变量")
	}
	if cfg.Mock {
		t.Fatal("显式配置 mock=false 应覆盖环境变量 WECHAT_PAY_MOCK=1")
	}
	if cfg.TransferSceneID != "1005" {
		t.Fatalf("非密钥行为配置应来自 config.yaml，实际=%q", cfg.TransferSceneID)
	}
	if cfg.NotifyURL != "https://custom.example.com/pay-notify" {
		t.Fatalf("显式回调配置应优先，实际=%q", cfg.NotifyURL)
	}
	if cfg.RefundNotifyURL != "https://admin.example.com/v1/payments/wechat/refund-notify" {
		t.Fatalf("退款回调应优先使用 dashboard_base_url 拼接而非旧环境变量，实际=%q", cfg.RefundNotifyURL)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("完整凭据应通过校验: %v", err)
	}
}

func TestNewWechatPayConfig_LegacyEnvAliases(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv(wechatpay.LegacyEnvMchID, "legacy-mch")
	t.Setenv(wechatpay.LegacyEnvAppID, "legacy-app")
	t.Setenv(wechatpay.LegacyEnvMchCertSerialNo, "LEGACY-SERIAL")
	t.Setenv(wechatpay.LegacyEnvMchPrivateKey, "/legacy/key.pem")
	cfg := NewWechatPayConfig(nil, &conf.WechatPay{Mock: boolPtr(true)})
	if cfg.MchID != "legacy-mch" || cfg.AppID != "legacy-app" ||
		cfg.MchCertSerialNo != "LEGACY-SERIAL" || cfg.MchPrivateKeyPath != "/legacy/key.pem" {
		t.Fatalf("旧环境变量别名未生效: %+v", cfg)
	}
}

func TestWechatAccountEnvGroups(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("WECHAT_APPID", "mini-app")
	t.Setenv("WECHAT_SECRET", "mini-secret")
	t.Setenv("WECHAT_MP_APPID", "mp-app")
	t.Setenv("WECHAT_MP_SECRET", "mp-secret")
	if wechatMiniappAppID() != "mini-app" || wechatMiniappSecret() != "mini-secret" {
		t.Fatalf("小程序凭据组读取错误: %q/%q", wechatMiniappAppID(), wechatMiniappSecret())
	}
	if wechatOfficialAppID() != "mp-app" || wechatOfficialSecret() != "mp-secret" {
		t.Fatalf("公众号凭据组读取错误: %q/%q", wechatOfficialAppID(), wechatOfficialSecret())
	}
	// 旧 WECHAT_OFFICIAL_* 兼容
	t.Setenv("WECHAT_MP_APPID", "")
	t.Setenv("WECHAT_MP_SECRET", "")
	t.Setenv("WECHAT_OFFICIAL_APPID", "old-app")
	t.Setenv("WECHAT_OFFICIAL_SECRET", "old-secret")
	if wechatOfficialAppID() != "old-app" || wechatOfficialSecret() != "old-secret" {
		t.Fatalf("公众号旧环境变量兼容失败: %q/%q", wechatOfficialAppID(), wechatOfficialSecret())
	}
}

func TestAppEnvOf(t *testing.T) {
	t.Setenv("APP_ENV", "prod")
	if got := appEnvOf(&conf.App{Env: "dev"}); got != "dev" {
		t.Fatalf("config app.env 应优先于环境变量，实际=%q", got)
	}
	if got := appEnvOf(nil); got != "prod" {
		t.Fatalf("配置为空应回退 APP_ENV，实际=%q", got)
	}
}
