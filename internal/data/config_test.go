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
		wechatpay.EnvMock, wechatpay.EnvMchID, wechatpay.EnvAppID,
		wechatpay.EnvAPIv3Key, wechatpay.EnvMchCertSerialNo,
		wechatpay.EnvMchPrivateKeyPath, wechatpay.EnvPlatformCertPath,
		wechatpay.EnvPlatformCertSerialNo, wechatpay.EnvPublicKeyFile,
		wechatpay.EnvPublicKeyID, wechatpay.EnvNotifyURL,
		wechatpay.EnvRefundNotifyURL, wechatpay.EnvTransferNotifyURL,
		wechatpay.EnvAutoFetchPlatformCert, wechatpay.EnvProfitSharingEnabled,
		wechatpay.EnvRefundWatchdogEnableMock, wechatpay.EnvTransferSceneID,
		wechatpay.EnvSubMchID, wechatpay.EnvProxyHost,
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

func TestNewWechatPayConfig_ConfigPriorityAndEnvFallback(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv(wechatpay.EnvMchID, "env-mch")
	t.Setenv(wechatpay.EnvAppID, "env-app")
	t.Setenv(wechatpay.EnvAPIv3Key, "0123456789abcdef0123456789abcdef")
	t.Setenv(wechatpay.EnvMock, "1")
	t.Setenv(wechatpay.EnvNotifyURL, "https://old.example.com/notify")

	server := &conf.Server{DashboardBaseUrl: "https://admin.example.com"}
	wp := &conf.WechatPay{
		Mock:      boolPtr(false), // 显式 false 应覆盖环境变量 1
		MchId:     "cfg-mch",      // 配置非空优先于环境变量
		NotifyUrl: "https://custom.example.com/pay-notify",
	}
	cfg := NewWechatPayConfig(server, wp)
	if cfg.MchID != "cfg-mch" {
		t.Fatalf("MchID 应为配置值，实际=%q", cfg.MchID)
	}
	if cfg.AppID != "env-app" {
		t.Fatalf("AppID 配置为空应回退环境变量，实际=%q", cfg.AppID)
	}
	if cfg.Mock {
		t.Fatal("显式配置 mock=false 应覆盖环境变量 WECHAT_PAY_MOCK=1")
	}
	if cfg.APIv3Key != "0123456789abcdef0123456789abcdef" {
		t.Fatal("APIv3 密钥应始终读取环境变量")
	}
	if cfg.NotifyURL != "https://custom.example.com/pay-notify" {
		t.Fatalf("显式回调配置应优先，实际=%q", cfg.NotifyURL)
	}
	if cfg.RefundNotifyURL != "https://admin.example.com/v1/payments/wechat/refund-notify" {
		t.Fatalf("退款回调应优先使用 dashboard_base_url 拼接而非旧环境变量，实际=%q", cfg.RefundNotifyURL)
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
