package wechatpay

import (
	"errors"
	"fmt"
	"os"
)

// NewGateway 按配置创建网关：cfg.Mock=true 返回 MockGateway，否则严格校验并返回 RealGateway。
func NewGateway(cfg *Config) (Gateway, error) {
	if cfg == nil {
		return nil, fmt.Errorf("%w: 配置为空", ErrNotConfigured)
	}
	if cfg.Mock {
		return NewMockGateway(cfg), nil
	}
	return NewRealGateway(cfg)
}

// NewGatewayFromEnv 从环境变量读取配置并创建网关。
//
// 兼容系统 API 文档口径：
//   - WECHAT_PAY_MOCK=1 强制 mock；
//   - APP_ENV=dev 且真实支付材料缺失/不可读时回退 mock；
//   - APP_ENV=prod 不会回退 mock，配置缺失直接返回错误。
func NewGatewayFromEnv() (Gateway, error) {
	cfg := LoadConfigFromEnv()
	gw, err := NewGateway(cfg)
	if err != nil && !cfg.Mock && os.Getenv("APP_ENV") == "dev" && errors.Is(err, ErrNotConfigured) {
		return NewMockGateway(cfg), nil
	}
	return gw, err
}
