package service

import (
	"context"
	"testing"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	adminbiz "github.com/welcomemonth/uwum-elite/internal/biz/admin"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
)

func ctxRole(access string) context.Context {
	return auth.NewContext(context.Background(), &auth.Auth{UserID: uuid.New(), Access: access})
}

func expectReason(t *testing.T, err error, want adminv1.ErrorReason, desc string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: 期望 %s，实际 nil", desc, want.String())
	}
	if got := errors.Reason(err); got != want.String() {
		t.Fatalf("%s: reason=%q，期望 %q", desc, got, want.String())
	}
}

func TestServicePermissionHelpersMatrix(t *testing.T) {
	// requireStaffRead：三种后台角色均可读
	for _, role := range []string{auth.AccessSuperAdmin, auth.AccessAdmin, auth.AccessCS} {
		if err := requireStaffRead(ctxRole(role)); err != nil {
			t.Errorf("%s requireStaffRead 应通过: %v", role, err)
		}
	}
	// requireAdminWrite：cs 403，admin/super_admin 通过
	if err := requireAdminWrite(ctxRole(auth.AccessCS)); err == nil || errors.Reason(err) != "PERMISSION_DENIED" {
		t.Fatalf("cs requireAdminWrite 应 PERMISSION_DENIED，实际=%v", err)
	}
	for _, role := range []string{auth.AccessSuperAdmin, auth.AccessAdmin} {
		if err := requireAdminWrite(ctxRole(role)); err != nil {
			t.Errorf("%s requireAdminWrite 应通过: %v", role, err)
		}
	}
	// requireSuperAdmin：仅 super_admin
	if err := requireSuperAdmin(ctxRole(auth.AccessAdmin)); err == nil || errors.Reason(err) != "PERMISSION_DENIED" {
		t.Fatalf("admin requireSuperAdmin 应 PERMISSION_DENIED，实际=%v", err)
	}
	if err := requireSuperAdmin(ctxRole(auth.AccessCS)); err == nil || errors.Reason(err) != "PERMISSION_DENIED" {
		t.Fatalf("cs requireSuperAdmin 应 PERMISSION_DENIED，实际=%v", err)
	}
	if err := requireSuperAdmin(ctxRole(auth.AccessSuperAdmin)); err != nil {
		t.Fatalf("super_admin requireSuperAdmin 应通过: %v", err)
	}
	// 非后台身份（用户）统一拒绝
	if err := requireStaffRead(ctxRole(auth.AccessUser)); err == nil || errors.Reason(err) != "PERMISSION_DENIED" {
		t.Fatalf("user requireStaffRead 应 PERMISSION_DENIED，实际=%v", err)
	}
	// 未登录 401
	if err := requireAdminWrite(context.Background()); err == nil || errors.Reason(err) != "UNAUTHENTICATED" {
		t.Fatalf("未登录 requireAdminWrite 应 UNAUTHENTICATED，实际=%v", err)
	}
}

func TestAdminServiceAccountManagementSuperAdminOnly(t *testing.T) {
	svc := NewAdminService(adminbiz.NewAdminUsecase(nil, nil))

	// 普通管理员与客服不能查看/创建/更新/删除管理员账号
	for name, role := range map[string]string{"admin": auth.AccessAdmin, "cs": auth.AccessCS} {
		ctx := ctxRole(role)
		if _, err := svc.ListAdmins(ctx, &adminv1.ListAdminsRequest{}); err == nil {
			t.Errorf("%s 应无权查询管理员列表", name)
		} else {
			expectReason(t, err, adminv1.ErrorReason_PERMISSION_DENIED, name+" ListAdmins")
		}
		if _, err := svc.GetAdmin(ctx, &adminv1.GetAdminRequest{Id: uuid.NewString()}); err == nil {
			t.Errorf("%s 应无权查看管理员详情", name)
		} else {
			expectReason(t, err, adminv1.ErrorReason_PERMISSION_DENIED, name+" GetAdmin")
		}
		if _, err := svc.CreateAdmin(ctx, &adminv1.CreateAdminRequest{}); err == nil {
			t.Errorf("%s 应无权创建管理员", name)
		} else {
			expectReason(t, err, adminv1.ErrorReason_PERMISSION_DENIED, name+" CreateAdmin")
		}
		if _, err := svc.UpdateAdmin(ctx, &adminv1.UpdateAdminRequest{Admin: &adminv1.Admin{Id: uuid.NewString()}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}}}); err == nil {
			t.Errorf("%s 应无权更新管理员", name)
		} else {
			expectReason(t, err, adminv1.ErrorReason_PERMISSION_DENIED, name+" UpdateAdmin")
		}
		if _, err := svc.DeleteAdmin(ctx, &adminv1.DeleteAdminRequest{Id: uuid.NewString()}); err == nil {
			t.Errorf("%s 应无权删除管理员", name)
		} else {
			expectReason(t, err, adminv1.ErrorReason_PERMISSION_DENIED, name+" DeleteAdmin")
		}
	}

	// Current / Logout 未登录 401，非后台用户 403（任意后台角色可进入用例）
	if _, err := svc.Current(context.Background(), &emptypb.Empty{}); err == nil {
		t.Fatal("未登录 Current 应返回错误")
	} else {
		expectReason(t, err, adminv1.ErrorReason_UNAUTHENTICATED, "未登录 Current")
	}
	if _, err := svc.Current(ctxRole(auth.AccessUser), &emptypb.Empty{}); err == nil {
		t.Fatal("普通用户 Current 应返回错误")
	} else {
		expectReason(t, err, adminv1.ErrorReason_PERMISSION_DENIED, "普通用户 Current")
	}
	if _, err := svc.Logout(context.Background(), &emptypb.Empty{}); err == nil {
		t.Fatal("未登录 Logout 应返回错误")
	} else {
		expectReason(t, err, adminv1.ErrorReason_UNAUTHENTICATED, "未登录 Logout")
	}
}
