package auth

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

func TestRequireAdminAndAdminID(t *testing.T) {
	if err := RequireAdmin(context.Background()); err != ErrUnauthenticated {
		t.Fatalf("未登录应返回 ErrUnauthenticated，实际=%v", err)
	}
	if AdminID(context.Background()) != nil {
		t.Fatal("未登录 AdminID 应为 nil")
	}

	id := uuid.New()
	userCtx := NewContext(context.Background(), &Auth{UserID: id, Access: "user"})
	if err := RequireAdmin(userCtx); err != ErrPermissionDenied {
		t.Fatalf("非管理员应返回 ErrPermissionDenied，实际=%v", err)
	}
	if AdminID(userCtx) != nil {
		t.Fatal("非管理员 AdminID 应为 nil")
	}

	adminCtx := NewContext(context.Background(), &Auth{UserID: id, Access: "admin"})
	if err := RequireAdmin(adminCtx); err != nil {
		t.Fatalf("管理员校验失败: %v", err)
	}
	got := AdminID(adminCtx)
	if got == nil || *got != id {
		t.Fatalf("AdminID 返回异常: %v", got)
	}
}
