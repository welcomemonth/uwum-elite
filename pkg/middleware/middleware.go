package middleware

import (
	"log/slog"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/middleware/recovery"
	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/logging"
	"github.com/welcomemonth/uwum-elite/pkg/ratelimit"
	"github.com/welcomemonth/uwum-elite/pkg/validate"
)

// Default 返回服务端通用中间件链：panic 恢复 -> 请求日志 -> 字段行为校验。
// HTTP 与 gRPC 服务器共用同一套中间件。
func Default(logger *slog.Logger) []kratosmiddleware.Middleware {
	return []kratosmiddleware.Middleware{
		recovery.Recovery(),
		logging.Middleware(logger),
		validate.Middleware(),
	}
}

// HTTPFilters 返回 HTTP 过滤器链：登录鉴权 -> 关键接口限流。
// 鉴权在前，限流可读取已注入的管理员身份按账号限流。
func HTTPFilters() []kratoshttp.FilterFunc {
	return []kratoshttp.FilterFunc{
		auth.Middleware(),
		ratelimit.Middleware(),
	}
}
