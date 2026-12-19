// Package sms 提供可复用的短信发送能力（阿里云短信 + 本地 mock），
// 供通知派发与后续抽签等业务场景直接调用，不依赖 internal 包。
package sms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// 环境变量名；仓库只提供 .env.example，不提交真实密钥。
const (
	EnvAccessKeyID     = "SMS_ACCESS_KEY_ID"
	EnvAccessKeySecret = "SMS_ACCESS_KEY_SECRET"
	EnvSignName        = "SMS_SIGN_NAME"
	EnvMock            = "SMS_MOCK"
)

const (
	// DefaultEndpoint 是阿里云短信 API 默认地址。
	DefaultEndpoint = "https://dysmsapi.aliyuncs.com/"
	// DefaultTimeout 是默认 HTTP 超时。
	DefaultTimeout = 5 * time.Second
	// MockFailTemplate 是 mock 模式约定的失败模板码。
	MockFailTemplate = "mock_fail"
)

var (
	// ErrNotConfigured 表示短信通道未配置（三项密钥均缺失，能力关闭）。
	ErrNotConfigured = errors.New("sms: 未配置短信通道")
	// ErrPartialConfig 表示三项密钥只配置了 1-2 项。
	ErrPartialConfig = errors.New("sms: 短信配置不完整")
	// ErrInvalidRequest 表示发送请求不合法。
	ErrInvalidRequest = errors.New("sms: 请求不合法")
	// ErrSendFailed 表示短信服务商返回失败。
	ErrSendFailed = errors.New("sms: 发送失败")
)

var phonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// Config 汇总短信通道配置。
type Config struct {
	AccessKeyID     string
	AccessKeySecret string
	SignName        string
	// Mock 为 true 时使用本地 mock 发送器（不调用阿里云）。
	Mock bool
	// Endpoint 可选，默认 DefaultEndpoint；主要用于测试替换地址。
	Endpoint string
	// HTTPClient 可选，默认 5s 超时客户端。
	HTTPClient *http.Client
	// Now 可选时钟，测试用。
	Now func() time.Time
	// Logger 可选日志器，默认 slog.Default()。
	Logger *slog.Logger
}

// LoadConfigFromEnv 从环境变量读取短信配置。
func LoadConfigFromEnv() *Config {
	return &Config{
		AccessKeyID:     strings.TrimSpace(os.Getenv(EnvAccessKeyID)),
		AccessKeySecret: strings.TrimSpace(os.Getenv(EnvAccessKeySecret)),
		SignName:        strings.TrimSpace(os.Getenv(EnvSignName)),
		Mock:            os.Getenv(EnvMock) == "1",
	}
}

// Configured 判断阿里云三项必填配置是否齐全且未处于 mock 模式。
func (c *Config) Configured() bool {
	if c == nil || c.Mock {
		return false
	}
	return strings.TrimSpace(c.AccessKeyID) != "" &&
		strings.TrimSpace(c.AccessKeySecret) != "" &&
		strings.TrimSpace(c.SignName) != ""
}

// Validate 校验配置：Mock 模式直接通过；三项全空返回 ErrNotConfigured（能力关闭）；
// 只配置 1-2 项返回 ErrPartialConfig（启动失败）。
func (c *Config) Validate() error {
	if c == nil {
		return ErrNotConfigured
	}
	if c.Mock {
		return nil
	}
	count := 0
	if strings.TrimSpace(c.AccessKeyID) != "" {
		count++
	}
	if strings.TrimSpace(c.AccessKeySecret) != "" {
		count++
	}
	if strings.TrimSpace(c.SignName) != "" {
		count++
	}
	if count == 0 {
		return ErrNotConfigured
	}
	if count < 3 {
		return fmt.Errorf("%w: %s / %s / %s 必须同时配置", ErrPartialConfig, EnvAccessKeyID, EnvAccessKeySecret, EnvSignName)
	}
	return nil
}

// Request 是单条短信发送请求。
type Request struct {
	Phone    string
	Template string
	// Params 映射到模板变量（JSON 序列化为 TemplateParam）。
	Params map[string]string
	// Scene / TargetType / TargetID 仅用于 mock 结构化日志与调用方追踪。
	Scene      string
	TargetType string
	TargetID   string
}

// Validate 校验发送请求基础字段。
func (r *Request) Validate() error {
	if r == nil {
		return fmt.Errorf("%w: 请求不能为空", ErrInvalidRequest)
	}
	phone := strings.TrimSpace(r.Phone)
	if phone == "" || !phonePattern.MatchString(phone) {
		return fmt.Errorf("%w: 手机号格式不合法", ErrInvalidRequest)
	}
	return nil
}

// Sender 是短信发送通道。
type Sender interface {
	Send(ctx context.Context, req *Request) error
}

func loggerOf(cfg *Config) *slog.Logger {
	if cfg != nil && cfg.Logger != nil {
		return cfg.Logger
	}
	return slog.Default()
}

// New 按配置创建发送器：
//   - Mock=true 或三项密钥均未配置：返回 mock 发送器；
//   - 三项密钥齐全：返回阿里云短信发送器；
//   - 只配置部分密钥：返回 ErrPartialConfig。
func New(cfg *Config) (Sender, error) {
	if cfg == nil {
		cfg = LoadConfigFromEnv()
	}
	if err := cfg.Validate(); err != nil {
		if errors.Is(err, ErrNotConfigured) {
			return &mockSender{logger: loggerOf(cfg)}, nil
		}
		return nil, err
	}
	if cfg.Mock || !cfg.Configured() {
		return &mockSender{logger: loggerOf(cfg)}, nil
	}
	return newAliyunSender(cfg), nil
}

// NewFromEnv 读取环境变量并创建发送器。
func NewFromEnv() (Sender, error) {
	return New(LoadConfigFromEnv())
}

// templateParamJSON 将模板变量编码为 JSON（空参数返回 "{}"）。
func templateParamJSON(params map[string]string) (string, error) {
	if len(params) == 0 {
		return "{}", nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return "", fmt.Errorf("%w: 模板参数序列化失败: %v", ErrInvalidRequest, err)
	}
	return string(raw), nil
}
