package conv

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// StringPtr 返回字符串的指针。
func StringPtr(s string) *string {
	return &s
}

// StringPtrOrNil 将空字符串转为 nil，否则返回指针（不裁剪空白）。
func StringPtrOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// DerefString 安全解引用可空字符串，nil 返回空串。
func DerefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// TrimStringPtr 去除首尾空白，nil 或空串返回 nil。
func TrimStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*v)
	if trimmed == "" {
		return nil
	}
	return &trimmed
}

// NonEmptyString 判断可空字符串是否包含非空白内容。
func NonEmptyString(v *string) bool {
	return v != nil && strings.TrimSpace(*v) != ""
}

// TimestampOrNil 将可空 time.Time 转为 proto Timestamp。
func TimestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// TimeOrNil 将 proto Timestamp 转为可空 time.Time。
func TimeOrNil(ts *timestamppb.Timestamp) *time.Time {
	if ts == nil {
		return nil
	}
	v := ts.AsTime()
	return &v
}

// ParseUUIDOrErr 解析 UUID，失败时返回调用方指定的领域错误。
func ParseUUIDOrErr(raw string, invalid error) (uuid.UUID, error) {
	parsed, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, invalid
	}
	return parsed, nil
}

// ApplyStringPtr 根据指针是否为空执行写入或清空，用于可空字段更新。
func ApplyStringPtr(v *string, set func(string), clear func()) {
	if v == nil {
		clear()
		return
	}
	set(*v)
}
