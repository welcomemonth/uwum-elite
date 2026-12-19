package admin

import (
	"fmt"
	"math"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	v1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
)

var (
	// ErrAdminNotFound 管理员不存在。
	ErrAdminNotFound = errors.NotFound(v1.ErrorReason_ADMIN_NOT_FOUND.String(), "admin not found")
	// ErrInvalidCredentials 登录失败（不区分账号不存在与密码错误）。
	ErrInvalidCredentials = errors.Unauthorized(v1.ErrorReason_INVALID_CREDENTIALS.String(), "invalid credentials")
	// ErrInvalidAdminID 管理员 ID 不是合法 UUID。
	ErrInvalidAdminID = errors.BadRequest(v1.ErrorReason_INVALID_ADMIN_ID.String(), "invalid admin id")
	// ErrAdminUsernameExists 登录账号已存在。
	ErrAdminUsernameExists = errors.Conflict(v1.ErrorReason_ADMIN_USERNAME_EXISTS.String(), "登录账号已存在")
	// ErrInvalidAdminParameter 管理员字段校验失败。
	ErrInvalidAdminParameter = errors.BadRequest(v1.ErrorReason_INVALID_ADMIN_PARAMETER.String(), "管理员字段不合法")
	// ErrAdminDisabled 账号已停用。
	ErrAdminDisabled = errors.Forbidden(v1.ErrorReason_ADMIN_DISABLED.String(), "账号已停用")
	// ErrAdminLocked 登录失败次数过多导致账号/IP 临时锁定。
	ErrAdminLocked = errors.Unauthorized(v1.ErrorReason_ADMIN_LOGIN_LOCKED.String(), "账号已锁定，请稍后再试")
)

// AdminLockedError 构造锁定错误，message 包含剩余锁定分钟数。
func AdminLockedError(remaining time.Duration) error {
	minutes := int(math.Ceil(remaining.Minutes()))
	if minutes < 1 {
		minutes = 1
	}
	return errors.Unauthorized(
		v1.ErrorReason_ADMIN_LOGIN_LOCKED.String(),
		fmt.Sprintf("账号已锁定，请在 %d 分钟后重试", minutes),
	)
}
