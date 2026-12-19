package logging

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

func TestNewIncludesServiceFields(t *testing.T) {
	var buf bytes.Buffer
	logger := New(Options{
		ServiceID: "host-1", ServiceName: "uwum", ServiceVersion: "v1",
		Level: slog.LevelInfo, Output: &buf,
	})
	logger.Info("hello")
	out := buf.String()
	for _, want := range []string{"service.id=host-1", "service.name=uwum", "service.version=v1", "msg=hello"} {
		if !strings.Contains(out, want) {
			t.Fatalf("日志缺少 %q: %s", want, out)
		}
	}
}

func TestMiddlewareLogsSuccessAndError(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	mw := Middleware(logger)

	okHandler := mw(func(context.Context, any) (any, error) { return "ok", nil })
	if reply, err := okHandler(context.Background(), nil); err != nil || reply != "ok" {
		t.Fatalf("正常调用返回异常: reply=%v err=%v", reply, err)
	}
	if out := buf.String(); !strings.Contains(out, "msg=request") || !strings.Contains(out, "duration=") {
		t.Fatalf("成功请求日志异常: %s", out)
	}

	buf.Reset()
	errHandler := mw(func(context.Context, any) (any, error) { return nil, errors.New("boom") })
	if _, err := errHandler(context.Background(), nil); err == nil {
		t.Fatal("应透传业务错误")
	}
	if out := buf.String(); !strings.Contains(out, "msg=\"request failed\"") || !strings.Contains(out, "error=boom") {
		t.Fatalf("失败请求日志异常: %s", out)
	}
}
