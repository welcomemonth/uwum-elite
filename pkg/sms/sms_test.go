package sms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func clearSMSEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{EnvAccessKeyID, EnvAccessKeySecret, EnvSignName, EnvMock} {
		t.Setenv(key, "")
	}
}

func TestConfigLoadValidateAndNew(t *testing.T) {
	clearSMSEnv(t)
	t.Setenv(EnvAccessKeyID, " ak ")
	t.Setenv(EnvAccessKeySecret, "sk")
	t.Setenv(EnvSignName, "优舞盟")
	t.Setenv(EnvMock, "1")
	cfg := LoadConfigFromEnv()
	if cfg.AccessKeyID != "ak" || cfg.AccessKeySecret != "sk" || cfg.SignName != "优舞盟" || !cfg.Mock {
		t.Fatalf("环境变量读取异常: %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("mock 配置应通过校验: %v", err)
	}
	if _, err := New(cfg); err != nil {
		t.Fatalf("mock 模式创建失败: %v", err)
	}

	// 三项全空：能力关闭（返回 ErrNotConfigured），New 回退 mock
	clearSMSEnv(t)
	cfg = LoadConfigFromEnv()
	if err := cfg.Validate(); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("全空应返回 ErrNotConfigured，实际=%v", err)
	}
	sender, err := New(cfg)
	if err != nil || sender == nil {
		t.Fatalf("全空应回退 mock 发送器: sender=%v err=%v", sender, err)
	}

	// 部分密钥：配置校验失败，New 返回错误
	t.Setenv(EnvAccessKeyID, "ak")
	cfg = LoadConfigFromEnv()
	if err := cfg.Validate(); !errors.Is(err, ErrPartialConfig) {
		t.Fatalf("部分配置应返回 ErrPartialConfig，实际=%v", err)
	}
	if _, err := New(cfg); !errors.Is(err, ErrPartialConfig) {
		t.Fatalf("部分配置创建应返回 ErrPartialConfig，实际=%v", err)
	}
	if _, err := NewFromEnv(); !errors.Is(err, ErrPartialConfig) {
		t.Fatalf("NewFromEnv 部分配置应返回 ErrPartialConfig，实际=%v", err)
	}
}

func TestMockSenderSendAndMaskLog(t *testing.T) {
	var buf syncBuffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	sender, err := New(&Config{Mock: true, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := sender.Send(ctx, &Request{
		Phone: "13800138000", Template: "SMS_1", Scene: "lottery_remind",
		TargetType: "lottery_entry", TargetID: "entry-1",
	}); err != nil {
		t.Fatalf("mock 发送失败: %v", err)
	}
	if err := sender.Send(ctx, &Request{Phone: "13800138000", Template: MockFailTemplate}); !errors.Is(err, ErrSendFailed) {
		t.Fatalf("mock_fail 应返回 ErrSendFailed，实际=%v", err)
	}
	if err := sender.Send(ctx, &Request{Phone: "12345", Template: "SMS_1"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("非法手机号应返回 ErrInvalidRequest，实际=%v", err)
	}
	if err := sender.Send(ctx, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("nil 请求应返回 ErrInvalidRequest，实际=%v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "msg=sms.mock") || !strings.Contains(out, "template=SMS_1") {
		t.Fatalf("mock 日志异常: %s", out)
	}
	if strings.Contains(out, "13800138000") || !strings.Contains(out, "138****8000") {
		t.Fatalf("mock 日志应脱敏手机号: %s", out)
	}
}

func TestAliyunSenderRequestSigningAndTemplateParam(t *testing.T) {
	var mu sync.Mutex
	var gotQuery url.Values
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotQuery = r.URL.Query()
		mu.Unlock()
		_, _ = io.WriteString(w, `{"Code":"OK","Message":"OK","RequestId":"req-1"}`)
	}))
	defer server.Close()

	fixed := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	sender, err := New(&Config{
		AccessKeyID: "ak", AccessKeySecret: "sk", SignName: "优舞盟",
		Endpoint: server.URL, Now: func() time.Time { return fixed },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := sender.Send(ctx, &Request{
		Phone: "13800138000", Template: "SMS_2027",
		Params: map[string]string{"name": "张三", "event": "2027 国舞菁英"},
	}); err != nil {
		t.Fatalf("阿里云发送失败: %v", err)
	}
	mu.Lock()
	q := gotQuery
	mu.Unlock()
	if q.Get("Action") != "SendSms" || q.Get("TemplateCode") != "SMS_2027" ||
		q.Get("PhoneNumbers") != "13800138000" || q.Get("SignName") != "优舞盟" ||
		q.Get("AccessKeyId") != "ak" || q.Get("Timestamp") != "2027-01-02T03:04:05Z" {
		t.Fatalf("阿里云请求参数异常: %v", q)
	}
	var params map[string]string
	if err := json.Unmarshal([]byte(q.Get("TemplateParam")), &params); err != nil {
		t.Fatalf("TemplateParam 不是合法 JSON: %q err=%v", q.Get("TemplateParam"), err)
	}
	if params["name"] != "张三" || params["event"] != "2027 国舞菁英" {
		t.Fatalf("TemplateParam 变量异常: %+v", params)
	}
	if q.Get("Signature") == "" || q.Get("SignatureMethod") != "HMAC-SHA1" {
		t.Fatalf("缺少签名参数: %v", q)
	}

	// 空参数 -> {}
	if err := sender.Send(ctx, &Request{Phone: "13800138000", Template: "SMS_EMPTY"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if got := gotQuery.Get("TemplateParam"); got != "{}" {
		mu.Unlock()
		t.Fatalf("空模板参数应为 {}，实际=%q", got)
	}
	mu.Unlock()

	// 空模板应返回 ErrInvalidRequest
	if err := sender.Send(ctx, &Request{Phone: "13900139000", Template: ""}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("空模板应返回 ErrInvalidRequest，实际=%v", err)
	}
}

func TestAliyunSenderNonOKAndHTTPError(t *testing.T) {
	status := http.StatusOK
	payload := `{"Code":"isv.BUSINESS_LIMIT_CONTROL","Message":"限流"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, payload)
	}))
	defer server.Close()
	sender := newAliyunSender(&Config{AccessKeyID: "ak", AccessKeySecret: "sk", SignName: "x", Endpoint: server.URL})
	err := sender.Send(context.Background(), &Request{Phone: "13800138000", Template: "SMS_1"})
	if !errors.Is(err, ErrSendFailed) || !strings.Contains(err.Error(), "BUSINESS_LIMIT_CONTROL") {
		t.Fatalf("业务错误应映射 ErrSendFailed，实际=%v", err)
	}
	status = http.StatusInternalServerError
	payload = `internal`
	err = sender.Send(context.Background(), &Request{Phone: "13800138000", Template: "SMS_1"})
	if !errors.Is(err, ErrSendFailed) {
		t.Fatalf("HTTP 500 应返回 ErrSendFailed，实际=%v", err)
	}
}
