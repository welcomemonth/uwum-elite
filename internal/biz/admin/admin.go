package admin

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"golang.org/x/crypto/bcrypt"
)

// 管理员角色枚举（与数据库文档 v6 保持一致）。
const (
	RoleSuperAdmin = "super_admin"
	RoleAdmin      = "admin"
	RoleCS         = "cs"
)

// 管理员状态枚举。
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

// 密码最短长度。
const minPasswordLength = 8

// Admin 是后台管理员账号领域模型。
type Admin struct {
	ID           uuid.UUID
	Username     string
	Name         string
	PasswordHash string
	// Password 仅在创建/重置密码时承载明文输入，不落库。
	Password    string
	Role        string
	Status      string
	LastLoginAt *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// AdminRepo 是管理员账号的持久化接口，由 data 层实现。
type AdminRepo interface {
	FindByID(context.Context, uuid.UUID) (*Admin, error)
	FindByUsername(context.Context, string) (*Admin, error)
	ListAdmins(context.Context, ...biz.ListOption) ([]*Admin, error)
	CreateAdmin(context.Context, *Admin) (*Admin, error)
	UpdateAdmin(context.Context, *Admin) (*Admin, error)
	// DeleteAdmin 停用账号。
	DeleteAdmin(context.Context, uuid.UUID) error
	UpdateLastLogin(context.Context, uuid.UUID, time.Time) error
}

// AdminUsecase 负责管理员登录、账号管理与角色校验。
type AdminUsecase struct {
	admin AdminRepo
}

// NewAdminUsecase 创建管理员用例。
func NewAdminUsecase(repo AdminRepo) *AdminUsecase {
	return &AdminUsecase{admin: repo}
}

// LoginByUsername 使用账号密码登录，校验停用状态并更新最近登录时间。
func (uc *AdminUsecase) LoginByUsername(ctx context.Context, username, password string) (*Admin, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return nil, ErrInvalidCredentials
	}
	user, err := uc.admin.FindByUsername(ctx, username)
	if err != nil {
		return nil, ErrInvalidCredentials
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, ErrInvalidCredentials
	}
	if user.Status != StatusActive {
		return nil, ErrAdminDisabled
	}
	now := time.Now().UTC()
	if err := uc.admin.UpdateLastLogin(ctx, user.ID, now); err == nil {
		user.LastLoginAt = &now
		user.UpdatedAt = now
	}
	return user, nil
}

// Logout 记录登出。
func (uc *AdminUsecase) Logout(ctx context.Context, adminID uuid.UUID) error {
	if _, err := uc.admin.FindByID(ctx, adminID); err != nil {
		return err
	}
	return nil
}

// GetAdmin 按 ID 查询管理员。
func (uc *AdminUsecase) GetAdmin(ctx context.Context, id uuid.UUID) (*Admin, error) {
	return uc.admin.FindByID(ctx, id)
}

// ListAdmins 分页查询管理员列表。
func (uc *AdminUsecase) ListAdmins(ctx context.Context, opts ...biz.ListOption) ([]*Admin, error) {
	return uc.admin.ListAdmins(ctx, opts...)
}

// CreateAdmin 创建管理员账号：校验账号/密码/角色并哈希密码。
func (uc *AdminUsecase) CreateAdmin(ctx context.Context, a *Admin) (*Admin, error) {
	if a == nil {
		return nil, ErrInvalidAdminParameter
	}
	a.Username = strings.TrimSpace(a.Username)
	a.Name = strings.TrimSpace(a.Name)
	a.Role = strings.TrimSpace(a.Role)
	if a.Username == "" {
		return nil, ErrInvalidAdminParameter
	}
	if utf8.RuneCountInString(a.Password) < minPasswordLength {
		return nil, ErrInvalidAdminParameter
	}
	if !validRole(a.Role) {
		return nil, ErrInvalidAdminParameter
	}
	hashed, err := hashPassword(a.Password)
	if err != nil {
		return nil, err
	}
	a.PasswordHash = hashed
	a.Password = ""
	a.Status = StatusActive
	a.LastLoginAt = nil
	return uc.admin.CreateAdmin(ctx, a)
}

// UpdateAdmin 更新管理员姓名/角色/状态/密码（空密码表示不修改）。
func (uc *AdminUsecase) UpdateAdmin(ctx context.Context, a *Admin) (*Admin, error) {
	if a == nil {
		return nil, ErrInvalidAdminParameter
	}
	a.Username = strings.TrimSpace(a.Username)
	a.Name = strings.TrimSpace(a.Name)
	a.Role = strings.TrimSpace(a.Role)
	a.Status = strings.TrimSpace(a.Status)
	if a.Role != "" && !validRole(a.Role) {
		return nil, ErrInvalidAdminParameter
	}
	if a.Status != "" && a.Status != StatusActive && a.Status != StatusDisabled {
		return nil, ErrInvalidAdminParameter
	}
	if a.Password != "" {
		if utf8.RuneCountInString(a.Password) < minPasswordLength {
			return nil, ErrInvalidAdminParameter
		}
		hashed, err := hashPassword(a.Password)
		if err != nil {
			return nil, err
		}
		a.PasswordHash = hashed
		a.Password = ""
	}
	return uc.admin.UpdateAdmin(ctx, a)
}

// DeleteAdmin 停用管理员账号。
func (uc *AdminUsecase) DeleteAdmin(ctx context.Context, id uuid.UUID) error {
	return uc.admin.DeleteAdmin(ctx, id)
}

func validRole(role string) bool {
	switch role {
	case RoleSuperAdmin, RoleAdmin, RoleCS:
		return true
	default:
		return false
	}
}

func hashPassword(password string) (string, error) {
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hashed), nil
}
