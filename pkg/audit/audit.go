// Package audit 提供轻量的后台操作审计抽象与约定。
// 业务层通过 Recorder 记录写操作，具体落库由 internal/biz/system 的适配器完成；
// 本包只依赖 pkg/auth，不依赖任何 internal 包。
package audit

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

// Entry 是一条操作审计记录。
// AdminID 为空表示系统动作（如登录失败、定时任务）；Detail 由适配器序列化为 JSON。
type Entry struct {
	AdminID    *uuid.UUID
	Action     string
	TargetType string
	TargetID   string
	Detail     any
	CreatedAt  time.Time
}

// Recorder 是操作审计写入接口，由数据适配器实现。
type Recorder interface {
	Record(ctx context.Context, entry Entry) error
}

type noopRecorder struct{}

func (noopRecorder) Record(context.Context, Entry) error { return nil }

// Noop 返回一个丢弃所有记录的 Recorder，便于测试与可选依赖场景使用。
func Noop() Recorder { return noopRecorder{} }

// AdminID 从上下文提取当前后台管理员 ID；非后台身份或未登录返回 nil。
func AdminID(ctx context.Context) *uuid.UUID {
	return auth.AdminID(ctx)
}

// NewEntry 构造审计条目，并自动从上下文提取操作管理员 ID。
func NewEntry(ctx context.Context, action, targetType, targetID string, detail any) Entry {
	return Entry{
		AdminID:    AdminID(ctx),
		Action:     action,
		TargetType: targetType,
		TargetID:   targetID,
		Detail:     detail,
	}
}

// Record 写入一条审计记录。
// rec 为 nil 时直接返回 nil；Entry.AdminID 为空时自动从 ctx 补齐。
func Record(ctx context.Context, rec Recorder, entry Entry) error {
	if rec == nil {
		return nil
	}
	if entry.AdminID == nil {
		entry.AdminID = AdminID(ctx)
	}
	if entry.Action == "" {
		return fmt.Errorf("audit: action is required")
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	return rec.Record(ctx, entry)
}

// Emit 写入审计记录并忽略失败，供业务主流程调用：审计写入不得阻断业务。
func Emit(ctx context.Context, rec Recorder, entry Entry) {
	_ = Record(ctx, rec, entry)
}

// Change 构造包含变更前后值的详情结构。
func Change(before, after any) map[string]any {
	return map[string]any{"before": before, "after": after}
}
