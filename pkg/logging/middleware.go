package logging

import (
	"context"
	"log/slog"
	"time"

	kratosmiddleware "github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
)

// Middleware 返回通用的服务端请求日志中间件（HTTP 与 gRPC 共用）。
// 记录操作名、传输类型、耗时与错误信息。
func Middleware(logger *slog.Logger) kratosmiddleware.Middleware {
	if logger == nil {
		logger = slog.Default()
	}
	return func(handler kratosmiddleware.Handler) kratosmiddleware.Handler {
		return func(ctx context.Context, req any) (any, error) {
			start := time.Now()
			reply, err := handler(ctx, req)
			attrs := []any{slog.String("duration", time.Since(start).String())}
			if tr, ok := transport.FromServerContext(ctx); ok {
				attrs = append(attrs,
					slog.String("kind", tr.Kind().String()),
					slog.String("operation", tr.Operation()),
				)
			}
			if err != nil {
				attrs = append(attrs, slog.String("error", err.Error()))
				logger.ErrorContext(ctx, "request failed", attrs...)
			} else {
				logger.InfoContext(ctx, "request", attrs...)
			}
			return reply, err
		}
	}
}
