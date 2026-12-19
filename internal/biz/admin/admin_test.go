package admin

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"golang.org/x/crypto/bcrypt"
)

type fakeAdminRepo struct {
	byID       map[uuid.UUID]*Admin
	byUsername map[string]*Admin
	created    []*Admin
	updated    []*Admin
	lastLogin  time.Time
	disabled   []uuid.UUID
}

func newFakeAdminRepo() *fakeAdminRepo {
	return &fakeAdminRepo{
		byID:       make(map[uuid.UUID]*Admin),
		byUsername: make(map[string]*Admin),
	}
}

func (r *fakeAdminRepo) FindByID(_ context.Context, id uuid.UUID) (*Admin, error) {
	a, ok := r.byID[id]
	if !ok {
		return nil, ErrAdminNotFound
	}
	cp := *a
	return &cp, nil
}

func (r *fakeAdminRepo) FindByUsername(_ context.Context, username string) (*Admin, error) {
	a, ok := r.byUsername[username]
	if !ok {
		return nil, ErrAdminNotFound
	}
	cp := *a
	return &cp, nil
}

func (r *fakeAdminRepo) ListAdmins(context.Context, ...biz.ListOption) ([]*Admin, error) {
	return nil, nil
}

func (r *fakeAdminRepo) CreateAdmin(_ context.Context, a *Admin) (*Admin, error) {
	if _, ok := r.byUsername[a.Username]; ok {
		return nil, ErrAdminUsernameExists
	}
	created := *a
	if created.ID == uuid.Nil {
		created.ID = uuid.New()
	}
	r.created = append(r.created, &created)
	r.byID[created.ID] = &created
	r.byUsername[created.Username] = &created
	out := created
	return &out, nil
}

func (r *fakeAdminRepo) UpdateAdmin(_ context.Context, a *Admin) (*Admin, error) {
	cur, ok := r.byID[a.ID]
	if !ok {
		return nil, ErrAdminNotFound
	}
	cp := *cur
	if a.Username != "" {
		cp.Username = a.Username
	}
	if a.Name != "" {
		cp.Name = a.Name
	}
	if a.Role != "" {
		cp.Role = a.Role
	}
	if a.Status != "" {
		cp.Status = a.Status
	}
	if a.PasswordHash != "" {
		cp.PasswordHash = a.PasswordHash
	}
	*cur = cp
	r.updated = append(r.updated, &cp)
	out := cp
	return &out, nil
}

func (r *fakeAdminRepo) DeleteAdmin(_ context.Context, id uuid.UUID) error {
	if _, ok := r.byID[id]; !ok {
		return ErrAdminNotFound
	}
	r.byID[id].Status = StatusDisabled
	r.disabled = append(r.disabled, id)
	return nil
}

func (r *fakeAdminRepo) UpdateLastLogin(_ context.Context, id uuid.UUID, now time.Time) error {
	if _, ok := r.byID[id]; !ok {
		return ErrAdminNotFound
	}
	r.lastLogin = now
	r.byID[id].LastLoginAt = &now
	return nil
}

func seedAdmin(t *testing.T, repo *fakeAdminRepo, username, password, role, status string) *Admin {
	t.Helper()
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	a := &Admin{ID: uuid.New(), Username: username, Name: username, PasswordHash: string(hashed), Role: role, Status: status}
	repo.byID[a.ID] = a
	repo.byUsername[username] = a
	return a
}

func TestLoginByUsername_Success(t *testing.T) {
	repo := newFakeAdminRepo()
	seedAdmin(t, repo, "admin", "admin", RoleSuperAdmin, StatusActive)
	uc := NewAdminUsecase(repo, nil)

	got, err := uc.LoginByUsername(context.Background(), " admin ", "admin")
	if err != nil {
		t.Fatalf("expected login success, got error: %v", err)
	}
	if got.Username != "admin" || got.Role != RoleSuperAdmin {
		t.Fatalf("登录结果异常: %+v", got)
	}
	if got.LastLoginAt == nil || repo.lastLogin.IsZero() {
		t.Fatal("应更新 last_login_at")
	}
}

func TestLoginByUsername_WrongPassword(t *testing.T) {
	repo := newFakeAdminRepo()
	seedAdmin(t, repo, "admin", "admin", RoleAdmin, StatusActive)
	uc := NewAdminUsecase(repo, nil)

	_, err := uc.LoginByUsername(context.Background(), "admin", "wrong")
	if err == nil || errors.Code(err) != 401 {
		t.Fatalf("expected 401, got %v", err)
	}
}

func TestLoginByUsername_UserNotFound(t *testing.T) {
	repo := newFakeAdminRepo()
	uc := NewAdminUsecase(repo, nil)

	_, err := uc.LoginByUsername(context.Background(), "ghost", "admin")
	if err == nil || errors.Code(err) != 401 {
		t.Fatalf("expected 401, got %v", err)
	}
	if errors.Is(err, ErrAdminNotFound) {
		t.Fatal("login must not leak ErrAdminNotFound")
	}
}

func TestLoginByUsername_Disabled(t *testing.T) {
	repo := newFakeAdminRepo()
	seedAdmin(t, repo, "admin", "admin", RoleAdmin, StatusDisabled)
	uc := NewAdminUsecase(repo, nil)

	_, err := uc.LoginByUsername(context.Background(), "admin", "admin")
	if errors.Reason(err) != errors.Reason(ErrAdminDisabled) {
		t.Fatalf("停用账号应返回 ErrAdminDisabled，实际=%v", err)
	}
}

func TestCreateAdmin_ValidationAndHash(t *testing.T) {
	repo := newFakeAdminRepo()
	uc := NewAdminUsecase(repo, nil)
	ctx := context.Background()

	invalid := []*Admin{
		nil,
		{Username: " ", Password: "secret123", Role: RoleCS},
		{Username: "cs01", Password: "short", Role: RoleCS},
		{Username: "cs01", Password: "secret123", Role: "other"},
	}
	for _, in := range invalid {
		_, err := uc.CreateAdmin(ctx, in)
		if errors.Reason(err) != errors.Reason(ErrInvalidAdminParameter) {
			t.Fatalf("期望 ErrInvalidAdminParameter，实际=%v", err)
		}
	}

	created, err := uc.CreateAdmin(ctx, &Admin{Username: " cs01 ", Name: " 客服小李 ", Password: "secret123", Role: RoleCS})
	if err != nil {
		t.Fatalf("创建管理员失败: %v", err)
	}
	if created.Username != "cs01" || created.Name != "客服小李" || created.Status != StatusActive || created.Password != "" {
		t.Fatalf("创建结果异常: %+v", created)
	}
	stored := repo.created[0]
	if stored.PasswordHash == "secret123" {
		t.Fatal("密码不应明文保存")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(stored.PasswordHash), []byte("secret123")); err != nil {
		t.Fatalf("密码哈希不正确: %v", err)
	}
	// 重复账号
	_, err = uc.CreateAdmin(ctx, &Admin{Username: "cs01", Password: "secret123", Role: RoleCS})
	if errors.Reason(err) != errors.Reason(ErrAdminUsernameExists) {
		t.Fatalf("重复账号应返回 ErrAdminUsernameExists，实际=%v", err)
	}
}

func TestUpdateAndDeleteAdmin(t *testing.T) {
	repo := newFakeAdminRepo()
	a := seedAdmin(t, repo, "admin2", "secret123", RoleAdmin, StatusActive)
	uc := NewAdminUsecase(repo, nil)
	ctx := context.Background()

	// 空密码不修改，其他字段更新
	updated, err := uc.UpdateAdmin(ctx, &Admin{ID: a.ID, Username: "admin2", Name: "新名字", Role: RoleCS, Status: StatusDisabled, Password: ""})
	if err != nil {
		t.Fatalf("更新失败: %v", err)
	}
	if updated.Name != "新名字" || updated.Role != RoleCS || updated.Status != StatusDisabled {
		t.Fatalf("更新字段异常: %+v", updated)
	}
	if updated.PasswordHash != a.PasswordHash {
		t.Fatal("空密码不应修改哈希")
	}
	// 重置密码：弱密码拒绝
	_, err = uc.UpdateAdmin(ctx, &Admin{ID: a.ID, Username: "admin2", Password: "123"})
	if errors.Reason(err) != errors.Reason(ErrInvalidAdminParameter) {
		t.Fatalf("弱密码应拒绝: %v", err)
	}
	// 合法重置
	if _, err := uc.UpdateAdmin(ctx, &Admin{ID: a.ID, Username: "admin2", Password: "newpass123"}); err != nil {
		t.Fatalf("重置密码失败: %v", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(repo.byID[a.ID].PasswordHash), []byte("newpass123")); err != nil {
		t.Fatalf("新密码哈希异常: %v", err)
	}
	// 删除即停用
	if err := uc.DeleteAdmin(ctx, a.ID); err != nil {
		t.Fatalf("停用失败: %v", err)
	}
	if repo.byID[a.ID].Status != StatusDisabled {
		t.Fatal("删除应置为 disabled")
	}
	if err := uc.DeleteAdmin(ctx, uuid.New()); errors.Reason(err) != errors.Reason(ErrAdminNotFound) {
		t.Fatalf("不存在应返回 ErrAdminNotFound: %v", err)
	}
}
