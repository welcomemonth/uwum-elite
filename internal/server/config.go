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

// corsAllowedOrigins 从配置的前端访问地址派生 CORS 白名单。
// app.env=dev 时额外允许本地 Vite 调试端口（5173 后台 / 5174 门户 / 5176 官网）与本地 Swagger UI（8081）。
func corsAllowedOrigins(c *conf.Server, app *conf.App) []string {
	raw := []string{}
	if c != nil {
		raw = append(raw,
			c.GetDashboardBaseUrl(),
			c.GetPublicBaseUrl(),
			c.GetWebsiteBaseUrl(),
			c.GetAdminBaseUrl(),
			c.GetInstitutionBaseUrl(),
			c.GetH5BaseUrl(),
		)
	}
	env := ""
	if app != nil {
		env = strings.ToLower(strings.TrimSpace(app.GetEnv()))
	}
	if env == "dev" {
		raw = append(raw,
			"http://localhost:5173", "http://localhost:5174", "http://localhost:5176", "http://localhost:8081",
			"http://127.0.0.1:5173", "http://127.0.0.1:5174", "http://127.0.0.1:5176", "http://127.0.0.1:8081",
		)
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		item = strings.TrimRight(strings.TrimSpace(item), "/")
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}
