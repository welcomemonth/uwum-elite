package middleware

import (
	"bytes"
	"log/slog"
	"testing"
)

func TestDefaultMiddlewareChain(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	if got := len(Default(logger)); got != 3 {
		t.Fatalf("Default 应包含 3 个中间件，实际=%d", got)
	}
	if got := len(HTTPFilters()); got != 2 {
		t.Fatalf("HTTPFilters 应包含 2 个过滤器（鉴权 + 限流），实际=%d", got)
	}
}
