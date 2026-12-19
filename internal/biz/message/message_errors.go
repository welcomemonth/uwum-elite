package message

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	messagev1 "github.com/welcomemonth/uwum-elite/api/message/v1"
)

var (
	// ErrMessageNotFound 表示通知记录不存在。
	ErrMessageNotFound = errors.NotFound(messagev1.ErrorReason_MESSAGE_NOT_FOUND.String(), "通知记录不存在")
	// ErrInvalidMessageID 表示通知 ID 不是合法 UUID。
	ErrInvalidMessageID = errors.BadRequest(messagev1.ErrorReason_INVALID_MESSAGE_ID.String(), "通知 ID 不合法")
	// ErrMessageAttemptsExceeded 表示已达到最大发送重试次数。
	ErrMessageAttemptsExceeded = errors.BadRequest(messagev1.ErrorReason_MESSAGE_ATTEMPTS_EXCEEDED.String(), "已达到最大发送重试次数")
)

// invalidMessageParam 构造参数校验错误。
func invalidMessageParam(format string, args ...any) error {
	return errors.BadRequest(
		messagev1.ErrorReason_INVALID_MESSAGE_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
