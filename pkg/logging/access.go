package logging

import (
	"bufio"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// AccessOptions 描述 HTTP 访问日志配置。
type AccessOptions struct {
	// SlowRequestMs 是慢请求阈值（毫秒），<=0 表示不标记慢请求。
	SlowRequestMs int64
}

// AccessFilter 返回 HTTP 访问日志过滤器。
// 每个请求只输出一行 msg="http.access"：记录状态码、耗时、路径（脱敏）、
// 请求 ID 与认证身份；4xx 记 warn、5xx 记 error、慢请求记 warn（slow=true），
// 静态资源/OPTIONS/健康检查等降噪请求在 2xx/3xx 时降为 debug。
// 本过滤器应放在过滤器链最外层，保证鉴权/限流拒绝的请求也能被记录。
func AccessFilter(logger *slog.Logger, opts AccessOptions) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	slowThreshold := time.Duration(opts.SlowRequestMs) * time.Millisecond
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rid := sanitizeRequestID(r.Header.Get("X-Request-ID"))
			if rid == "" {
				rid = uuid.NewString()
			}
			w.Header().Set("X-Request-ID", rid)

			state := &actorState{}
			ctx := withActorState(r.Context(), state)
			ctx = WithRequestID(ctx, rid)
			r = r.WithContext(ctx)

			sw := &statusWriter{ResponseWriter: w}
			start := time.Now()
			next.ServeHTTP(sw, r)
			elapsed := time.Since(start)

			status := sw.status
			if status == 0 {
				status = http.StatusOK
			}
			path := MaskPath(r.URL.Path)
			slow := slowThreshold > 0 && elapsed >= slowThreshold
			level := accessLevel(r.Method, path, status, slow, slowThreshold > 0)

			attrs := []slog.Attr{
				slog.String("method", r.Method),
				slog.String("path", path),
				slog.Int("status", status),
				slog.Float64("latency_ms", roundMillis(elapsed)),
				slog.String("client_ip", clientIP(r)),
			}
			if r.ContentLength > 0 {
				attrs = append(attrs, slog.Int64("req_bytes", r.ContentLength))
			}
			if sw.bytes > 0 {
				attrs = append(attrs, slog.Int64("resp_bytes", sw.bytes))
			}
			if slow {
				attrs = append(attrs, slog.Bool("slow", true))
			}
			attrs = append(attrs, state.snapshot()...)
			logger.LogAttrs(ctx, level, "http.access", attrs...)
		})
	}
}

func accessLevel(method, path string, status int, slow, slowEnabled bool) slog.Level {
	switch {
	case status >= 500:
		return slog.LevelError
	case status >= 400:
		return slog.LevelWarn
	case isQuietRequest(method, path):
		return slog.LevelDebug
	case slow && slowEnabled:
		return slog.LevelWarn
	default:
		return slog.LevelInfo
	}
}

// isQuietRequest 判断是否需要降噪的请求（静态资源、OPTIONS、健康检查等）。
func isQuietRequest(method, path string) bool {
	if method == http.MethodOptions {
		return true
	}
	if strings.HasPrefix(path, "/static/") {
		return true
	}
	switch path {
	case "/favicon.ico", "/robots.txt", "/ping", "/healthz":
		return true
	}
	return false
}

// MaskPath 对路径中的公开入口 token 打码，避免审核/抽签链接泄露到日志。
func MaskPath(path string) string {
	for _, prefix := range []string{"/h5/lottery/", "/lottery/", "/h5/audio-review/", "/audio-review/"} {
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		rest := strings.TrimPrefix(path, prefix)
		seg, tail, found := strings.Cut(rest, "/")
		if seg == "" {
			return path
		}
		if found {
			return prefix + "***/" + tail
		}
		return prefix + "***"
	}
	return path
}

func sanitizeRequestID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 64 {
		return ""
	}
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' {
			continue
		}
		return ""
	}
	return raw
}

func roundMillis(d time.Duration) float64 {
	return math.Round(float64(d.Microseconds())/10) / 100
}

func clientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if first, _, found := strings.Cut(xff, ","); found || first != "" {
			return strings.TrimSpace(first)
		}
	}
	addr := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

// statusWriter 记录响应状态码与响应字节数，并透传常用可选接口。
type statusWriter struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	w.status = code
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += int64(n)
	return n, err
}

func (w *statusWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("hijack not supported")
	}
	return hijacker.Hijack()
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
