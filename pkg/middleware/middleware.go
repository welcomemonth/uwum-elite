package middleware

import (
	"log/slog"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/logging"
	"github.com/welcomemonth/uwum-elite/pkg/ratelimit"
	"github.com/welcomemonth/uwum-elite/pkg/validate"
)

// Default 返回 gRPC 服务端通用中间件链：panic 恢复 -> 请求日志 -> 字段行为校验。
func Default(logger *slog.Logger) []kratosmiddleware.Middleware {
	return []kratosmiddleware.Middleware{
		logging.Recovery(logger),
		logging.Middleware(logger),
		validate.Middleware(),
	}
}

// HTTPMiddleware 返回 HTTP 服务端通用中间件链：panic 恢复 -> 字段行为校验。
// HTTP 请求日志统一由 HTTPFilters 里的 AccessFilter 按“一次请求一行”输出，这里不再重复记录。
func HTTPMiddleware(logger *slog.Logger) []kratosmiddleware.Middleware {
	return []kratosmiddleware.Middleware{
		logging.Recovery(logger),
		validate.Middleware(),
	}
}

// HTTPFiltersOptions 汇总 HTTP 过滤器链所需配置。
type HTTPFiltersOptions struct {
	Logger         *slog.Logger
	SlowRequestMs  int64
	AllowedOrigins []string
	RateLimit      ratelimit.Config
}

// HTTPFilters 返回 HTTP 过滤器链：访问日志 -> CORS 校验 -> 登录鉴权 -> 关键接口限流。
// 访问日志放在最外层，确保鉴权/限流拒绝的请求也能记录；CORS 在鉴权之前，
// 保证浏览器预检 OPTIONS 请求不会被鉴权拦截；鉴权在限流之前，
// 限流可读取已注入的管理员身份按账号限流。
func HTTPFilters(opts HTTPFiltersOptions) []kratoshttp.FilterFunc {
	return []kratoshttp.FilterFunc{
		logging.AccessFilter(opts.Logger, logging.AccessOptions{SlowRequestMs: opts.SlowRequestMs}),
		CORSFilter(opts.AllowedOrigins),
		auth.Middleware(),
		ratelimit.MiddlewareWithConfig(opts.RateLimit),
	}
}
