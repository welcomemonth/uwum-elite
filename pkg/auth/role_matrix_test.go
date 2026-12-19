package auth

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// TestRolePermissionMatrix 固定 super_admin / admin / cs / user 四类身份的权限边界。
func TestRolePermissionMatrix(t *testing.T) {
	id := uuid.New()
	ctxWith := func(access string) context.Context {
		return NewContext(context.Background(), &Auth{UserID: id, Access: access})
	}

	if got := AdminRole(context.Background()); got != "" {
		t.Fatalf("未登录 AdminRole 应为空，实际=%q", got)
	}

	cases := []struct {
		access        string
		adminAccess   bool
		staffAccess   bool
		superAdmin    bool
		wantRequireA  bool // RequireAdmin 是否通过
		wantRequireS  bool // RequireStaff 是否通过
		wantSuperPass bool // RequireSuperAdmin 是否通过
	}{
		{AccessSuperAdmin, true, true, true, true, true, true},
		{AccessAdmin, true, true, false, true, true, false},
		{AccessCS, false, true, false, false, true, false},
		{AccessUser, false, false, false, false, false, false},
	}
	for _, tc := range cases {
		ctx := ctxWith(tc.access)
		a, _ := FromContext(ctx)
		if a.HasAdminAccess() != tc.adminAccess {
			t.Errorf("%s HasAdminAccess=%v 期望 %v", tc.access, a.HasAdminAccess(), tc.adminAccess)
		}
		if a.HasStaffAccess() != tc.staffAccess {
			t.Errorf("%s HasStaffAccess=%v 期望 %v", tc.access, a.HasStaffAccess(), tc.staffAccess)
		}
		if a.IsSuperAdmin() != tc.superAdmin {
			t.Errorf("%s IsSuperAdmin=%v 期望 %v", tc.access, a.IsSuperAdmin(), tc.superAdmin)
		}
		if got := AdminRole(ctx); (got != "") != tc.staffAccess {
			t.Errorf("%s AdminRole=%q 期望 staff=%v", tc.access, got, tc.staffAccess)
		}
		if err := RequireAdmin(ctx); (err == nil) != tc.wantRequireA {
			t.Errorf("%s RequireAdmin err=%v 期望通过=%v", tc.access, err, tc.wantRequireA)
		} else if err != nil && err != ErrPermissionDenied {
			t.Errorf("%s RequireAdmin 应返回 ErrPermissionDenied，实际=%v", tc.access, err)
		}
		if err := RequireStaff(ctx); (err == nil) != tc.wantRequireS {
			t.Errorf("%s RequireStaff err=%v 期望通过=%v", tc.access, err, tc.wantRequireS)
		} else if err != nil && err != ErrPermissionDenied {
			t.Errorf("%s RequireStaff 应返回 ErrPermissionDenied，实际=%v", tc.access, err)
		}
		if err := RequireSuperAdmin(ctx); (err == nil) != tc.wantSuperPass {
			t.Errorf("%s RequireSuperAdmin err=%v 期望通过=%v", tc.access, err, tc.wantSuperPass)
		} else if err != nil && err != ErrPermissionDenied {
			t.Errorf("%s RequireSuperAdmin 应返回 ErrPermissionDenied，实际=%v", tc.access, err)
		}
	}

	// 未登录上下文统一返回 UNAUTHENTICATED。
	for name, fn := range map[string]func(context.Context) error{
		"RequireAdmin":      RequireAdmin,
		"RequireStaff":      RequireStaff,
		"RequireSuperAdmin": RequireSuperAdmin,
	} {
		if err := fn(context.Background()); err != ErrUnauthenticated {
			t.Errorf("未登录 %s 应返回 ErrUnauthenticated，实际=%v", name, err)
		}
	}
}
