package service

import (
	"bytes"
	_ "embed"
	"net/http"
	"time"

	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
)

//go:embed assets/publiclink-default-share.png
var defaultPublicLinkShareImage []byte

// withDefaultShareImage 包装静态文件处理器：优先返回内嵌的公共链接默认分享图，
// 其余路径交给 filestore.StaticHandler。
func withDefaultShareImage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == linkbiz.DefaultShareImageURL {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			http.ServeContent(w, r, "publiclink-default-share.png", time.Time{}, bytes.NewReader(defaultPublicLinkShareImage))
			return
		}
		next.ServeHTTP(w, r)
	})
}
