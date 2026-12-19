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

func TestRequireUserAndUserID(t *testing.T) {
	if err := RequireUser(context.Background()); err != ErrUnauthenticated {
		t.Fatalf("未登录应返回 ErrUnauthenticated，实际=%v", err)
	}
	if UserID(context.Background()) != nil {
		t.Fatal("未登录 UserID 应为 nil")
	}
	userID := uuid.New()
	adminCtx := NewContext(context.Background(), &Auth{UserID: uuid.New(), Access: AccessAdmin})
	if err := RequireUser(adminCtx); err != ErrPermissionDenied {
		t.Fatalf("管理员身份访问用户接口应返回 ErrPermissionDenied，实际=%v", err)
	}
	userCtx := NewContext(context.Background(), &Auth{UserID: userID, IdentityID: uuid.New(), Access: AccessUser})
	if err := RequireUser(userCtx); err != nil {
		t.Fatalf("用户校验失败: %v", err)
	}
	got := UserID(userCtx)
	if got == nil || *got != userID {
		t.Fatalf("UserID 返回异常: %v", got)
	}
}
