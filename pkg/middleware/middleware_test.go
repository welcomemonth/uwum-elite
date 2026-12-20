package middleware

import (
	"bytes"
	"log/slog"
	"testing"
)

func TestMiddlewareChains(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if got := len(Default(logger)); got != 3 {
		t.Fatalf("gRPC 默认中间件应为 3 个，实际=%d", got)
	}
	if got := len(HTTPMiddleware(logger)); got != 2 {
		t.Fatalf("HTTP 中间件应为 2 个（恢复 + 校验，访问日志由过滤器负责），实际=%d", got)
	}
	if got := len(HTTPFilters(HTTPFiltersOptions{Logger: logger, SlowRequestMs: 500})); got != 4 {
		t.Fatalf("HTTP 过滤器应为 4 个（访问日志 + CORS + 鉴权 + 限流），实际=%d", got)
	}
}
