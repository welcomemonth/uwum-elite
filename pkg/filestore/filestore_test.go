package filestore

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestSafeJoinRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	got, err := SafeJoin(root, "materials/a/b.png")
	if err != nil {
		t.Fatalf("合法路径应通过: %v", err)
	}
	if want := filepath.Join(root, "materials", "a", "b.png"); got != want {
		t.Fatalf("拼接结果异常: got=%s want=%s", got, want)
	}
	for _, bad := range []string{"", ".", "/abs/path", "../escape", "a/../../escape"} {
		if _, err := SafeJoin(root, bad); err == nil {
			t.Fatalf("非法路径 %q 应被拒绝", bad)
		}
	}
}

func TestWriteFileAndRemove(t *testing.T) {
	root := t.TempDir()
	full, err := SafeJoin(root, "audio-review/s1/a.mp3")
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(full, []byte("data")); err != nil {
		t.Fatalf("写入文件失败: %v", err)
	}
	if data, err := os.ReadFile(full); err != nil || string(data) != "data" {
		t.Fatalf("文件内容异常: %q err=%v", data, err)
	}
	Remove(root, "audio-review/s1/a.mp3")
	if _, err := os.Stat(full); !os.IsNotExist(err) {
		t.Fatalf("文件应已删除: %v", err)
	}
}

func TestStaticHandler(t *testing.T) {
	root := t.TempDir()
	if err := WriteFile(filepath.Join(root, "materials", "a", "f.txt"), []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(filepath.Join(root, "avatars", "a.jpg"), []byte("avatar")); err != nil {
		t.Fatal(err)
	}
	handler := StaticHandler(root, "materials/", "avatars/")

	// 允许目录内文件可访问
	req := httptest.NewRequest(http.MethodGet, "/static/materials/a/f.txt", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "hello" {
		t.Fatalf("静态文件访问异常: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 目录列表、未授权前缀、路径穿越、缺失文件均 404
	for _, path := range []string{
		"/static/materials/",
		"/static/private/a.txt",
		"/static/materials/../../etc/passwd",
		"/static/materials/missing.txt",
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("路径 %s 期望 404，实际 %d", path, rec.Code)
		}
	}

	// 非 GET/HEAD 方法拒绝
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/static/materials/a/f.txt", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST 应返回 404，实际 %d", rec.Code)
	}
}
