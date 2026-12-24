package server

import (
	"testing"
	"time"

	"github.com/welcomemonth/uwum-elite/internal/conf"
)

func TestRateLimitConfigFromProto(t *testing.T) {
	// 清空宿主环境中的限流环境变量，避免干扰
	for _, key := range []string{
		"RATE_LIMIT_DISABLED",
		"RATE_LIMIT_ADMIN_LOGIN", "RATE_LIMIT_INSTITUTION_LOGIN", "RATE_LIMIT_USER_LOGIN",
		"RATE_LIMIT_PUBLIC_H5", "RATE_LIMIT_PUBLIC_READ", "RATE_LIMIT_SMS_SEND", "RATE_LIMIT_PHONE_VIEW",
	} {
		t.Setenv(key, "")
	}
	disabled := true
	cfg := rateLimitConfig(&conf.RateLimit{
		Disabled:   &disabled,
		AdminLogin: "5/30s",
		PublicRead: "200/60s",
		PhoneView:  "15/1m",
	})
	if !cfg.Disabled {
		t.Fatal("disabled 应从配置生效")
	}
	if cfg.AdminLogin.Requests != 5 || cfg.AdminLogin.Window != 30*time.Second {
		t.Fatalf("admin_login 配置解析错误: %+v", cfg.AdminLogin)
	}
	if cfg.PublicRead.Requests != 200 || cfg.PublicRead.Window != time.Minute {
		t.Fatalf("public_read 配置解析错误: %+v", cfg.PublicRead)
	}
	if cfg.PhoneView.Requests != 15 || cfg.PhoneView.Window != time.Minute {
		t.Fatalf("phone_view 配置解析错误: %+v", cfg.PhoneView)
	}
	// 未配置项保留默认值
	if cfg.InstitutionLogin.Requests != 30 {
		t.Fatalf("未配置项应保留默认值: %+v", cfg.InstitutionLogin)
	}
}

func TestCORSAllowedOrigins(t *testing.T) {
	prod := &conf.App{Env: "prod"}
	origins := corsAllowedOrigins(&conf.Server{
		DashboardBaseUrl: "https://admin.example.com/",
		PublicBaseUrl:    "https://elite.example.com",
		WebsiteBaseUrl:   "https://www.example.com",
	}, prod)
	if len(origins) != 3 {
		t.Fatalf("应解析 3 个前端域名，实际=%v", origins)
	}
	devOrigins := corsAllowedOrigins(&conf.Server{
		DashboardBaseUrl: "https://admin.example.com/",
		PublicBaseUrl:    "https://elite.example.com",
		WebsiteBaseUrl:   "https://www.example.com",
	}, &conf.App{Env: "dev"})
	if len(devOrigins) != 11 {
		t.Fatalf("dev 环境应额外包含本地 Vite 端口与 Swagger UI 端口，实际=%v", devOrigins)
	}
}
