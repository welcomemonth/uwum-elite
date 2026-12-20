package wechatpay

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"os"
	"testing"
	"time"
)

func bigIntFromInt64(v int64) *big.Int {
	return big.NewInt(v)
}

func generateTestKeyPEM(t *testing.T) (*rsa.PrivateKey, []byte, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成 RSA 密钥失败: %v", err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("编码公钥失败: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	return key, privPEM, pubPEM
}

type realTestFixture struct {
	cfg      *Config
	gw       *RealGateway
	privKey  *rsa.PrivateKey
	serial   string
	apiV3Key string
}

func newRealTestFixture(t *testing.T) *realTestFixture {
	t.Helper()
	privKey, privPEM, pubPEM := generateTestKeyPEM(t)
	dir := t.TempDir()
	privPath := writeTempFile(t, dir, "apiclient_key.pem", privPEM)
	pubPath := writeTempFile(t, dir, "wechatpay_pub.pem", pubPEM)
	cfg := &Config{
		MchID:             "1900000109",
		AppID:             "wx-test-appid",
		APIv3Key:          testAPIv3Key,
		MchCertSerialNo:   "MCH-SERIAL-01",
		MchPrivateKeyPath: privPath,
		PublicKeyPath:     pubPath,
		PublicKeyID:       "PUB_KEY_ID_TEST",
		NotifyURL:         "https://example.com/api/v1/payments/wechat/notify",
		RefundNotifyURL:   "https://example.com/api/v1/payments/wechat/refund-notify",
	}
	gw, err := NewRealGateway(cfg)
	if err != nil {
		t.Fatalf("创建真实网关失败: %v", err)
	}
	return &realTestFixture{
		cfg:      cfg,
		gw:       gw,
		privKey:  privKey,
		serial:   cfg.PublicKeyID,
		apiV3Key: cfg.APIv3Key,
	}
}

func TestRealGatewayNotifyVerifyAndDecrypt(t *testing.T) {
	fx := newRealTestFixture(t)
	now := time.Now()

	pay := &PayNotifyData{
		AppID:          fx.cfg.AppID,
		MchID:          fx.cfg.MchID,
		OutTradeNo:     "ORD-R1",
		TransactionID:  "TX-R1",
		TradeType:      "JSAPI",
		TradeState:     TradeStateSuccess,
		TradeStateDesc: "支付成功",
		Amount:         &NotifyAmount{Total: 98000, PayerTotal: 98000, Currency: "CNY"},
		Payer:          &NotifyPayer{OpenID: "openid-1"},
	}
	signed, err := BuildSignedNotify(
		fx.apiV3Key, fx.privKey, fx.serial,
		"TRANSACTION.SUCCESS", "encrypt-resource", "transaction",
		pay, WithNotifyID("EV-R1"), WithNotifyTimestamp(now),
	)
	if err != nil {
		t.Fatalf("构造签名回调失败: %v", err)
	}
	env, err := fx.gw.VerifyAndDecryptNotify(signed.Headers, signed.Body)
	if err != nil {
		t.Fatalf("验签解密失败: %v", err)
	}
	if env.ID != "EV-R1" || env.EventType != "TRANSACTION.SUCCESS" || env.OriginalType != "transaction" || env.Serial != fx.serial {
		t.Fatalf("信封字段异常: %+v", env)
	}
	got, err := env.PayResource()
	if err != nil {
		t.Fatalf("支付资源解析失败: %v", err)
	}
	if got.OutTradeNo != "ORD-R1" || got.TransactionID != "TX-R1" || got.Amount.Total != 98000 || got.Payer.OpenID != "openid-1" {
		t.Fatalf("支付资源内容异常: %+v", got)
	}
	if string(env.RawBody) != string(signed.Body) {
		t.Fatalf("RawBody 未保留原始报文")
	}

	// 退款回调（只含 mchid，无 appid）。
	refund := &RefundNotifyData{
		MchID:         fx.cfg.MchID,
		OutTradeNo:    "ORD-R1",
		TransactionID: "TX-R1",
		OutRefundNo:   "REF-R1",
		RefundID:      "RF-R1",
		RefundStatus:  RefundStatusSuccess,
		Amount:        &RefundNotifyAmount{Total: 98000, Refund: 30000},
	}
	signedRefund, err := BuildSignedNotify(
		fx.apiV3Key, fx.privKey, fx.serial,
		"REFUND.SUCCESS", "encrypt-resource", "refund",
		refund, WithNotifyTimestamp(now),
	)
	if err != nil {
		t.Fatalf("构造退款回调失败: %v", err)
	}
	refundEnv, err := fx.gw.VerifyAndDecryptNotify(signedRefund.Headers, signedRefund.Body)
	if err != nil {
		t.Fatalf("退款回调验签解密失败: %v", err)
	}
	gotRefund, err := refundEnv.RefundResource()
	if err != nil || gotRefund.RefundID != "RF-R1" || gotRefund.RefundStatus != RefundStatusSuccess || gotRefund.Amount.Refund != 30000 {
		t.Fatalf("退款资源异常: %+v err=%v", gotRefund, err)
	}
}

func TestRealGatewayNotifyRejections(t *testing.T) {
	fx := newRealTestFixture(t)
	now := time.Now()
	pay := &PayNotifyData{
		AppID:         fx.cfg.AppID,
		MchID:         fx.cfg.MchID,
		OutTradeNo:    "ORD-R2",
		TransactionID: "TX-R2",
		TradeState:    TradeStateSuccess,
		Amount:        &NotifyAmount{Total: 100},
	}
	valid, err := BuildSignedNotify(fx.apiV3Key, fx.privKey, fx.serial, "TRANSACTION.SUCCESS", "encrypt-resource", "transaction", pay, WithNotifyTimestamp(now))
	if err != nil {
		t.Fatalf("构造回调失败: %v", err)
	}

	// 篡改 body。
	tampered := append([]byte(nil), valid.Body...)
	tampered[len(tampered)/2] ^= 0x01
	if _, err := fx.gw.VerifyAndDecryptNotify(valid.Headers, tampered); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("篡改 body 应返回 ErrInvalidSignature，实际: %v", err)
	}

	// 错误序列号。
	badSerial := valid.Headers.Clone()
	badSerial.Set(HeaderSerial, "UNKNOWN-SERIAL")
	if _, err := fx.gw.VerifyAndDecryptNotify(badSerial, valid.Body); !errors.Is(err, ErrSerialMismatch) {
		t.Fatalf("错误序列号应返回 ErrSerialMismatch，实际: %v", err)
	}

	// 过期时间戳。
	expired, _ := BuildSignedNotify(fx.apiV3Key, fx.privKey, fx.serial, "TRANSACTION.SUCCESS", "encrypt-resource", "transaction", pay, WithNotifyTimestamp(now.Add(-10*time.Minute)))
	if _, err := fx.gw.VerifyAndDecryptNotify(expired.Headers, expired.Body); !errors.Is(err, ErrInvalidTimestamp) {
		t.Fatalf("过期时间戳应返回 ErrInvalidTimestamp，实际: %v", err)
	}
	// 未来时间戳。
	future, _ := BuildSignedNotify(fx.apiV3Key, fx.privKey, fx.serial, "TRANSACTION.SUCCESS", "encrypt-resource", "transaction", pay, WithNotifyTimestamp(now.Add(10*time.Minute)))
	if _, err := fx.gw.VerifyAndDecryptNotify(future.Headers, future.Body); !errors.Is(err, ErrInvalidTimestamp) {
		t.Fatalf("未来时间戳应返回 ErrInvalidTimestamp，实际: %v", err)
	}

	// 缺少请求头。
	if _, err := fx.gw.VerifyAndDecryptNotify(http.Header{}, valid.Body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("缺少请求头应返回 ErrInvalidSignature，实际: %v", err)
	}

	// 错误签名。
	badSign := valid.Headers.Clone()
	badSign.Set(HeaderSignature, "aW52YWxpZA==")
	if _, err := fx.gw.VerifyAndDecryptNotify(badSign, valid.Body); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("错误签名应返回 ErrInvalidSignature，实际: %v", err)
	}

	// 错误 APIv3 密钥加密（签名仍然合法）-> 解密失败。
	wrongKey, _ := BuildSignedNotify("ffffffffffffffffffffffffffffffff", fx.privKey, fx.serial, "TRANSACTION.SUCCESS", "encrypt-resource", "transaction", pay, WithNotifyTimestamp(now))
	if _, err := fx.gw.VerifyAndDecryptNotify(wrongKey.Headers, wrongKey.Body); !errors.Is(err, ErrDecryptFailed) {
		t.Fatalf("错误 APIv3 密钥应返回 ErrDecryptFailed，实际: %v", err)
	}

	// 商户号不一致。
	badMch := *pay
	badMch.MchID = "1900009999"
	badMchSigned, _ := BuildSignedNotify(fx.apiV3Key, fx.privKey, fx.serial, "TRANSACTION.SUCCESS", "encrypt-resource", "transaction", &badMch, WithNotifyTimestamp(now))
	if _, err := fx.gw.VerifyAndDecryptNotify(badMchSigned.Headers, badMchSigned.Body); !errors.Is(err, ErrMerchantMismatch) {
		t.Fatalf("商户号不一致应返回 ErrMerchantMismatch，实际: %v", err)
	}
	// appid 不一致。
	badApp := *pay
	badApp.AppID = "wx-other"
	badAppSigned, _ := BuildSignedNotify(fx.apiV3Key, fx.privKey, fx.serial, "TRANSACTION.SUCCESS", "encrypt-resource", "transaction", &badApp, WithNotifyTimestamp(now))
	if _, err := fx.gw.VerifyAndDecryptNotify(badAppSigned.Headers, badAppSigned.Body); !errors.Is(err, ErrAppIDMismatch) {
		t.Fatalf("appid 不一致应返回 ErrAppIDMismatch，实际: %v", err)
	}

	// 解密结果不是 JSON 对象。
	strSigned, _ := BuildSignedNotify(fx.apiV3Key, fx.privKey, fx.serial, "TRANSACTION.SUCCESS", "encrypt-resource", "transaction", "not-an-object", WithNotifyTimestamp(now))
	if _, err := fx.gw.VerifyAndDecryptNotify(strSigned.Headers, strSigned.Body); !errors.Is(err, ErrInvalidNotifyPayload) {
		t.Fatalf("非对象资源应返回 ErrInvalidNotifyPayload，实际: %v", err)
	}

	// 空报文 / 非法 JSON（先验签失败）。
	if _, err := fx.gw.VerifyAndDecryptNotify(valid.Headers, nil); !errors.Is(err, ErrInvalidNotifyPayload) {
		t.Fatalf("空报文应返回 ErrInvalidNotifyPayload，实际: %v", err)
	}
}

func TestRealGatewayPlatformCertVerify(t *testing.T) {
	privKey, privPEM, _ := generateTestKeyPEM(t)
	certPEM, serial := generateSelfSignedCert(t, privKey)
	dir := t.TempDir()
	privPath := writeTempFile(t, dir, "apiclient_key.pem", privPEM)
	certPath := writeTempFile(t, dir, "wechatpay_cert.pem", certPEM)
	cfg := &Config{
		MchID:             "1900000109",
		AppID:             "wx-test-appid",
		APIv3Key:          testAPIv3Key,
		MchCertSerialNo:   "MCH-SERIAL-01",
		MchPrivateKeyPath: privPath,
		PlatformCertPath:  certPath,
		NotifyURL:         "https://example.com/notify",
		RefundNotifyURL:   "https://example.com/refund-notify",
	}
	gw, err := NewRealGateway(cfg)
	if err != nil {
		t.Fatalf("使用平台证书创建网关失败: %v", err)
	}
	pay := &PayNotifyData{
		AppID:         cfg.AppID,
		MchID:         cfg.MchID,
		OutTradeNo:    "ORD-PC1",
		TransactionID: "TX-PC1",
		TradeState:    TradeStateSuccess,
		Amount:        &NotifyAmount{Total: 100},
	}
	signed, err := BuildSignedNotify(cfg.APIv3Key, privKey, serial, "TRANSACTION.SUCCESS", "encrypt-resource", "transaction", pay, WithNotifyTimestamp(time.Now()))
	if err != nil {
		t.Fatalf("构造回调失败: %v", err)
	}
	env, err := gw.VerifyAndDecryptNotify(signed.Headers, signed.Body)
	if err != nil {
		t.Fatalf("平台证书验签失败: %v", err)
	}
	got, _ := env.PayResource()
	if got == nil || got.OutTradeNo != "ORD-PC1" {
		t.Fatalf("平台证书回调解析异常: %+v", got)
	}
	// 错误序列号。
	bad := signed.Headers.Clone()
	bad.Set(HeaderSerial, "DEADBEEF")
	if _, err := gw.VerifyAndDecryptNotify(bad, signed.Body); !errors.Is(err, ErrSerialMismatch) {
		t.Fatalf("平台证书错误序列号应返回 ErrSerialMismatch，实际: %v", err)
	}
}

func TestConfigLoadValidateAndEnvFactory(t *testing.T) {
	clearPayEnv := func(t *testing.T) {
		t.Helper()
		keys := []string{
			EnvMchID, EnvAppID, EnvAPIv3Key, EnvMchCertSerialNo, EnvMchPrivateKeyPath,
			EnvPlatformCertPath, EnvPlatformCertSerialNo, EnvPublicKeyFile, EnvPublicKeyID,
			EnvNotifyURL, EnvRefundNotifyURL, EnvTransferNotifyURL, EnvTransferSceneID,
			EnvSubMchID, EnvProxyHost, EnvMock, EnvAutoFetchPlatformCert, EnvProfitSharingEnabled,
			"WECHAT_PAY_PUBLIC_KEY_PATH", "APP_ENV",
			LegacyEnvMchID, LegacyEnvAppID, LegacyEnvMchCertSerialNo,
			LegacyEnvMchPrivateKey, LegacyEnvPublicKeyPath,
		}
		for _, k := range keys {
			t.Setenv(k, "")
		}
	}

	t.Run("LoadConfigFromEnv", func(t *testing.T) {
		clearPayEnv(t)
		t.Setenv(EnvMchID, " 1900000109 ")
		t.Setenv(EnvAppID, "wx-test-appid")
		t.Setenv(EnvAPIv3Key, testAPIv3Key)
		t.Setenv(EnvMchCertSerialNo, "MCH-SERIAL")
		t.Setenv(EnvMchPrivateKeyPath, "/tmp/key.pem")
		t.Setenv(EnvPlatformCertPath, "/tmp/platform.pem")
		t.Setenv(EnvPlatformCertSerialNo, "PLAT-SERIAL")
		t.Setenv(EnvPublicKeyFile, "/tmp/pub.pem")
		t.Setenv(EnvPublicKeyID, "PUB_KEY_ID_X")
		t.Setenv(EnvNotifyURL, "https://example.com/notify")
		t.Setenv(EnvRefundNotifyURL, "https://example.com/refund-notify")
		t.Setenv(EnvTransferNotifyURL, "https://example.com/transfer-notify")
		t.Setenv(EnvTransferSceneID, "1005")
		t.Setenv(EnvSubMchID, "SUB1")
		t.Setenv(EnvProxyHost, "https://api2.mch.weixin.qq.com")
		t.Setenv(EnvMock, "1")
		t.Setenv(EnvAutoFetchPlatformCert, "1")
		t.Setenv(EnvProfitSharingEnabled, "1")

		cfg := LoadConfigFromEnv()
		if cfg.MchID != "1900000109" || cfg.AppID != "wx-test-appid" || cfg.APIv3Key != testAPIv3Key {
			t.Fatalf("核心配置读取异常: %+v", cfg)
		}
		if cfg.MchCertSerialNo != "MCH-SERIAL" || cfg.MchPrivateKeyPath != "/tmp/key.pem" {
			t.Fatalf("证书配置读取异常: %+v", cfg)
		}
		if cfg.PlatformCertPath != "/tmp/platform.pem" || cfg.PlatformCertSerialNo != "PLAT-SERIAL" {
			t.Fatalf("平台证书配置读取异常: %+v", cfg)
		}
		if cfg.PublicKeyPath != "/tmp/pub.pem" || cfg.PublicKeyID != "PUB_KEY_ID_X" {
			t.Fatalf("公钥配置读取异常: %+v", cfg)
		}
		if cfg.NotifyURL != "https://example.com/notify" || cfg.RefundNotifyURL != "https://example.com/refund-notify" || cfg.TransferNotifyURL != "https://example.com/transfer-notify" {
			t.Fatalf("回调地址读取异常: %+v", cfg)
		}
		if cfg.TransferSceneID != "1005" || cfg.SubMchID != "SUB1" || cfg.ProxyHost != "https://api2.mch.weixin.qq.com" {
			t.Fatalf("可选配置读取异常: %+v", cfg)
		}
		if !cfg.Mock || !cfg.AutoFetchPlatformCert || !cfg.ProfitSharingEnabled {
			t.Fatalf("开关读取异常: mock=%v auto=%v profit_sharing=%v", cfg.Mock, cfg.AutoFetchPlatformCert, cfg.ProfitSharingEnabled)
		}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("完整配置应校验通过: %v", err)
		}
	})

	t.Run("ValidateErrors", func(t *testing.T) {
		if err := (*Config)(nil).Validate(); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("空配置应返回 ErrNotConfigured，实际: %v", err)
		}
		if err := (&Config{}).Validate(); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("空结构应返回 ErrNotConfigured，实际: %v", err)
		}
		base := &Config{
			MchID:             "m",
			AppID:             "a",
			APIv3Key:          testAPIv3Key,
			MchCertSerialNo:   "s",
			MchPrivateKeyPath: "/tmp/key.pem",
			PublicKeyPath:     "/tmp/pub.pem",
			PublicKeyID:       "PUB_KEY_ID_X",
			NotifyURL:         "https://example.com/notify",
			RefundNotifyURL:   "https://example.com/refund-notify",
		}
		if err := base.Validate(); err != nil {
			t.Fatalf("公钥模式应校验通过: %v", err)
		}
		noNotify := *base
		noNotify.NotifyURL = ""
		if err := noNotify.Validate(); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("缺少 WECHAT_PAY_NOTIFY_URL 应返回 ErrNotConfigured，实际: %v", err)
		}
		noRefundNotify := *base
		noRefundNotify.RefundNotifyURL = ""
		if err := noRefundNotify.Validate(); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("缺少 WECHAT_PAY_REFUND_NOTIFY_URL 应返回 ErrNotConfigured，实际: %v", err)
		}
		shortKey := *base
		shortKey.APIv3Key = "too-short"
		if err := shortKey.Validate(); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("短 APIv3Key 应返回 ErrNotConfigured，实际: %v", err)
		}
		noID := *base
		noID.PublicKeyID = ""
		if err := noID.Validate(); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("缺少公钥 ID 应返回 ErrNotConfigured，实际: %v", err)
		}
		noVerify := *base
		noVerify.PublicKeyPath = ""
		noVerify.PublicKeyID = ""
		if err := noVerify.Validate(); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("缺少验签材料应返回 ErrNotConfigured，实际: %v", err)
		}
		platformOnly := noVerify
		platformOnly.PlatformCertPath = "/tmp/platform.pem"
		if err := platformOnly.Validate(); err != nil {
			t.Fatalf("平台证书模式应校验通过: %v", err)
		}
		autoOnly := noVerify
		autoOnly.AutoFetchPlatformCert = true
		if err := autoOnly.Validate(); err != nil {
			t.Fatalf("自动获取证书模式应校验通过: %v", err)
		}
	})

	t.Run("NewGatewayFactories", func(t *testing.T) {
		if _, err := NewGateway(nil); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("空配置应返回 ErrNotConfigured，实际: %v", err)
		}
		gw, err := NewGateway(&Config{Mock: true})
		if err != nil {
			t.Fatalf("mock 模式不应校验失败: %v", err)
		}
		if _, ok := gw.(*MockGateway); !ok {
			t.Fatalf("Mock=true 应返回 MockGateway，实际 %T", gw)
		}

		clearPayEnv(t)
		t.Setenv(EnvMock, "1")
		gw, err = NewGatewayFromEnv()
		if err != nil {
			t.Fatalf("WECHAT_PAY_MOCK=1 创建失败: %v", err)
		}
		if _, ok := gw.(*MockGateway); !ok {
			t.Fatalf("WECHAT_PAY_MOCK=1 应返回 MockGateway，实际 %T", gw)
		}

		// prod 缺材料：报错不回退。
		clearPayEnv(t)
		t.Setenv("APP_ENV", "prod")
		if _, err := NewGatewayFromEnv(); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("prod 缺失配置应返回 ErrNotConfigured，实际: %v", err)
		}

		// dev 缺材料：自动回退 mock。
		clearPayEnv(t)
		t.Setenv("APP_ENV", "dev")
		gw, err = NewGatewayFromEnv()
		if err != nil {
			t.Fatalf("dev 缺失配置应回退 mock: %v", err)
		}
		if _, ok := gw.(*MockGateway); !ok {
			t.Fatalf("dev 缺失配置应返回 MockGateway，实际 %T", gw)
		}

		// dev 但私钥文件不可读：回退 mock。
		clearPayEnv(t)
		t.Setenv("APP_ENV", "dev")
		t.Setenv(EnvMchID, "1900000109")
		t.Setenv(EnvAppID, "wx-test-appid")
		t.Setenv(EnvAPIv3Key, testAPIv3Key)
		t.Setenv(EnvMchCertSerialNo, "MCH-SERIAL")
		t.Setenv(EnvMchPrivateKeyPath, "/not/exist/key.pem")
		t.Setenv(EnvPublicKeyFile, "/not/exist/pub.pem")
		t.Setenv(EnvPublicKeyID, "PUB_KEY_ID_X")
		gw, err = NewGatewayFromEnv()
		if err != nil {
			t.Fatalf("dev 私钥不可读应回退 mock: %v", err)
		}
		if _, ok := gw.(*MockGateway); !ok {
			t.Fatalf("dev 私钥不可读应返回 MockGateway，实际 %T", gw)
		}
	})
}

func TestPlatformCertSerialFromEnvExplicit(t *testing.T) {
	privKey, privPEM, _ := generateTestKeyPEM(t)
	certPEM, serial := generateSelfSignedCert(t, privKey)
	dir := t.TempDir()
	privPath := writeTempFile(t, dir, "key.pem", privPEM)
	certPath := writeTempFile(t, dir, "cert.pem", certPEM)
	cfg := &Config{
		MchID:                "m",
		AppID:                "a",
		APIv3Key:             testAPIv3Key,
		MchCertSerialNo:      "s",
		MchPrivateKeyPath:    privPath,
		PlatformCertPath:     certPath,
		PlatformCertSerialNo: serial,
		NotifyURL:            "https://example.com/notify",
		RefundNotifyURL:      "https://example.com/refund-notify",
	}
	gw, err := NewRealGateway(cfg)
	if err != nil {
		t.Fatalf("显式平台证书序列号创建失败: %v", err)
	}
	if gw.client.WxPublicKeyMap()[serial] == nil {
		t.Fatalf("平台证书公钥未加载")
	}
}

func TestRealGatewayParamValidationWithoutNetwork(t *testing.T) {
	fx := newRealTestFixture(t)
	ctx := context.Background()

	if _, err := fx.gw.Prepay(ctx, nil); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("Prepay nil 应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.Prepay(ctx, &PrepayRequest{OutTradeNo: "o", Description: "d", Amount: 0, OpenID: "u"}); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("Prepay 金额 0 应返回 ErrInvalidAmount，实际: %v", err)
	}
	if _, err := fx.gw.PayParams(ctx, ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("PayParams 空应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.QueryOrder(ctx, ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("QueryOrder 空应返回 ErrInvalidParam，实际: %v", err)
	}
	if err := fx.gw.CloseOrder(ctx, ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("CloseOrder 空应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.Refund(ctx, nil); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("Refund nil 应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.Refund(ctx, &RefundRequest{OutTradeNo: "o", OutRefundNo: "r", Amount: 100, Refund: 101}); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("Refund 超总额应返回 ErrInvalidAmount，实际: %v", err)
	}
	if _, err := fx.gw.QueryRefund(ctx, ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("QueryRefund 空应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.Transfer(ctx, nil); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("Transfer nil 应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.Transfer(ctx, &TransferRequest{OutBillNo: "b", OpenID: "o", Amount: 0}); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("Transfer 金额 0 应返回 ErrInvalidAmount，实际: %v", err)
	}
	if _, err := fx.gw.QueryTransfer(ctx, ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("QueryTransfer 空应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.AddReceiver(ctx, nil); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("AddReceiver nil 应返回 ErrInvalidParam，实际: %v", err)
	}
	if err := fx.gw.DeleteReceiver(ctx, nil); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("DeleteReceiver nil 应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.RequestProfitSharing(ctx, nil); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("RequestProfitSharing nil 应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.RequestProfitSharing(ctx, &ProfitSharingRequest{TransactionID: "t", OutOrderNo: "o"}); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("RequestProfitSharing 空接收方应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.QueryProfitSharing(ctx, "", ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("QueryProfitSharing 空应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.QueryProfitSharing(ctx, "PS-1", ""); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("QueryProfitSharing 缺 transaction_id 应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.QueryProfitSharing(ctx, "", "TX-1"); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("QueryProfitSharing 缺 out_order_no 应返回 ErrInvalidParam，实际: %v", err)
	}
	if _, err := fx.gw.FinishProfitSharing(ctx, nil); !errors.Is(err, ErrInvalidParam) {
		t.Fatalf("FinishProfitSharing nil 应返回 ErrInvalidParam，实际: %v", err)
	}
}

func TestNewRealGatewayFileErrors(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{
		MchID:             "m",
		AppID:             "a",
		APIv3Key:          testAPIv3Key,
		MchCertSerialNo:   "s",
		MchPrivateKeyPath: dir + "/missing-key.pem",
		PublicKeyPath:     dir + "/missing-pub.pem",
		PublicKeyID:       "PUB_KEY_ID_X",
		NotifyURL:         "https://example.com/notify",
		RefundNotifyURL:   "https://example.com/refund-notify",
	}
	if _, err := NewRealGateway(cfg); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("私钥缺失应返回 ErrNotConfigured，实际: %v", err)
	}

	_, privPEM, _ := generateTestKeyPEM(t)
	privPath := writeTempFile(t, dir, "key.pem", privPEM)
	cfg.MchPrivateKeyPath = privPath
	if _, err := NewRealGateway(cfg); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("公钥缺失应返回 ErrNotConfigured，实际: %v", err)
	}

	// 无效 PEM。
	badPath := writeTempFile(t, dir, "bad.pem", []byte("not a pem"))
	cfg.PublicKeyPath = badPath
	if _, err := NewRealGateway(cfg); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("公钥格式错误应返回 ErrNotConfigured，实际: %v", err)
	}
}

func TestFormatWeChatTime(t *testing.T) {
	loc := time.FixedZone("UTC+8", 8*3600)
	tm := time.Date(2027, 1, 1, 11, 40, 0, 0, loc)
	if got := formatWeChatTime(tm); got != "2027-01-01T11:40:00+08:00" {
		t.Fatalf("time_expire 格式异常: %s", got)
	}
	// 写入临时文件确保 helper 不依赖 current dir（同时覆盖 writeTempFile 行为）。
	p := writeTempFile(t, t.TempDir(), "x.txt", []byte("ok"))
	data, err := os.ReadFile(p)
	if err != nil || string(data) != "ok" {
		t.Fatalf("临时文件读写异常: %v", err)
	}
}
