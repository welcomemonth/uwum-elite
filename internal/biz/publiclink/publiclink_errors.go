package publiclink

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	publiclinkv1 "github.com/welcomemonth/uwum-elite/api/publiclink/v1"
)

var (
	// ErrPublicLinkNotFound 表示公共链接不存在。
	ErrPublicLinkNotFound = errors.NotFound(publiclinkv1.ErrorReason_PUBLIC_LINK_NOT_FOUND.String(), "公共链接不存在")
	// ErrInvalidPublicLinkID 表示公共链接 ID 不是合法 UUID。
	ErrInvalidPublicLinkID = errors.BadRequest(publiclinkv1.ErrorReason_INVALID_PUBLIC_LINK_ID.String(), "公共链接 ID 不合法")
	// ErrPublicLinkDisabled 表示链接已停用。
	ErrPublicLinkDisabled = errors.BadRequest(publiclinkv1.ErrorReason_PUBLIC_LINK_DISABLED.String(), "公共链接已停用")
	// ErrPublicLinkExpired 表示链接不在有效期内。
	ErrPublicLinkExpired = errors.BadRequest(publiclinkv1.ErrorReason_PUBLIC_LINK_EXPIRED.String(), "公共链接不在有效期内")
	// ErrPublicLinkTokenConflict 表示 token 生成冲突。
	ErrPublicLinkTokenConflict = errors.Conflict(publiclinkv1.ErrorReason_PUBLIC_LINK_TOKEN_CONFLICT.String(), "公共链接 token 生成冲突")
)

// invalidPublicLinkParam 构造参数校验错误。
func invalidPublicLinkParam(format string, args ...any) error {
	return errors.BadRequest(
		publiclinkv1.ErrorReason_INVALID_PUBLIC_LINK_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
