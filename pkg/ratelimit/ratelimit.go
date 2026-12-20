package ratelimit

import (
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	httpm "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

// ReasonTooManyRequests 与 api/admin/v1/error_reason.proto 的枚举保持一致。
const ReasonTooManyRequests = "TOO_MANY_REQUESTS"

// ErrTooManyRequests 是触发限流时统一返回的 429 错误。
var ErrTooManyRequests = errors.TooManyRequests(ReasonTooManyRequests, "请求过于频繁，请稍后再试")

// Limit 描述某个接口类别的固定窗口限流参数。
type Limit struct {
	// Requests 是窗口内允许的最大请求数；<=0 表示不限制。
	Requests int
	Window   time.Duration
}

// Config 是各类关键接口的限流配置。
type Config struct {
	Disabled         bool
	AdminLogin       Limit
	InstitutionLogin Limit
	UserLogin        Limit
	PublicH5         Limit
	PublicRead       Limit
	SMSSend          Limit
	PhoneView        Limit
}

// DefaultConfig 返回默认限流阈值（单位：请求数/窗口）。
func DefaultConfig() Config {
	minute := time.Minute
	return Config{
		AdminLogin:       Limit{Requests: 10, Window: minute},
		InstitutionLogin: Limit{Requests: 30, Window: minute},
		UserLogin:        Limit{Requests: 30, Window: minute},
		PublicH5:         Limit{Requests: 60, Window: minute},
		PublicRead:       Limit{Requests: 120, Window: minute},
		SMSSend:          Limit{Requests: 20, Window: minute},
		PhoneView:        Limit{Requests: 30, Window: minute},
	}
}

// ConfigFromEnv 读取默认配置并允许环境变量覆盖。
// 覆盖格式：RATE_LIMIT_<CATEGORY>="N/窗口"（如 10/60s、5/1m），
// CATEGORY 取值：ADMIN_LOGIN、INSTITUTION_LOGIN、USER_LOGIN、PUBLIC_H5、
// PUBLIC_READ、SMS_SEND、PHONE_VIEW；RATE_LIMIT_DISABLED=true 可整体关闭。
func ConfigFromEnv() Config {
	cfg := DefaultConfig()
	if disabled := strings.TrimSpace(os.Getenv("RATE_LIMIT_DISABLED")); disabled != "" {
		if v, err := strconv.ParseBool(disabled); err == nil {
			cfg.Disabled = v
		}
	}
	override(&cfg.AdminLogin, "RATE_LIMIT_ADMIN_LOGIN")
	override(&cfg.InstitutionLogin, "RATE_LIMIT_INSTITUTION_LOGIN")
	override(&cfg.UserLogin, "RATE_LIMIT_USER_LOGIN")
	override(&cfg.PublicH5, "RATE_LIMIT_PUBLIC_H5")
	override(&cfg.PublicRead, "RATE_LIMIT_PUBLIC_READ")
	override(&cfg.SMSSend, "RATE_LIMIT_SMS_SEND")
	override(&cfg.PhoneView, "RATE_LIMIT_PHONE_VIEW")
	return cfg
}

func override(limit *Limit, envKey string) {
	raw := strings.TrimSpace(os.Getenv(envKey))
	if raw == "" {
		return
	}
	requests, window, ok := parseLimit(raw, limit.Window)
	if !ok {
		return
	}
	limit.Requests = requests
	limit.Window = window
}

// ParseLimit 解析 "请求数/窗口" 格式的限流规则（如 10/60s）；窗口缺省使用 defaultWindow。
func ParseLimit(raw string, defaultWindow time.Duration) (int, time.Duration, bool) {
	return parseLimit(raw, defaultWindow)
}

func parseLimit(raw string, defaultWindow time.Duration) (int, time.Duration, bool) {
	parts := strings.SplitN(raw, "/", 2)
	requests, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || requests <= 0 {
		return 0, 0, false
	}
	window := defaultWindow
	if window <= 0 {
		window = time.Minute
	}
	if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
		parsed, err := time.ParseDuration(strings.TrimSpace(parts[1]))
		if err != nil || parsed <= 0 {
			return 0, 0, false
		}
		window = parsed
	}
	return requests, window, true
}

type windowState struct {
	start time.Time
	count int
}

// MemoryLimiter 是并发安全的固定窗口限流器（进程内有效）。
type MemoryLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	now     func() time.Time
	entries map[string]*windowState
}

// NewMemoryLimiter 创建使用系统时钟的固定窗口限流器。
func NewMemoryLimiter(limit int, window time.Duration) *MemoryLimiter {
	return NewMemoryLimiterWithClock(limit, window, time.Now)
}

// NewMemoryLimiterWithClock 创建可注入时钟的固定窗口限流器。
func NewMemoryLimiterWithClock(limit int, window time.Duration, now func() time.Time) *MemoryLimiter {
	if now == nil {
		now = time.Now
	}
	if window <= 0 {
		window = time.Minute
	}
	return &MemoryLimiter{
		limit:   limit,
		window:  window,
		now:     now,
		entries: make(map[string]*windowState),
	}
}

// Allow 判断 key 在当前窗口内是否仍可放行。
func (l *MemoryLimiter) Allow(key string) bool {
	if l == nil || l.limit <= 0 {
		return true
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	state, ok := l.entries[key]
	if !ok || now.Sub(state.start) >= l.window {
		if !ok && len(l.entries) > 2048 {
			l.pruneLocked(now)
		}
		state = &windowState{start: now}
		l.entries[key] = state
	}
	if state.count >= l.limit {
		return false
	}
	state.count++
	return true
}

func (l *MemoryLimiter) pruneLocked(now time.Time) {
	for key, state := range l.entries {
		if now.Sub(state.start) >= l.window {
			delete(l.entries, key)
		}
	}
}

type category string

const (
	categoryAdminLogin       category = "admin_login"
	categoryInstitutionLogin category = "institution_login"
	categoryUserLogin        category = "user_login"
	categoryPublicH5         category = "public_h5"
	categoryPublicRead       category = "public_read"
	categorySMSSend          category = "sms_send"
	categoryPhoneView        category = "phone_view"
)

type keyKind int

const (
	keyIP keyKind = iota
	keyAccount
)

// Middleware 使用环境变量配置构造限流过滤器。
func Middleware() httpm.FilterFunc {
	return MiddlewareWithConfig(ConfigFromEnv())
}

// MiddlewareWithConfig 使用指定配置构造限流过滤器（便于测试注入）。
func MiddlewareWithConfig(cfg Config) httpm.FilterFunc {
	if cfg.Disabled {
		return func(next http.Handler) http.Handler { return next }
	}
	limiters := map[category]*MemoryLimiter{}
	add := func(cat category, lim Limit) {
		if lim.Requests > 0 {
			window := lim.Window
			if window <= 0 {
				window = time.Minute
			}
			limiters[cat] = NewMemoryLimiter(lim.Requests, window)
		}
	}
	add(categoryAdminLogin, cfg.AdminLogin)
	add(categoryInstitutionLogin, cfg.InstitutionLogin)
	add(categoryUserLogin, cfg.UserLogin)
	add(categoryPublicH5, cfg.PublicH5)
	add(categoryPublicRead, cfg.PublicRead)
	add(categorySMSSend, cfg.SMSSend)
	add(categoryPhoneView, cfg.PhoneView)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cat, kind, ok := classify(r.Method, r.URL.Path)
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			limiter := limiters[cat]
			if limiter == nil {
				next.ServeHTTP(w, r)
				return
			}
			key := rateLimitKey(r, kind)
			if !limiter.Allow(key) {
				httpm.DefaultErrorEncoder(w, r, ErrTooManyRequests)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func rateLimitKey(r *http.Request, kind keyKind) string {
	if kind == keyAccount {
		if id := auth.AdminID(r.Context()); id != nil {
			return "admin:" + id.String()
		}
	}
	return "ip:" + clientIP(r)
}

func clientIP(r *http.Request) string {
	addr := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

// classify 将请求映射到限流类别与限流维度。
func classify(method, path string) (category, keyKind, bool) {
	switch {
	case method == http.MethodPost && path == "/v1/admins/login":
		return categoryAdminLogin, keyIP, true
	case method == http.MethodPost && path == "/v1/institution/auth/login":
		return categoryInstitutionLogin, keyIP, true
	case method == http.MethodPost && path == "/v1/auth/wx-login":
		return categoryUserLogin, keyIP, true
	}
	if isSMSSendPath(method, path) {
		return categorySMSSend, keyAccount, true
	}
	if strings.HasPrefix(path, "/h5/") && (method == http.MethodGet || method == http.MethodPost) {
		return categoryPublicH5, keyIP, true
	}
	if method != http.MethodGet {
		return "", keyIP, false
	}
	if isPublicReadPath(path) {
		return categoryPublicRead, keyIP, true
	}
	if isPhoneViewPath(path) {
		return categoryPhoneView, keyAccount, true
	}
	return "", keyIP, false
}

func isPublicReadPath(path string) bool {
	switch path {
	case "/v1/ranking", "/v1/institution/ranking", "/v1/config", "/v1/miniapp/events":
		return true
	}
	return singleSegment(path, "/v1/dancers/") ||
		singleSegment(path, "/v1/contents/") ||
		singleSegment(path, "/v1/miniapp/events/")
}

func singleSegment(path, prefix string) bool {
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	rest := strings.TrimPrefix(path, prefix)
	return rest != "" && !strings.Contains(rest, "/")
}

func isSMSSendPath(method, path string) bool {
	if method != http.MethodPost {
		return false
	}
	if path == "/v1/messages" || path == "/v1/messages/dispatch" {
		return true
	}
	return strings.HasPrefix(path, "/v1/messages/") && strings.HasSuffix(path, "/send")
}

func isPhoneViewPath(path string) bool {
	if path == "/v1/materials/missing" {
		return true
	}
	if strings.HasPrefix(path, "/v1/registrations/") && strings.HasSuffix(path, "/materials") {
		return true
	}
	if strings.HasPrefix(path, "/v1/orders/") && path != "/v1/orders/export" {
		return true
	}
	return false
}
