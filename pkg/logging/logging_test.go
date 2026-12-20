package logging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestParseLevelAndFormat(t *testing.T) {
	if lv, err := ParseLevel(""); err != nil || lv != slog.LevelInfo {
		t.Fatalf("默认级别应为 info: lv=%v err=%v", lv, err)
	}
	if lv, err := ParseLevel("debug"); err != nil || lv != slog.LevelDebug {
		t.Fatalf("debug 解析失败: lv=%v err=%v", lv, err)
	}
	if lv, err := ParseLevel("warn"); err != nil || lv != slog.LevelWarn {
		t.Fatalf("warn 解析失败: lv=%v err=%v", lv, err)
	}
	if lv, err := ParseLevel("ERROR"); err != nil || lv != slog.LevelError {
		t.Fatalf("error 解析失败: lv=%v err=%v", lv, err)
	}
	if _, err := ParseLevel("verbose"); err == nil {
		t.Fatal("非法级别应返回错误")
	}
	if f, err := ParseFormat(""); err != nil || f != FormatJSON {
		t.Fatalf("默认格式应为 json: f=%q err=%v", f, err)
	}
	if f, err := ParseFormat("console"); err != nil || f != FormatConsole {
		t.Fatalf("console 解析失败: f=%q err=%v", f, err)
	}
	if _, err := ParseFormat("xml"); err == nil {
		t.Fatal("非法格式应返回错误")
	}
}

func TestNewIncludesServiceFields(t *testing.T) {
	var buf bytes.Buffer
	logger := New(Options{
		ServiceID: "host-1", ServiceName: "uwum", ServiceVersion: "v1",
		Level: slog.LevelInfo, Format: FormatConsole, Output: &buf,
	})
	logger.Info("hello")
	out := buf.String()
	for _, want := range []string{"service.id=host-1", "service.name=uwum", "service.version=v1", "msg=hello"} {
		if !strings.Contains(out, want) {
			t.Fatalf("日志缺少 %q: %s", want, out)
		}
	}
}

func TestNewJSONAndContextAttrs(t *testing.T) {
	var buf bytes.Buffer
	logger := New(Options{
		ServiceID: "host-1", ServiceName: "uwum", Level: slog.LevelInfo, Format: FormatJSON, Output: &buf,
	})
	ctx := WithRequestID(context.Background(), "req-123")
	logger.InfoContext(ctx, "hello", slog.String("event", "demo.event"))
	var rec map[string]any
	if err := json.Unmarshal(buf.Bytes(), &rec); err != nil {
		t.Fatalf("输出不是合法 JSON: %v: %s", err, buf.String())
	}
	if rec["msg"] != "hello" || rec["request_id"] != "req-123" || rec["event"] != "demo.event" {
		t.Fatalf("JSON 字段不符合预期: %+v", rec)
	}
	if rec["level"] != "INFO" || rec["service.name"] != "uwum" {
		t.Fatalf("JSON 元数据不符合预期: %+v", rec)
	}
	if RequestID(ctx) != "req-123" {
		t.Fatalf("RequestID 读取失败: %q", RequestID(ctx))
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

func TestAccessFilterOneLineWithFields(t *testing.T) {
	var buf bytes.Buffer
	logger := New(Options{ServiceName: "uwum", Level: slog.LevelDebug, Format: FormatJSON, Output: &buf})

	filter := AccessFilter(logger, AccessOptions{SlowRequestMs: 500})
	handler := filter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		SetActor(r.Context(), slog.String("admin_id", "admin-1"), slog.String("admin_role", "admin"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))

	req := httptest.NewRequest(http.MethodPost, "/v1/orders", strings.NewReader(`{"a":1}`))
	req.RemoteAddr = "10.0.0.8:5000"
	req.Header.Set("X-Real-IP", "203.0.113.7")
	req.Header.Set("X-Request-ID", "client-req-1")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Header().Get("X-Request-ID") != "client-req-1" {
		t.Fatalf("响应头应回传 X-Request-ID: %q", rec.Header().Get("X-Request-ID"))
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("一次请求应只输出一行访问日志，实际 %d 行: %s", len(lines), buf.String())
	}
	var logRec map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &logRec); err != nil {
		t.Fatalf("访问日志不是合法 JSON: %v: %s", err, lines[0])
	}
	if logRec["msg"] != "http.access" || logRec["level"] != "INFO" {
		t.Fatalf("msg/level 不符: %+v", logRec)
	}
	for k, want := range map[string]any{
		"request_id": "client-req-1",
		"method":     "POST",
		"path":       "/v1/orders",
		"status":     float64(201),
		"client_ip":  "203.0.113.7",
		"admin_id":   "admin-1",
		"admin_role": "admin",
		"req_bytes":  float64(7),
		"resp_bytes": float64(11),
	} {
		if got := logRec[k]; got != want {
			t.Fatalf("字段 %s 期望 %v 实际 %v (%+v)", k, want, got, logRec)
		}
	}
	if _, ok := logRec["latency_ms"]; !ok {
		t.Fatalf("缺少 latency_ms: %+v", logRec)
	}
	if _, ok := logRec["slow"]; ok {
		t.Fatalf("未超阈值不应带 slow: %+v", logRec)
	}
}

func TestAccessFilterLevelsAndMasking(t *testing.T) {
	var buf bytes.Buffer
	logger := New(Options{ServiceName: "uwum", Level: slog.LevelDebug, Format: FormatJSON, Output: &buf})
	filter := AccessFilter(logger, AccessOptions{SlowRequestMs: 0})

	cases := []struct {
		name      string
		method    string
		path      string
		status    int
		wantLevel string
		wantPath  string
	}{
		{"4xx 记为 warn", http.MethodGet, "/v1/orders/1", http.StatusNotFound, "WARN", "/v1/orders/1"},
		{"5xx 记为 error", http.MethodGet, "/v1/orders/1", http.StatusInternalServerError, "ERROR", "/v1/orders/1"},
		{"抽签 token 打码", http.MethodGet, "/h5/lottery/secret-token/lookup", http.StatusOK, "INFO", "/h5/lottery/***/lookup"},
		{"音频核对 token 打码", http.MethodGet, "/h5/audio-review/abc123", http.StatusOK, "INFO", "/h5/audio-review/***"},
		{"静态资源降为 debug", http.MethodGet, "/static/materials/1.jpg", http.StatusOK, "DEBUG", "/static/materials/1.jpg"},
		{"OPTIONS 降为 debug", http.MethodOptions, "/v1/orders", http.StatusNoContent, "DEBUG", "/v1/orders"},
	}

	for _, tc := range cases {
		buf.Reset()
		handler := filter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
		}))
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tc.method, tc.path, nil))
		var rec map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
			t.Fatalf("%s: 日志解析失败: %v (%s)", tc.name, err, buf.String())
		}
		if rec["level"] != tc.wantLevel {
			t.Fatalf("%s: level 期望 %s 实际 %v", tc.name, tc.wantLevel, rec["level"])
		}
		if rec["path"] != tc.wantPath {
			t.Fatalf("%s: path 期望 %s 实际 %v", tc.name, tc.wantPath, rec["path"])
		}
	}

	// info 级别下静默请求不输出
	buf.Reset()
	infoLogger := New(Options{ServiceName: "uwum", Level: slog.LevelInfo, Format: FormatJSON, Output: &buf})
	infoFilter := AccessFilter(infoLogger, AccessOptions{})
	infoFilter(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })).
		ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/static/a.png", nil))
	if buf.Len() != 0 {
		t.Fatalf("info 级别下静态资源不应输出: %s", buf.String())
	}
}

func TestRecoveryLogsPanicWithoutRequest(t *testing.T) {
	var buf bytes.Buffer
	logger := New(Options{ServiceName: "uwum", Level: slog.LevelError, Format: FormatJSON, Output: &buf})
	mw := Recovery(logger)
	handler := mw(func(ctx context.Context, req any) (any, error) {
		panic("boom")
	})
	_, err := handler(context.Background(), map[string]string{"phone": "13800000000"})
	if err == nil {
		t.Fatal("panic 应返回 500 错误")
	}
	var rec map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &rec); err != nil {
		t.Fatalf("panic 日志解析失败: %v (%s)", err, buf.String())
	}
	if rec["msg"] != "http.panic" || rec["level"] != "ERROR" {
		t.Fatalf("panic 日志字段不符: %+v", rec)
	}
	if _, ok := rec["stack"]; !ok {
		t.Fatalf("panic 日志缺少 stack: %+v", rec)
	}
	if strings.Contains(buf.String(), "13800000000") {
		t.Fatalf("panic 日志不应包含请求内容: %s", buf.String())
	}
}
