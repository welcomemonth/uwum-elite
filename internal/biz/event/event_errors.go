package event

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
)

var (
	// ErrEventNotFound 表示赛事不存在。
	ErrEventNotFound = errors.NotFound(eventv1.ErrorReason_EVENT_NOT_FOUND.String(), "赛事不存在")
	// ErrInvalidEventID 表示赛事 ID 不是合法 UUID。
	ErrInvalidEventID = errors.BadRequest(eventv1.ErrorReason_INVALID_EVENT_ID.String(), "赛事 ID 不合法")
)

// invalidEventParam 构造参数校验错误，reason 固定为 INVALID_EVENT_PARAMETER。
func invalidEventParam(format string, args ...any) error {
	return errors.BadRequest(
		eventv1.ErrorReason_INVALID_EVENT_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// invalidEventStatus 构造状态流转错误，reason 固定为 INVALID_EVENT_STATUS。
func invalidEventStatus(format string, args ...any) error {
	return errors.BadRequest(
		eventv1.ErrorReason_INVALID_EVENT_STATUS.String(),
		fmt.Sprintf(format, args...),
	)
}
