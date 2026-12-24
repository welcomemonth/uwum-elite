package wechatpay

import (
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"strings"
	"time"
)

// 环境变量名。仓库只提供 .env.example，不提交任何真实密钥/证书。
const (
	// 凭证组（与 .env 中 WECHAT_* 分组保持一致）；商户号/AppID 与密钥一起放在环境变量。
	EnvMchID                = "WECHAT_MCHID"
	EnvAppID                = "WECHAT_APPID" // 小程序 AppID（JSAPI 支付/登录共用）
	EnvAPIv3Key             = "WECHAT_PAY_API_V3_KEY"
	EnvMchCertSerialNo      = "WECHAT_MCH_SERIAL_NO"
	EnvMchPrivateKeyPath    = "WECHAT_PAY_PRIVATE_KEY_FILE"
	EnvPlatformCertPath     = "WECHAT_PAY_PLATFORM_CERT_PATH"
	EnvPlatformCertSerialNo = "WECHAT_PAY_PLATFORM_CERT_SERIAL_NO"
	EnvPublicKeyFile        = "WECHAT_PAY_PUBLIC_KEY_FILE"
	EnvPublicKeyID          = "WECHAT_PAY_PUBLIC_KEY_ID"

	// 兼容旧变量名（优先级低于上面的新变量名）
	LegacyEnvMchID           = "WECHAT_PAY_MCH_ID"
	LegacyEnvAppID           = "WECHAT_PAY_APP_ID"
	LegacyEnvMchCertSerialNo = "WECHAT_PAY_MCH_CERT_SERIAL_NO"
	LegacyEnvMchPrivateKey   = "WECHAT_PAY_MCH_PRIVATE_KEY_PATH"
	LegacyEnvPublicKeyPath   = "WECHAT_PAY_PUBLIC_KEY_PATH"

	EnvNotifyURL                = "WECHAT_PAY_NOTIFY_URL"
	EnvRefundNotifyURL          = "WECHAT_PAY_REFUND_NOTIFY_URL"
	EnvTransferNotifyURL        = "WECHAT_PAY_TRANSFER_NOTIFY_URL"
	EnvTransferSceneID          = "WECHAT_PAY_TRANSFER_SCENE_ID"
	EnvSubMchID                 = "WECHAT_PAY_SUB_MCH_ID"
	EnvProxyHost                = "WECHAT_PAY_PROXY_HOST"
	EnvMock                     = "WECHAT_PAY_MOCK"
	EnvAutoFetchPlatformCert    = "WECHAT_PAY_AUTO_FETCH_CERT"
	EnvProfitSharingEnabled     = "WECHAT_PAY_PROFIT_SHARING_ENABLED"
	EnvRefundWatchdogEnableMock = "REFUND_WATCHDOG_ENABLE_MOCK"
)

// envFirst 按顺序读取第一个非空环境变量，用于新变量名优先、旧变量名兼容。
func envFirst(keys ...string) string {
	for _, key := range keys {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return ""
}

const (
	// DefaultNotifyTimestampTolerance 回调时间戳允许的最大偏差。
	DefaultNotifyTimestampTolerance = 5 * time.Minute
	// DefaultTransferSceneID 商家转账默认场景 ID（1000：现金营销/其他）。
	DefaultTransferSceneID = "1000"
	// DefaultAPIv3KeyLen APIv3 密钥长度（字节）。
	DefaultAPIv3KeyLen = 32
)

// Config 汇总微信支付 V3 配置。
//
// 回调验签材料支持三种模式（任选其一）：
//  1. 微信支付公钥：WECHAT_PAY_PUBLIC_KEY_FILE + WECHAT_PAY_PUBLIC_KEY_ID（推荐，对应系统 API 文档口径）；
//  2. 平台证书文件：WECHAT_PAY_PLATFORM_CERT_PATH（+ 可选 WECHAT_PAY_PLATFORM_CERT_SERIAL_NO，缺省从证书解析）；
//  3. 自动获取平台证书：WECHAT_PAY_AUTO_FETCH_CERT=1（启动时联网拉取并由 gopay 定期刷新）。
type Config struct {
	MchID                string
	AppID                string
	APIv3Key             string
	MchCertSerialNo      string
	MchPrivateKeyPath    string
	PlatformCertPath     string
	PlatformCertSerialNo string
	PublicKeyPath        string // WECHAT_PAY_PUBLIC_KEY_FILE
	PublicKeyID          string // WECHAT_PAY_PUBLIC_KEY_ID，带 PUB_KEY_ID_ 前缀时保留
	NotifyURL            string
	RefundNotifyURL      string
	TransferNotifyURL    string
	TransferSceneID      string
	// TransferSceneReportInfos 是与 TransferSceneID 对应的转账场景报备信息；
	// 未配置时真实接口会报“未传入完整且对应的转账场景报备信息”。
	TransferSceneReportInfos []TransferSceneReportInfo
	SubMchID                 string // 服务商模式可选
	ProxyHost                string // 可选，覆盖 gopay 默认域名
	Mock                     bool
	AutoFetchPlatformCert    bool
	// ProfitSharingEnabled 是分账能力开关（默认关闭，按需开启；机构返点默认仍走站内佣金+提现）。
	ProfitSharingEnabled bool
	// RefundWatchdogEnableMock 控制 mock 网关下是否仍启用退款看门狗（默认跳过）。
	RefundWatchdogEnableMock bool

	// Now 可选时钟，测试用；为空时使用 time.Now。
	Now func() time.Time
	// NotifyTimestampTolerance 可选回调时间戳容差；<=0 时使用 DefaultNotifyTimestampTolerance。
	NotifyTimestampTolerance time.Duration
}

// LoadConfigFromEnv 从环境变量读取配置。
// WECHAT_PAY_MOCK=1 时强制启用 mock；真实模式在 NewGateway 中严格校验。
func LoadConfigFromEnv() *Config {
	cfg := &Config{
		MchID:                    envFirst(EnvMchID, LegacyEnvMchID),
		AppID:                    envFirst(EnvAppID, LegacyEnvAppID),
		APIv3Key:                 strings.TrimSpace(os.Getenv(EnvAPIv3Key)),
		MchCertSerialNo:          envFirst(EnvMchCertSerialNo, LegacyEnvMchCertSerialNo),
		MchPrivateKeyPath:        envFirst(EnvMchPrivateKeyPath, LegacyEnvMchPrivateKey),
		PlatformCertPath:         strings.TrimSpace(os.Getenv(EnvPlatformCertPath)),
		PlatformCertSerialNo:     strings.TrimSpace(os.Getenv(EnvPlatformCertSerialNo)),
		PublicKeyPath:            envFirst(EnvPublicKeyFile, LegacyEnvPublicKeyPath),
		PublicKeyID:              strings.TrimSpace(os.Getenv(EnvPublicKeyID)),
		NotifyURL:                strings.TrimSpace(os.Getenv(EnvNotifyURL)),
		RefundNotifyURL:          strings.TrimSpace(os.Getenv(EnvRefundNotifyURL)),
		TransferNotifyURL:        strings.TrimSpace(os.Getenv(EnvTransferNotifyURL)),
		TransferSceneID:          strings.TrimSpace(os.Getenv(EnvTransferSceneID)),
		SubMchID:                 strings.TrimSpace(os.Getenv(EnvSubMchID)),
		ProxyHost:                strings.TrimSpace(os.Getenv(EnvProxyHost)),
		Mock:                     os.Getenv(EnvMock) == "1",
		AutoFetchPlatformCert:    os.Getenv(EnvAutoFetchPlatformCert) == "1",
		ProfitSharingEnabled:     os.Getenv(EnvProfitSharingEnabled) == "1",
		RefundWatchdogEnableMock: os.Getenv(EnvRefundWatchdogEnableMock) == "1",
	}
	return cfg
}

// Validate 校验真实模式必需的配置项；mock 模式无需调用。
func (c *Config) Validate() error {
	if c == nil {
		return fmt.Errorf("%w: 配置为空", ErrNotConfigured)
	}
	var missing []string
	if c.MchID == "" {
		missing = append(missing, EnvMchID)
	}
	if c.AppID == "" {
		missing = append(missing, EnvAppID)
	}
	if c.APIv3Key == "" {
		missing = append(missing, EnvAPIv3Key)
	}
	if c.MchCertSerialNo == "" {
		missing = append(missing, EnvMchCertSerialNo)
	}
	if c.MchPrivateKeyPath == "" {
		missing = append(missing, EnvMchPrivateKeyPath)
	}
	if c.NotifyURL == "" {
		missing = append(missing, EnvNotifyURL)
	}
	if c.RefundNotifyURL == "" {
		missing = append(missing, EnvRefundNotifyURL)
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: 缺少 %s", ErrNotConfigured, strings.Join(missing, ", "))
	}
	if len([]byte(c.APIv3Key)) != DefaultAPIv3KeyLen {
		return fmt.Errorf("%w: %s 必须为 %d 字节", ErrNotConfigured, EnvAPIv3Key, DefaultAPIv3KeyLen)
	}
	if c.PublicKeyPath != "" {
		if c.PublicKeyID == "" {
			return fmt.Errorf("%w: 配置 %s 时必须同时配置 %s", ErrNotConfigured, EnvPublicKeyFile, EnvPublicKeyID)
		}
		return nil
	}
	if c.PlatformCertPath != "" {
		return nil
	}
	if c.AutoFetchPlatformCert {
		return nil
	}
	return fmt.Errorf("%w: 缺少回调验签材料（%s/%s 或 %s=1）", ErrNotConfigured, EnvPublicKeyFile, EnvPlatformCertPath, EnvAutoFetchPlatformCert)
}

// notifyTolerance 返回生效的回调时间戳容差。
func (c *Config) notifyTolerance() time.Duration {
	if c != nil && c.NotifyTimestampTolerance > 0 {
		return c.NotifyTimestampTolerance
	}
	return DefaultNotifyTimestampTolerance
}

// now 返回当前时间（优先使用可注入时钟）。
func (c *Config) now() time.Time {
	if c != nil && c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// parsePlatformCertSerial 从 PEM 证书内容中解析证书序列号（大写十六进制）。
func parsePlatformCertSerial(content []byte) (string, error) {
	rest := content
	for {
		block, remainder := pem.Decode(rest)
		if block == nil {
			break
		}
		rest = remainder
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return "", fmt.Errorf("解析平台证书失败: %w", err)
		}
		return strings.ToUpper(cert.SerialNumber.Text(16)), nil
	}
	return "", fmt.Errorf("平台证书 PEM 中未找到 CERTIFICATE 块，请显式配置 %s", EnvPlatformCertSerialNo)
}
