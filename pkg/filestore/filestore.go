package filestore

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// 上传根目录环境变量与默认值。
const (
	UploadDirEnv     = "UWUM_UPLOAD_DIR"
	DefaultUploadDir = "uploads"
)

// UploadDir 返回上传根目录，优先读取环境变量 UWUM_UPLOAD_DIR。
func UploadDir() string {
	if v := strings.TrimSpace(os.Getenv(UploadDirEnv)); v != "" {
		return v
	}
	return DefaultUploadDir
}

// SafeJoin 将相对路径安全拼接到根目录，拒绝绝对路径与路径穿越。
func SafeJoin(root, rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || clean == string(filepath.Separator) || filepath.IsAbs(clean) ||
		clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("invalid relative path: %q", rel)
	}
	return filepath.Join(root, clean), nil
}

// WriteFile 自动创建父目录并写入文件。
func WriteFile(fullPath string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(fullPath, content, 0o644)
}

// Remove 删除根目录下的相对路径文件，路径非法时忽略。
func Remove(root, rel string) {
	if full, err := SafeJoin(root, rel); err == nil {
		_ = os.Remove(full)
	}
}

// StaticHandler 返回只读静态文件处理器。
// 仅允许配置的目录前缀，不提供目录列表，未命中或路径非法均返回 404。
func StaticHandler(root string, allowedPrefixes ...string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, "/static/")
		if rel == "" || strings.HasSuffix(rel, "/") || strings.Contains(rel, "\x00") {
			http.NotFound(w, r)
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+rel), "/")
		if clean == "" || clean == "." || strings.HasPrefix(clean, "../") || clean == ".." {
			http.NotFound(w, r)
			return
		}
		if len(allowedPrefixes) > 0 {
			allowed := false
			for _, prefix := range allowedPrefixes {
				if strings.HasPrefix(clean, prefix) {
					allowed = true
					break
				}
			}
			if !allowed {
				http.NotFound(w, r)
				return
			}
		}
		full, err := SafeJoin(root, clean)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		info, err := os.Stat(full)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(full)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	})
}
