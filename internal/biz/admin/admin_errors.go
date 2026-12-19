package admin

import (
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
)
