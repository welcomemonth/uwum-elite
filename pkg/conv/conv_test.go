package conv

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestStringHelpers(t *testing.T) {
	if got := DerefString(nil); got != "" {
		t.Fatalf("DerefString(nil) = %q, want empty", got)
	}
	p := StringPtr("abc")
	if p == nil || *p != "abc" {
		t.Fatalf("StringPtr 异常: %v", p)
	}
	if got := DerefString(p); got != "abc" {
		t.Fatalf("DerefString = %q", got)
	}
	if StringPtrOrNil("") != nil || *StringPtrOrNil("x") != "x" {
		t.Fatal("StringPtrOrNil 异常")
	}
	blank := "  "
	if TrimStringPtr(&blank) != nil {
		t.Fatal("空白字符串应返回 nil")
	}
	spaced := "  hi  "
	if got := TrimStringPtr(&spaced); got == nil || *got != "hi" {
		t.Fatalf("TrimStringPtr 未裁剪: %v", got)
	}
	if TrimStringPtr(nil) != nil {
		t.Fatal("nil 应保持 nil")
	}
	if NonEmptyString(nil) || NonEmptyString(&blank) || !NonEmptyString(&spaced) {
		t.Fatal("NonEmptyString 判断异常")
	}
}

func TestTimestampHelpers(t *testing.T) {
	if TimestampOrNil(nil) != nil || TimeOrNil(nil) != nil {
		t.Fatal("nil 时间转换应返回 nil")
	}
	now := time.Now().UTC().Truncate(time.Second)
	ts := TimestampOrNil(&now)
	if ts == nil || !ts.AsTime().Equal(now) {
		t.Fatalf("TimestampOrNil 异常: %v", ts)
	}
	back := TimeOrNil(ts)
	if back == nil || !back.Equal(now) {
		t.Fatalf("TimeOrNil 异常: %v", back)
	}
	// 非空时可直接使用 proto timestamp
	if got := TimeOrNil(timestamppb.New(now)); got == nil || !got.Equal(now) {
		t.Fatalf("TimeOrNil 处理 proto 异常: %v", got)
	}
}

func TestParseUUIDOrErr(t *testing.T) {
	invalid := errors.New("invalid id")
	id := uuid.New()
	got, err := ParseUUIDOrErr(id.String(), invalid)
	if err != nil || got != id {
		t.Fatalf("合法 UUID 解析异常: got=%v err=%v", got, err)
	}
	if _, err := ParseUUIDOrErr("not-a-uuid", invalid); err != invalid {
		t.Fatalf("非法 UUID 应返回指定错误，实际=%v", err)
	}
}

func TestApplyStringPtr(t *testing.T) {
	value := "old"
	cleared := false
	set := "new"
	ApplyStringPtr(&set, func(v string) { value = v }, func() { cleared = true })
	if value != "new" || cleared {
		t.Fatalf("无法语义异常: value=%q cleared=%v", value, cleared)
	}
	ApplyStringPtr(nil, func(string) { t.Fatal("不应执行 set") }, func() { cleared = true })
	if !cleared {
		t.Fatal("nil 应执行 clear")
	}
}
