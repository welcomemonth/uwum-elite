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
	if got := len(HTTPFilters()); got != 1 {
		t.Fatalf("HTTPFilters 应包含 1 个过滤器，实际=%d", got)
	}
}
