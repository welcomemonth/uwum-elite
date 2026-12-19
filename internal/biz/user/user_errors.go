package user

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	userv1 "github.com/welcomemonth/uwum-elite/api/user/v1"
)

var (
	// ErrUserNotFound 表示用户不存在。
	ErrUserNotFound = errors.NotFound(userv1.ErrorReason_USER_NOT_FOUND.String(), "用户不存在")
	// ErrInvalidUserID 表示用户 ID 不是合法 UUID。
	ErrInvalidUserID = errors.BadRequest(userv1.ErrorReason_INVALID_USER_ID.String(), "用户 ID 不合法")
	// ErrUserBlocked 表示用户已被封禁，不允许登录或操作。
	ErrUserBlocked = errors.Forbidden(userv1.ErrorReason_USER_BLOCKED.String(), "用户已被封禁")
	// ErrUserUnionIDConflict 表示 unionid 冲突（已被占用或与当前身份不一致）。
	ErrUserUnionIDConflict = errors.Conflict(userv1.ErrorReason_USER_UNION_ID_CONFLICT.String(), "unionid 冲突，需人工合并账号")
	// ErrUserIdentityConflict 表示微信子身份 (app_id, openid) 已存在。
	ErrUserIdentityConflict = errors.Conflict(userv1.ErrorReason_USER_IDENTITY_CONFLICT.String(), "微信身份已存在")
	// ErrWechatCodeInvalid 表示微信授权 code 为空、无效或已使用。
	ErrWechatCodeInvalid = errors.BadRequest(userv1.ErrorReason_USER_WECHAT_CODE_INVALID.String(), "微信授权 code 无效或已使用")
	// ErrWechatAPIError 表示微信接口调用失败。
	ErrWechatAPIError = errors.ServiceUnavailable(userv1.ErrorReason_USER_WECHAT_API_ERROR.String(), "微信接口调用失败")
)

// invalidUserParam 构造参数校验错误。
func invalidUserParam(format string, args ...any) error {
	return errors.BadRequest(
		userv1.ErrorReason_INVALID_USER_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
