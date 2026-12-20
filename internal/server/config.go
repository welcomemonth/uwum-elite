package server

import (
	"strings"

	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/pkg/ratelimit"
)

// rateLimitConfig 合并限流配置：先取默认值与环境变量（兼容旧部署），再应用 config.yaml 覆盖。
func rateLimitConfig(c *conf.RateLimit) ratelimit.Config {
	cfg := ratelimit.ConfigFromEnv()
	if c == nil {
		return cfg
	}
	if c.Disabled != nil {
		cfg.Disabled = *c.Disabled
	}
	apply := func(dst *ratelimit.Limit, raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		if requests, window, ok := ratelimit.ParseLimit(raw, dst.Window); ok {
			dst.Requests = requests
			dst.Window = window
		}
	}
	apply(&cfg.AdminLogin, c.GetAdminLogin())
	apply(&cfg.InstitutionLogin, c.GetInstitutionLogin())
	apply(&cfg.UserLogin, c.GetUserLogin())
	apply(&cfg.PublicH5, c.GetPublicH5())
	apply(&cfg.PublicRead, c.GetPublicRead())
	apply(&cfg.SMSSend, c.GetSmsSend())
	apply(&cfg.PhoneView, c.GetPhoneView())
	return cfg
}
