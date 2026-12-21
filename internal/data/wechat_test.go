package data

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/go-kratos/kratos/v3/errors"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
)

func TestWechatProvider_GetPhoneNumber_CachesTokenAndRetriesInvalidToken(t *testing.T) {
	var tokenCalls int32
	var phoneCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/token":
			n := atomic.AddInt32(&tokenCalls, 1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "token-" + string(rune('0'+n)),
				"expires_in":   7200,
			})
		case "/wxa/business/getuserphonenumber":
			n := atomic.AddInt32(&phoneCalls, 1)
			if n == 1 {
				// 首次用旧 token 调用返回 42001，触发强制刷新重试
				_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 42001, "errmsg": "access_token expired"})
				return
			}
			if got := r.URL.Query().Get("access_token"); got != "token-2" {
				t.Errorf("重试应使用刷新后的 token，实际=%q", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errcode":    0,
				"phone_info": map[string]any{"phoneNumber": "13800138000", "purePhoneNumber": "13800138000"},
			})
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	p := &wechatProvider{
		appID: "wxapp", secret: "secret",
		client: srv.Client(), baseURL: srv.URL,
		used: make(map[string]struct{}),
	}

	phone, err := p.GetPhoneNumber(context.Background(), "code-1")
	if err != nil || phone != "13800138000" {
		t.Fatalf("获取手机号失败: phone=%q err=%v", phone, err)
	}
	if tokenCalls != 2 || phoneCalls != 2 {
		t.Fatalf("应获取两次 token 并重试一次手机号接口，实际 token=%d phone=%d", tokenCalls, phoneCalls)
	}

	// 再次调用应复用缓存的 token-2，不再请求 token 接口
	phone, err = p.GetPhoneNumber(context.Background(), "code-2")
	if err != nil || phone != "13800138000" {
		t.Fatalf("缓存 token 调用失败: phone=%q err=%v", phone, err)
	}
	if tokenCalls != 2 {
		t.Fatalf("第二次调用不应重新获取 token，实际 tokenCalls=%d", tokenCalls)
	}
}

func TestWechatProvider_GetPhoneNumber_InvalidCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cgi-bin/token" {
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "token-1", "expires_in": 7200})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 40029, "errmsg": "invalid code"})
	}))
	defer srv.Close()

	p := &wechatProvider{
		appID: "wxapp", secret: "secret",
		client: srv.Client(), baseURL: srv.URL,
		used: make(map[string]struct{}),
	}
	if _, err := p.GetPhoneNumber(context.Background(), "bad-code"); errors.Reason(err) != errors.Reason(userbiz.ErrWechatCodeInvalid) {
		t.Fatalf("40029 应映射为 ErrWechatCodeInvalid，实际=%v", err)
	}
}
