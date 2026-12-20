package data

import (
	"context"
	"errors"
	"testing"

	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// clearWechatPayEnv 清空微信支付相关环境变量，避免宿主环境污染。
func clearWechatPayEnv(t *testing.T) {
	t.Helper()
	t.Setenv("APP_ENV", "")
	for _, key := range []string{
		wechatpay.EnvMock, wechatpay.EnvMchID, wechatpay.EnvAppID,
		wechatpay.EnvAPIv3Key, wechatpay.EnvMchCertSerialNo,
		wechatpay.EnvMchPrivateKeyPath, wechatpay.EnvPlatformCertPath,
		wechatpay.EnvPlatformCertSerialNo, wechatpay.EnvPublicKeyFile,
		wechatpay.EnvPublicKeyID, wechatpay.EnvNotifyURL,
		wechatpay.EnvRefundNotifyURL, wechatpay.EnvAutoFetchPlatformCert,
		wechatpay.EnvProfitSharingEnabled, "REFUND_WATCHDOG_ENABLE_MOCK",
		wechatpay.LegacyEnvMchID, wechatpay.LegacyEnvAppID, wechatpay.LegacyEnvMchCertSerialNo,
		wechatpay.LegacyEnvMchPrivateKey, wechatpay.LegacyEnvPublicKeyPath,
	} {
		t.Setenv(key, "")
	}
}

func TestNewWechatPayGateway_MockAndFallback(t *testing.T) {
	// WECHAT_PAY_MOCK=1 强制 mock
	clearWechatPayEnv(t)
	t.Setenv("WECHAT_PAY_MOCK", "1")
	gw, err := NewWechatPayGateway(NewWechatPayConfig(nil, nil), nil)
	if err != nil {
		t.Fatalf("mock 模式不应失败: %v", err)
	}
	if _, ok := gw.(*wechatpay.MockGateway); !ok {
		t.Fatalf("期望 MockGateway，实际=%T", gw)
	}
	if NewPaymentGateway(gw) == nil {
		t.Fatal("PaymentGateway 适配器不应为空")
	}
	if NewRefundGateway(gw) == nil {
		t.Fatal("RefundGateway 适配器不应为空")
	}

	// APP_ENV=dev 且未配置支付材料时回退 mock（与 pkg/wechatpay 约定一致）
	clearWechatPayEnv(t)
	t.Setenv("APP_ENV", "dev")
	gw, err = NewWechatPayGateway(NewWechatPayConfig(nil, nil), nil)
	if err != nil {
		t.Fatalf("APP_ENV=dev 未配置微信支付时应回退 mock: %v", err)
	}
	if _, ok := gw.(*wechatpay.MockGateway); !ok {
		t.Fatalf("期望回退 MockGateway，实际=%T", gw)
	}

	// 未设置 APP_ENV 必须 fail-closed（避免测试/预发环境静默使用接受明文回调的 mock）
	clearWechatPayEnv(t)
	if _, err := NewWechatPayGateway(NewWechatPayConfig(nil, nil), nil); !errors.Is(err, wechatpay.ErrNotConfigured) {
		t.Fatalf("APP_ENV 未设置且缺配置应返回 ErrNotConfigured，实际=%v", err)
	}

	// 非 dev 环境（staging/prod 等）缺配置必须报错，不能静默回退
	for _, env := range []string{"staging", "prod"} {
		clearWechatPayEnv(t)
		t.Setenv("APP_ENV", env)
		if _, err := NewWechatPayGateway(NewWechatPayConfig(nil, nil), nil); !errors.Is(err, wechatpay.ErrNotConfigured) {
			t.Fatalf("APP_ENV=%s 缺配置应返回 ErrNotConfigured，实际=%v", env, err)
		}
	}
}

func TestNewPrepayOptions_MockNotifyGate(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]string
		allowMock bool
	}{
		{"显式 mock", map[string]string{"WECHAT_PAY_MOCK": "1"}, true},
		{"dev 环境", map[string]string{"APP_ENV": "dev"}, true},
		{"prod 环境", map[string]string{"APP_ENV": "prod"}, false},
		{"未设置环境", map[string]string{}, false},
		{"staging 环境", map[string]string{"APP_ENV": "staging"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearWechatPayEnv(t)
			t.Setenv(wechatpay.EnvNotifyURL, "https://example.com/notify")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			opts := NewPrepayOptions(NewWechatPayConfig(nil, nil), nil)
			if opts.AllowMockNotify != tc.allowMock {
				t.Fatalf("AllowMockNotify=%v，期望 %v", opts.AllowMockNotify, tc.allowMock)
			}
			if opts.NotifyURL != "https://example.com/notify" {
				t.Fatalf("NotifyURL=%q", opts.NotifyURL)
			}
		})
	}
}

func TestNewRefundOptions_MockCompleteGate(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]string
		allowMock bool
	}{
		{"显式 mock", map[string]string{"WECHAT_PAY_MOCK": "1"}, true},
		{"dev 环境", map[string]string{"APP_ENV": "dev"}, true},
		{"prod 环境", map[string]string{"APP_ENV": "prod"}, false},
		{"未设置环境", map[string]string{}, false},
		{"staging 环境", map[string]string{"APP_ENV": "staging"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearWechatPayEnv(t)
			t.Setenv(wechatpay.EnvRefundNotifyURL, "https://example.com/refund-notify")
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			opts := NewRefundOptions(NewWechatPayConfig(nil, nil), nil)
			if opts.AllowMockComplete != tc.allowMock {
				t.Fatalf("AllowMockComplete=%v，期望 %v", opts.AllowMockComplete, tc.allowMock)
			}
			if opts.NotifyURL != "https://example.com/refund-notify" {
				t.Fatalf("NotifyURL=%q", opts.NotifyURL)
			}
		})
	}
}

func TestNewProfitSharingGateway_ConfigSwitch(t *testing.T) {
	ctx := context.Background()
	clearWechatPayEnv(t)
	gw := wechatpay.NewMockGateway(&wechatpay.Config{Mock: true})

	// 默认关闭：所有分账调用返回 ErrProfitSharingDisabled
	disabled := NewProfitSharingGateway(gw, NewWechatPayConfig(nil, nil))
	if _, err := disabled.AddReceiver(ctx, &wechatpay.ProfitReceiverRequest{
		Type: "PERSONAL_OPENID", Account: "openid-1",
	}); !errors.Is(err, wechatpay.ErrProfitSharingDisabled) {
		t.Fatalf("默认关闭时应返回 ErrProfitSharingDisabled，实际=%v", err)
	}

	// 显式开启：透传底层 mock 网关
	t.Setenv(wechatpay.EnvProfitSharingEnabled, "1")
	enabled := NewProfitSharingGateway(gw, NewWechatPayConfig(nil, nil))
	if _, err := enabled.AddReceiver(ctx, &wechatpay.ProfitReceiverRequest{
		Type: "PERSONAL_OPENID", Account: "openid-1",
	}); err != nil {
		t.Fatalf("开启后 AddReceiver 应成功: %v", err)
	}
	res, err := enabled.RequestProfitSharing(ctx, &wechatpay.ProfitSharingRequest{
		TransactionID: "TX-SWITCH", OutOrderNo: "PS-SWITCH",
		Receivers: []wechatpay.ProfitReceiver{{Type: "PERSONAL_OPENID", Account: "openid-1", Amount: 100}},
	})
	if err != nil || res == nil || res.State != wechatpay.ProfitSharingStateFinished {
		t.Fatalf("开启后 RequestProfitSharing 应成功: res=%+v err=%v", res, err)
	}
}

func TestNewRefundOptions_WatchdogMockSkip(t *testing.T) {
	cases := []struct {
		name     string
		env      map[string]string
		wantSkip bool
	}{
		{"mock 默认跳过看门狗", map[string]string{"WECHAT_PAY_MOCK": "1"}, true},
		{"mock 显式开启看门狗", map[string]string{"WECHAT_PAY_MOCK": "1", "REFUND_WATCHDOG_ENABLE_MOCK": "1"}, false},
		{"dev 默认跳过看门狗", map[string]string{"APP_ENV": "dev"}, true},
		{"prod 不跳过", map[string]string{"APP_ENV": "prod"}, false},
		{"未设置环境不跳过", map[string]string{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearWechatPayEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			opts := NewRefundOptions(NewWechatPayConfig(nil, nil), nil)
			if opts.SkipMockWatchdog != tc.wantSkip {
				t.Fatalf("SkipMockWatchdog=%v，期望 %v", opts.SkipMockWatchdog, tc.wantSkip)
			}
		})
	}
}
