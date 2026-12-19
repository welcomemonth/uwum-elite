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

	// ErrEventGroupNotFound 表示赛事组别不存在。
	ErrEventGroupNotFound = errors.NotFound(eventv1.ErrorReason_EVENT_GROUP_NOT_FOUND.String(), "赛事组别不存在")
	// ErrInvalidEventGroupID 表示赛事组别 ID 不是合法 UUID。
	ErrInvalidEventGroupID = errors.BadRequest(eventv1.ErrorReason_INVALID_EVENT_GROUP_ID.String(), "赛事组别 ID 不合法")
	// ErrEventGroupAlreadyExists 表示同一赛事下组别×舞种重复。
	ErrEventGroupAlreadyExists = errors.Conflict(eventv1.ErrorReason_EVENT_GROUP_ALREADY_EXISTS.String(), "该赛事组别已存在")
	// ErrEventGroupFull 表示组别名额已满。
	ErrEventGroupFull = errors.Conflict(eventv1.ErrorReason_EVENT_GROUP_FULL.String(), "组别名额已满")
	// ErrEventGroupDisabled 表示组别已关闭。
	ErrEventGroupDisabled = errors.BadRequest(eventv1.ErrorReason_EVENT_GROUP_DISABLED.String(), "组别已关闭")
)

// groupErrorReasonInvalidParameter 是组别参数校验错误使用的 reason。
var groupErrorReasonInvalidParameter = eventv1.ErrorReason_INVALID_EVENT_GROUP_PARAMETER.String()

// invalidEventParamWithReason 按指定 reason 构造参数校验错误。
func invalidEventParamWithReason(reason, format string, args ...any) error {
	return errors.BadRequest(reason, fmt.Sprintf(format, args...))
}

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
