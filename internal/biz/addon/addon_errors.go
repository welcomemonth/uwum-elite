package addon

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	addonv1 "github.com/welcomemonth/uwum-elite/api/addon/v1"
)

var (
	// ErrAddOnServiceNotFound 表示增值服务不存在。
	ErrAddOnServiceNotFound = errors.NotFound(addonv1.ErrorReason_ADD_ON_SERVICE_NOT_FOUND.String(), "增值服务不存在")
	// ErrInvalidAddOnServiceID 表示增值服务 ID 不是合法 UUID。
	ErrInvalidAddOnServiceID = errors.BadRequest(addonv1.ErrorReason_INVALID_ADD_ON_SERVICE_ID.String(), "增值服务 ID 不合法")
)

// invalidAddOnParam 构造参数校验错误。
func invalidAddOnParam(format string, args ...any) error {
	return errors.BadRequest(
		addonv1.ErrorReason_INVALID_ADD_ON_SERVICE_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
