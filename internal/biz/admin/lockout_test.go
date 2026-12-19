package admin

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	v1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

type testClock struct {
	now time.Time
}

func (c *testClock) Now() time.Time          { return c.now }
func (c *testClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

type fakeTokenRevoker struct {
	admins []uuid.UUID
	tokens []string
}

func (r *fakeTokenRevoker) RevokeAdminTokens(adminID uuid.UUID) {
	r.admins = append(r.admins, adminID)
}

func (r *fakeTokenRevoker) RevokeToken(jti string, _ time.Time) {
	r.tokens = append(r.tokens, jti)
}

func assertReason(t *testing.T, err error, want v1.ErrorReason, desc string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: 期望错误 %s，实际 nil", desc, want.String())
	}
	if got := errors.Reason(err); got != want.String() {
		t.Fatalf("%s: reason=%q，期望 %q", desc, got, want.String())
	}
	if want == v1.ErrorReason_ADMIN_LOGIN_LOCKED && errors.Code(err) != 401 {
		t.Fatalf("%s: 锁定错误应为 HTTP 401，实际=%d", desc, errors.Code(err))
	}
}

func TestLoginLockout_FiveFailuresLockFifteenMinutes(t *testing.T) {
	repo := newFakeAdminRepo()
	seedAdmin(t, repo, "admin", "admin", RoleSuperAdmin, StatusActive)
	clock := &testClock{now: time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)}
	rec := &fakeAdminAuditRecorder{}
	uc := NewAdminUsecaseWithOptions(repo, rec, WithClock(clock.Now))
	ctx := context.Background()

	for i := 1; i <= 4; i++ {
		_, err := uc.LoginByUsernameWithIP(ctx, "admin", "wrong", "127.0.0.1")
		assertReason(t, err, v1.ErrorReason_INVALID_CREDENTIALS, "前 4 次错误密码")
	}
	_, err := uc.LoginByUsernameWithIP(ctx, "admin", "wrong", "127.0.0.1")
	assertReason(t, err, v1.ErrorReason_ADMIN_LOGIN_LOCKED, "第 5 次错误密码应触发锁定")

	// 锁定期间即使密码正确也返回锁定 reason
	_, err = uc.LoginByUsernameWithIP(ctx, "admin", "admin", "127.0.0.1")
	assertReason(t, err, v1.ErrorReason_ADMIN_LOGIN_LOCKED, "锁定期间正确密码")

	// 触发锁定应写系统动作审计 admin.login_locked
	foundLocked := false
	for _, e := range rec.entries {
		if e.Action == "admin.login_locked" {
			foundLocked = true
			if e.AdminID != nil {
				t.Fatalf("锁定审计应为系统动作（admin_id 为空）: %+v", e)
			}
		}
	}
	if !foundLocked {
		t.Fatal("触发锁定时应记录 admin.login_locked 审计")
	}

	// 14 分钟后仍锁定
	clock.Advance(14 * time.Minute)
	_, err = uc.LoginByUsernameWithIP(ctx, "admin", "admin", "127.0.0.1")
	assertReason(t, err, v1.ErrorReason_ADMIN_LOGIN_LOCKED, "锁定 14 分钟")

	// 15 分钟过期后可用正确密码登录
	clock.Advance(1*time.Minute + time.Second)
	got, err := uc.LoginByUsernameWithIP(ctx, "admin", "admin", "127.0.0.1")
	if err != nil {
		t.Fatalf("锁定过期后应可登录，实际错误=%v", err)
	}
	if got.Username != "admin" {
		t.Fatalf("登录结果异常: %+v", got)
	}
}

func TestLoginLockout_SuccessResetsFailureCount(t *testing.T) {
	repo := newFakeAdminRepo()
	seedAdmin(t, repo, "admin", "admin", RoleAdmin, StatusActive)
	clock := &testClock{now: time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)}
	uc := NewAdminUsecaseWithOptions(repo, nil, WithClock(clock.Now))
	ctx := context.Background()

	for round := 0; round < 2; round++ {
		for i := 0; i < 4; i++ {
			_, err := uc.LoginByUsernameWithIP(ctx, "admin", "wrong", "127.0.0.1")
			assertReason(t, err, v1.ErrorReason_INVALID_CREDENTIALS, "4 次错误密码")
		}
		if _, err := uc.LoginByUsernameWithIP(ctx, "admin", "admin", "127.0.0.1"); err != nil {
			t.Fatalf("第 %d 轮成功登录应清零计数: %v", round+1, err)
		}
	}
	// 再连续 4 次错误仍不应锁定
	for i := 0; i < 4; i++ {
		_, err := uc.LoginByUsernameWithIP(ctx, "admin", "wrong", "127.0.0.1")
		assertReason(t, err, v1.ErrorReason_INVALID_CREDENTIALS, "清零后 4 次错误")
	}
}

func TestLoginLockout_UnknownAccountUsesUniformError(t *testing.T) {
	repo := newFakeAdminRepo()
	seedAdmin(t, repo, "admin", "admin", RoleAdmin, StatusActive)
	clock := &testClock{now: time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)}
	uc := NewAdminUsecaseWithOptions(repo, nil, WithClock(clock.Now))
	ctx := context.Background()

	_, wrongErr := uc.LoginByUsernameWithIP(ctx, "admin", "wrong", "10.0.0.1")
	_, missingErr := uc.LoginByUsernameWithIP(ctx, "ghost", "wrong", "10.0.0.1")
	if errors.Reason(wrongErr) != errors.Reason(missingErr) || errors.Code(wrongErr) != errors.Code(missingErr) {
		t.Fatalf("不存在账号与错误密码应保持统一防枚举错误: wrong=%v missing=%v", wrongErr, missingErr)
	}
	if errors.Is(missingErr, ErrAdminNotFound) {
		t.Fatal("登录错误不得泄露 ErrAdminNotFound")
	}
	// 对不存在账号连续 5 次失败同样触发锁定
	for i := 0; i < 3; i++ {
		_, err := uc.LoginByUsernameWithIP(ctx, "ghost", "wrong", "10.0.0.1")
		assertReason(t, err, v1.ErrorReason_INVALID_CREDENTIALS, "不存在账号前 4 次")
	}
	_, err := uc.LoginByUsernameWithIP(ctx, "ghost", "wrong", "10.0.0.1")
	assertReason(t, err, v1.ErrorReason_ADMIN_LOGIN_LOCKED, "不存在账号第 5 次")
}

func TestLoginLockout_IPDimensionAuxiliary(t *testing.T) {
	repo := newFakeAdminRepo()
	seedAdmin(t, repo, "admin", "admin", RoleAdmin, StatusActive)
	clock := &testClock{now: time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)}
	uc := NewAdminUsecaseWithOptions(repo, nil, WithClock(clock.Now))
	ctx := context.Background()

	// 同一 IP 跨账号失败 19 次仍未触发 IP 辅助锁定
	for i := 0; i < 19; i++ {
		username := "probe-" + string(rune('a'+i%26)) + "-" + time.Duration(i).String()
		_, err := uc.LoginByUsernameWithIP(ctx, username, "wrong", "10.0.0.1")
		assertReason(t, err, v1.ErrorReason_INVALID_CREDENTIALS, "IP 第 19 次失败")
	}
	_, err := uc.LoginByUsernameWithIP(ctx, "probe-last", "wrong", "10.0.0.1")
	assertReason(t, err, v1.ErrorReason_ADMIN_LOGIN_LOCKED, "同 IP 第 20 次失败")
	// 同 IP 使用正确账号密码也被拒绝（IP 维度辅助锁定）
	_, err = uc.LoginByUsernameWithIP(ctx, "admin", "admin", "10.0.0.1")
	assertReason(t, err, v1.ErrorReason_ADMIN_LOGIN_LOCKED, "IP 辅助锁定期间")
	// 其他 IP 不受误伤
	if _, err := uc.LoginByUsernameWithIP(ctx, "admin", "admin", "10.0.0.2"); err != nil {
		t.Fatalf("其他 IP 正常登录不应受影响: %v", err)
	}
}

func TestAdminDisableRoleChangeDeleteRevokesTokens(t *testing.T) {
	repo := newFakeAdminRepo()
	admin := seedAdmin(t, repo, "admin2", "secret123", RoleAdmin, StatusActive)
	revoker := &fakeTokenRevoker{}
	uc := NewAdminUsecaseWithOptions(repo, nil, WithTokenRevoker(revoker))
	ctx := context.Background()

	// 停用账号
	if _, err := uc.UpdateAdmin(ctx, &Admin{ID: admin.ID, Username: "admin2", Name: "admin2", Role: RoleAdmin, Status: StatusDisabled}); err != nil {
		t.Fatalf("停用失败: %v", err)
	}
	if len(revoker.admins) != 1 || revoker.admins[0] != admin.ID {
		t.Fatalf("停用后应吊销账号已签发 token: %+v", revoker.admins)
	}

	// 重新启用 + 角色调整为 cs 应再次吊销
	revoker.admins = nil
	if _, err := uc.UpdateAdmin(ctx, &Admin{ID: admin.ID, Username: "admin2", Name: "admin2", Role: RoleCS, Status: StatusActive}); err != nil {
		t.Fatalf("改角色失败: %v", err)
	}
	if len(revoker.admins) != 1 || revoker.admins[0] != admin.ID {
		t.Fatalf("角色变更后应吊销旧 token: %+v", revoker.admins)
	}

	// 仅改姓名不应吊销
	revoker.admins = nil
	if _, err := uc.UpdateAdmin(ctx, &Admin{ID: admin.ID, Username: "admin2", Name: "新名字", Role: RoleCS, Status: StatusActive}); err != nil {
		t.Fatalf("改名失败: %v", err)
	}
	if len(revoker.admins) != 0 {
		t.Fatalf("仅改姓名不应吊销 token: %+v", revoker.admins)
	}

	// 重置密码应吊销
	if _, err := uc.UpdateAdmin(ctx, &Admin{ID: admin.ID, Username: "admin2", Name: "新名字", Role: RoleCS, Status: StatusActive, Password: "NewPass@123"}); err != nil {
		t.Fatalf("重置密码失败: %v", err)
	}
	if len(revoker.admins) != 1 || revoker.admins[0] != admin.ID {
		t.Fatalf("重置密码后应吊销旧 token: %+v", revoker.admins)
	}

	// 删除（停用）也应吊销
	revoker.admins = nil
	if err := uc.DeleteAdmin(ctx, admin.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if len(revoker.admins) != 1 || revoker.admins[0] != admin.ID {
		t.Fatalf("删除管理员后应吊销 token: %+v", revoker.admins)
	}
}

func TestLogoutRevokesCurrentToken(t *testing.T) {
	repo := newFakeAdminRepo()
	admin := seedAdmin(t, repo, "admin", "admin", RoleSuperAdmin, StatusActive)
	revoker := &fakeTokenRevoker{}
	uc := NewAdminUsecaseWithOptions(repo, nil, WithTokenRevoker(revoker))

	ctx := auth.NewContext(context.Background(), &auth.Auth{
		UserID: admin.ID, Access: auth.AccessSuperAdmin,
		RegisteredClaims: jwt.RegisteredClaims{
			ID:        "current-jti",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})
	if err := uc.Logout(ctx, admin.ID); err != nil {
		t.Fatalf("登出失败: %v", err)
	}
	if len(revoker.tokens) != 1 || revoker.tokens[0] != "current-jti" {
		t.Fatalf("登出后应吊销当前 token jti: %+v", revoker.tokens)
	}
}
