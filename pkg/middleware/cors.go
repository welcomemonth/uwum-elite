package middleware

import (
	"net/http"
	"net/url"
	"strings"

	kratoshttp "github.com/go-kratos/kratos/v3/transport/http"
)

// CORSFilter 按来源白名单限制浏览器跨域访问：
//   - 请求不带 Origin（小程序、服务端调用、微信回调、curl）直接放行；
//   - Origin 在白名单内：回写 Access-Control-Allow-* 响应头，OPTIONS 预检直接返回 204；
//   - Origin 不在白名单内：返回 403。
//
// 说明：本项目浏览器请求经前端 nginx 同源转发，正常不产生跨域；该中间件作为
// 纵深防御，防止有人绕过 nginx 直接访问后端时被其它网页跨域调用。
func CORSFilter(allowedOrigins []string) kratoshttp.FilterFunc {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		if normalized := normalizeOrigin(origin); normalized != "" {
			allowed[normalized] = struct{}{}
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := strings.TrimSpace(r.Header.Get("Origin"))
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}
			normalized := normalizeOrigin(origin)
			if _, ok := allowed[normalized]; !ok {
				http.Error(w, "origin not allowed", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Expose-Headers", "X-Request-ID")
			w.Header().Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				allowHeaders := strings.TrimSpace(r.Header.Get("Access-Control-Request-Headers"))
				if allowHeaders == "" {
					allowHeaders = "Content-Type, Authorization, Accept, X-Request-ID"
				}
				w.Header().Set("Access-Control-Allow-Headers", allowHeaders)
				w.Header().Set("Access-Control-Max-Age", "86400")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// normalizeOrigin 把 base_url 或 Origin 归一化为 scheme://host[:port]（小写、去尾斜杠）。
func normalizeOrigin(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
}
