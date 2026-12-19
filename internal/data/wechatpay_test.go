package data

import (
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
		wechatpay.EnvAutoFetchPlatformCert,
	} {
		t.Setenv(key, "")
	}
}

func TestNewWechatPayGateway_MockAndFallback(t *testing.T) {
	// WECHAT_PAY_MOCK=1 强制 mock
	clearWechatPayEnv(t)
	t.Setenv("WECHAT_PAY_MOCK", "1")
	gw, err := NewWechatPayGateway()
	if err != nil {
		t.Fatalf("mock 模式不应失败: %v", err)
	}
	if _, ok := gw.(*wechatpay.MockGateway); !ok {
		t.Fatalf("期望 MockGateway，实际=%T", gw)
	}
	if NewPaymentGateway(gw) == nil {
		t.Fatal("PaymentGateway 适配器不应为空")
	}

	// 未配置且非 prod 时回退 mock，保证现有测试/本地脚本可启动
	clearWechatPayEnv(t)
	gw, err = NewWechatPayGateway()
	if err != nil {
		t.Fatalf("未配置微信支付时应回退 mock: %v", err)
	}
	if _, ok := gw.(*wechatpay.MockGateway); !ok {
		t.Fatalf("期望回退 MockGateway，实际=%T", gw)
	}

	// APP_ENV=prod 缺配置必须报错，不能静默回退
	clearWechatPayEnv(t)
	t.Setenv("APP_ENV", "prod")
	if _, err := NewWechatPayGateway(); !errors.Is(err, wechatpay.ErrNotConfigured) {
		t.Fatalf("prod 缺配置应返回 ErrNotConfigured，实际=%v", err)
	}
}
