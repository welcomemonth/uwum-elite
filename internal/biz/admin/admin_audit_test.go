package admin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

type fakeAdminAuditRecorder struct {
	entries []audit.Entry
}

func (r *fakeAdminAuditRecorder) Record(_ context.Context, e audit.Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

func TestAdminUsecase_AuditLoginAndAccountChanges(t *testing.T) {
	repo := newFakeAdminRepo()
	seedAdmin(t, repo, "admin", "admin", RoleSuperAdmin, StatusActive)
	rec := &fakeAdminAuditRecorder{}
	uc := NewAdminUsecase(repo, rec)

	// 登录成功：记录真实操作人，不含密码
	if _, err := uc.LoginByUsername(context.Background(), "admin", "admin"); err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	// 登录失败：系统动作 admin_id 为空
	if _, err := uc.LoginByUsername(context.Background(), "admin", "wrong"); err == nil {
		t.Fatal("错误密码应登录失败")
	}
	if len(rec.entries) != 2 {
		t.Fatalf("应记录 2 条登录审计，实际=%d", len(rec.entries))
	}
	success, failure := rec.entries[0], rec.entries[1]
	if success.Action != audit.ActionAdminLogin || success.AdminID == nil || success.AdminID.String() != repo.byUsername["admin"].ID.String() {
		t.Fatalf("登录成功审计异常: %+v", success)
	}
	if failure.Action != audit.ActionAdminLogin || failure.AdminID != nil {
		t.Fatalf("登录失败应作为系统动作: %+v", failure)
	}
	for _, e := range rec.entries {
		encoded, _ := audit.EncodeDetail(e.Detail)
		if strings.Contains(encoded, `"admin"`) && strings.Contains(encoded, "password") {
			t.Fatalf("登录审计不应包含密码字段: %s", encoded)
		}
	}

	// 创建/更新管理员：操作人从上下文提取，详情不含密码
	ctx := auth.NewContext(context.Background(), &auth.Auth{UserID: repo.byUsername["admin"].ID, Access: auth.AccessSuperAdmin})
	created, err := uc.CreateAdmin(ctx, &Admin{Username: "cs01", Name: "客服", Role: RoleCS, Password: "secret123"})
	if err != nil {
		t.Fatalf("创建管理员失败: %v", err)
	}
	if _, err := uc.UpdateAdmin(ctx, &Admin{ID: created.ID, Username: "cs01", Role: RoleCS, Status: StatusDisabled, Password: "newsecret123"}); err != nil {
		t.Fatalf("更新管理员失败: %v", err)
	}
	if err := uc.DeleteAdmin(ctx, created.ID); err != nil {
		t.Fatalf("停用管理员失败: %v", err)
	}
	if len(rec.entries) != 5 {
		t.Fatalf("应共记录 5 条审计，实际=%d", len(rec.entries))
	}
	for _, e := range rec.entries[2:] {
		if e.AdminID == nil || *e.AdminID != repo.byUsername["admin"].ID {
			t.Fatalf("账号变更审计应取上下文管理员: %+v", e)
		}
		encoded, err := audit.EncodeDetail(e.Detail)
		if err != nil {
			t.Fatalf("detail 编码失败: %v", err)
		}
		if strings.Contains(encoded, "secret") || strings.Contains(encoded, "password_hash") {
			t.Fatalf("账号审计不应泄露密码: %s", encoded)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(encoded), &parsed); err != nil {
			t.Fatalf("detail 非合法 JSON: %v", err)
		}
	}
	wantActions := []string{audit.ActionAdminCreate, audit.ActionAdminUpdate, audit.ActionAdminDelete}
	for i, action := range wantActions {
		if rec.entries[2+i].Action != action {
			t.Fatalf("第 %d 条账号审计 action 期望 %s，实际 %s", i, action, rec.entries[2+i].Action)
		}
	}
}
