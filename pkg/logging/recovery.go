package logging

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"

	"github.com/go-kratos/kratos/v3/errors"
	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
)

// ErrUnknownRequest 是未捕获 panic 统一返回的错误。
var ErrUnknownRequest = errors.InternalServer("UNKNOWN", "unknown request error")

// Recovery 返回 panic 恢复中间件：仅记录错误摘要与堆栈（msg="http.panic"），
// 不记录请求体，避免把手机号、证件号等敏感信息写入日志。
func Recovery(logger *slog.Logger) kratosmiddleware.Middleware {
	if logger == nil {
		logger = slog.Default()
	}
	return func(handler kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, req any) (reply any, err error) {
			defer func() {
				if rec := recover(); rec != nil {
					buf := make([]byte, 64<<10)
					n := runtime.Stack(buf, false)
					logger.LogAttrs(ctx, slog.LevelError, "http.panic",
						slog.String("error", fmt.Sprint(rec)),
						slog.String("stack", string(buf[:n])),
					)
					err = ErrUnknownRequest
				}
			}()
			return handler(ctx, req)
		}
	}
}
