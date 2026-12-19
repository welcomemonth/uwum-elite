package token

import (
	"regexp"
	"testing"
)

var alnumPattern = regexp.MustCompile(`^[A-Za-z0-9]+$`)

func TestGenerate(t *testing.T) {
	seen := make(map[string]bool, 10)
	for i := 0; i < 10; i++ {
		got, err := Generate()
		if err != nil {
			t.Fatalf("生成 token 失败: %v", err)
		}
		if len(got) != DefaultLength || !alnumPattern.MatchString(got) {
			t.Fatalf("token 格式异常: %q", got)
		}
		if seen[got] {
			t.Fatalf("生成了重复 token: %q", got)
		}
		seen[got] = true
	}
}

func TestGenerateAlnum(t *testing.T) {
	got, err := GenerateAlnum(16)
	if err != nil || len(got) != 16 || !alnumPattern.MatchString(got) {
		t.Fatalf("GenerateAlnum(16) 异常: got=%q err=%v", got, err)
	}
	if _, err := GenerateAlnum(0); err == nil {
		t.Fatal("非正长度应返回错误")
	}
	if _, err := GenerateAlnum(-1); err == nil {
		t.Fatal("负数长度应返回错误")
	}
}
