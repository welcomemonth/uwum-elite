package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCORSFilter(t *testing.T) {
	allowed := []string{
		"https://admin.example.com/",
		"https://elite.example.com",
		"https://www.example.com",
	}
	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusOK)
	})
	handler := CORSFilter(allowed)(next)

	t.Run("无 Origin 放行（小程序/回调/服务端调用）", func(t *testing.T) {
		nextCalled = false
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/orders", nil))
		if !nextCalled || rec.Code != http.StatusOK {
			t.Fatalf("应放行无 Origin 请求: called=%v code=%d", nextCalled, rec.Code)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("无 Origin 不应设置 CORS 响应头")
		}
	})

	t.Run("白名单 Origin 放行并回写响应头", func(t *testing.T) {
		nextCalled = false
		req := httptest.NewRequest(http.MethodGet, "/v1/events", nil)
		req.Header.Set("Origin", "https://admin.example.com")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if !nextCalled || rec.Code != http.StatusOK {
			t.Fatalf("白名单 Origin 应放行: called=%v code=%d", nextCalled, rec.Code)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://admin.example.com" {
			t.Fatalf("ACAO=%q", got)
		}
		if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
			t.Fatalf("ACAC=%q", got)
		}
		if rec.Header().Get("Vary") != "Origin" {
			t.Fatalf("Vary=%q", rec.Header().Get("Vary"))
		}
	})

	t.Run("非白名单 Origin 拒绝 403", func(t *testing.T) {
		nextCalled = false
		req := httptest.NewRequest(http.MethodGet, "/v1/events", nil)
		req.Header.Set("Origin", "https://evil.example.com")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if nextCalled {
			t.Fatal("非白名单 Origin 不应进入后续处理")
		}
		if rec.Code != http.StatusForbidden {
			t.Fatalf("应返回 403，实际=%d", rec.Code)
		}
	})

	t.Run("OPTIONS 预检直接返回 204", func(t *testing.T) {
		nextCalled = false
		req := httptest.NewRequest(http.MethodOptions, "/v1/orders", nil)
		req.Header.Set("Origin", "https://elite.example.com")
		req.Header.Set("Access-Control-Request-Headers", "content-type, authorization")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if nextCalled {
			t.Fatal("预检请求不应进入后续处理")
		}
		if rec.Code != http.StatusNoContent {
			t.Fatalf("预检应返回 204，实际=%d", rec.Code)
		}
		if rec.Header().Get("Access-Control-Allow-Methods") == "" ||
			rec.Header().Get("Access-Control-Allow-Headers") != "content-type, authorization" {
			t.Fatalf("预检响应头缺失: %v", rec.Header())
		}
	})
}
