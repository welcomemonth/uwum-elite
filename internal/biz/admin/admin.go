package admin

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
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

// TokenRevoker 是管理员 token 吊销接口，由 pkg/auth 的吊销存储实现。
type TokenRevoker interface {
	RevokeAdminTokens(adminID uuid.UUID)
	RevokeToken(jti string, expiresAt time.Time)
}

type defaultTokenRevoker struct{}

func (defaultTokenRevoker) RevokeAdminTokens(adminID uuid.UUID) {
	auth.DefaultRevocationStore().RevokeAdminTokens(adminID)
}

func (defaultTokenRevoker) RevokeToken(jti string, expiresAt time.Time) {
	auth.DefaultRevocationStore().RevokeToken(jti, expiresAt)
}

// AdminUsecaseOption 用于测试或宿主注入锁定/吊销/时钟依赖。
type AdminUsecaseOption func(*AdminUsecase)

// WithLockout 注入自定义登录失败锁定器。
func WithLockout(lockout *LoginLockout) AdminUsecaseOption {
	return func(uc *AdminUsecase) { uc.lockout = lockout }
}

// WithTokenRevoker 注入自定义 token 吊销器。
func WithTokenRevoker(revoker TokenRevoker) AdminUsecaseOption {
	return func(uc *AdminUsecase) {
		if revoker != nil {
			uc.revoker = revoker
		}
	}
}

// WithClock 注入时钟（用于登录锁定过期测试）。
func WithClock(now func() time.Time) AdminUsecaseOption {
	return func(uc *AdminUsecase) {
		if now != nil {
			uc.now = now
		}
	}
}

// AdminUsecase 负责管理员登录、账号管理与角色校验。
type AdminUsecase struct {
	admin    AdminRepo
	recorder audit.Recorder
	lockout  *LoginLockout
	revoker  TokenRevoker
	now      func() time.Time
}

// NewAdminUsecase 创建管理员用例。
func NewAdminUsecase(repo AdminRepo, recorder audit.Recorder) *AdminUsecase {
	return NewAdminUsecaseWithOptions(repo, recorder)
}

// NewAdminUsecaseWithOptions 创建支持依赖注入的管理员用例。
func NewAdminUsecaseWithOptions(repo AdminRepo, recorder audit.Recorder, opts ...AdminUsecaseOption) *AdminUsecase {
	uc := &AdminUsecase{
		admin:    repo,
		recorder: recorder,
		revoker:  defaultTokenRevoker{},
		now:      time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(uc)
		}
	}
	if uc.now == nil {
		uc.now = time.Now
	}
	if uc.lockout == nil {
		uc.lockout = NewLoginLockout(DefaultLockoutPolicy(), uc.now)
	}
	if uc.revoker == nil {
		uc.revoker = defaultTokenRevoker{}
	}
	return uc
}

// recordLogin 记录登录相关审计；登录失败按系统动作处理（admin_id 为空）。
func (uc *AdminUsecase) recordLogin(ctx context.Context, adminID *uuid.UUID, targetID, username string, success bool, reason string, extra map[string]any) {
	detail := map[string]any{"username": username, "success": success}
	if reason != "" {
		detail["reason"] = reason
	}
	for k, v := range extra {
		detail[k] = v
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: audit.ActionAdminLogin,
		TargetType: "admin", TargetID: targetID, Detail: detail,
	})
}

// LoginByUsername 使用账号密码登录，校验停用状态并更新最近登录时间。
func (uc *AdminUsecase) LoginByUsername(ctx context.Context, username, password string) (*Admin, error) {
	return uc.LoginByUsernameWithIP(ctx, username, password, "")
}

// LoginByUsernameWithIP 在登录时带上来源 IP，用于账号主锁定与 IP 辅助锁定。
func (uc *AdminUsecase) LoginByUsernameWithIP(ctx context.Context, username, password, ip string) (*Admin, error) {
	username = strings.TrimSpace(username)
	ip = strings.TrimSpace(ip)

	// IP 维度辅助锁定：同一 IP 短时间跨账号大量失败时拒绝继续尝试。
	if ip != "" {
		if locked, remaining := uc.lockout.CheckIP(ip); locked {
			uc.recordLogin(ctx, nil, "", username, false, "admin_locked", map[string]any{"ip": ip})
			return nil, AdminLockedError(remaining)
		}
	}
	if username == "" || password == "" {
		uc.recordLogin(ctx, nil, "", username, false, "invalid_credentials", nil)
		return nil, ErrInvalidCredentials
	}
	// 账号维度主锁定：锁定期间即使密码正确也返回统一锁定 reason。
	if locked, remaining := uc.lockout.CheckAccount(username); locked {
		uc.recordLogin(ctx, nil, "", username, false, "admin_locked", map[string]any{"ip": ip})
		return nil, AdminLockedError(remaining)
	}

	user, err := uc.admin.FindByUsername(ctx, username)
	if err != nil {
		return uc.loginFailed(ctx, "", username, ip, "invalid_credentials")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return uc.loginFailed(ctx, user.ID.String(), username, ip, "invalid_credentials")
	}
	if user.Status != StatusActive {
		uc.recordLogin(ctx, nil, user.ID.String(), username, false, "admin_disabled", map[string]any{"ip": ip})
		return nil, ErrAdminDisabled
	}

	uc.lockout.Reset(username, ip)
	now := uc.now().UTC()
	if err := uc.admin.UpdateLastLogin(ctx, user.ID, now); err == nil {
		user.LastLoginAt = &now
		user.UpdatedAt = now
	}
	adminID := user.ID
	uc.recordLogin(ctx, &adminID, user.ID.String(), user.Username, true, "", map[string]any{"role": user.Role})
	return user, nil
}

// loginFailed 记录失败密码并累计账号/IP 失败次数；达到阈值返回锁定错误。
func (uc *AdminUsecase) loginFailed(ctx context.Context, targetID, username, ip, reason string) (*Admin, error) {
	uc.recordLogin(ctx, nil, targetID, username, false, reason, map[string]any{"ip": ip})
	accountLocked, ipLocked, remaining := uc.lockout.RecordFailure(username, ip)
	if !accountLocked && !ipLocked {
		return nil, ErrInvalidCredentials
	}
	// 触发锁定时记录系统动作审计（admin_id 为空，不泄露账号是否存在）。
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: nil, Action: audit.ActionAdminLoginLocked,
		TargetType: "admin", TargetID: targetID,
		Detail: map[string]any{
			"username": username, "ip": ip,
			"account_locked": accountLocked, "ip_locked": ipLocked,
		},
	})
	return nil, AdminLockedError(remaining)
}

// Logout 记录登出并吊销当前 token（若上下文携带 jti/过期时间）。
func (uc *AdminUsecase) Logout(ctx context.Context, adminID uuid.UUID) error {
	current, err := uc.admin.FindByID(ctx, adminID)
	if err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: &adminID, Action: audit.ActionAdminLogout,
		TargetType: "admin", TargetID: adminID.String(),
		Detail: audit.Change(nil, map[string]any{"username": current.Username}),
	})
	// 登出黑名单：只吊销当前登录 token，不影响该账号其他会话与角色 token。
	if a, ok := auth.FromContext(ctx); ok && a != nil && a.ID != "" {
		expiresAt := uc.now().Add(24 * time.Hour)
		if a.ExpiresAt != nil {
			expiresAt = a.ExpiresAt.Time
		}
		uc.revoker.RevokeToken(a.ID, expiresAt)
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
	created, err := uc.admin.CreateAdmin(ctx, a)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAdminCreate, "admin", created.ID.String(),
		audit.Change(nil, map[string]any{
			"username": created.Username, "name": created.Name,
			"role": created.Role, "status": created.Status,
		})))
	return created, nil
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
	passwordChanged := a.Password != ""
	if passwordChanged {
		if utf8.RuneCountInString(a.Password) < minPasswordLength {
			return nil, ErrInvalidAdminParameter
		}
	}
	current, err := uc.admin.FindByID(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	if passwordChanged {
		hashed, err := hashPassword(a.Password)
		if err != nil {
			return nil, err
		}
		a.PasswordHash = hashed
		a.Password = ""
	}
	updated, err := uc.admin.UpdateAdmin(ctx, a)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAdminUpdate, "admin", updated.ID.String(),
		audit.Change(
			map[string]any{"username": current.Username, "name": current.Name, "role": current.Role, "status": current.Status},
			map[string]any{
				"username": updated.Username, "name": updated.Name, "role": updated.Role,
				"status": updated.Status, "password_changed": passwordChanged,
			},
		)))
	// 停用、角色变更或重置密码后，吊销该账号已签发 token（旧 token 立即失效）。
	if updated.Status != StatusActive || updated.Role != current.Role || passwordChanged {
		uc.revoker.RevokeAdminTokens(updated.ID)
	}
	return updated, nil
}

// DeleteAdmin 停用管理员账号。
func (uc *AdminUsecase) DeleteAdmin(ctx context.Context, id uuid.UUID) error {
	current, err := uc.admin.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if err := uc.admin.DeleteAdmin(ctx, id); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAdminDelete, "admin", id.String(),
		audit.Change(
			map[string]any{"username": current.Username, "status": current.Status},
			map[string]any{"status": StatusDisabled},
		)))
	// 停用账号后立即吊销其已签发 token。
	uc.revoker.RevokeAdminTokens(id)
	return nil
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
