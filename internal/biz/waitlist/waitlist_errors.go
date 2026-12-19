package waitlist

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	waitlistv1 "github.com/welcomemonth/uwum-elite/api/waitlist/v1"
)

var (
	// ErrWaitlistNotFound 表示候补记录不存在。
	ErrWaitlistNotFound = errors.NotFound(waitlistv1.ErrorReason_WAITLIST_NOT_FOUND.String(), "候补记录不存在")
	// ErrInvalidWaitlistID 表示候补 ID 不是合法 UUID。
	ErrInvalidWaitlistID = errors.BadRequest(waitlistv1.ErrorReason_INVALID_WAITLIST_ID.String(), "候补 ID 不合法")
	// ErrWaitlistAlreadyExists 表示同一选手在同一报名单元已有等待中的候补。
	ErrWaitlistAlreadyExists = errors.Conflict(waitlistv1.ErrorReason_WAITLIST_ALREADY_EXISTS.String(), "该选手已在候补队列中")
	// ErrInvalidWaitlistStatus 表示当前候补状态不允许该操作。
	ErrInvalidWaitlistStatus = errors.BadRequest(waitlistv1.ErrorReason_INVALID_WAITLIST_STATUS.String(), "候补当前状态不允许该操作")
)

// invalidWaitlistParam 构造参数校验错误。
func invalidWaitlistParam(format string, args ...any) error {
	return errors.BadRequest(
		waitlistv1.ErrorReason_INVALID_WAITLIST_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// invalidWaitlistStatus 构造状态流转错误。
func invalidWaitlistStatus(format string, args ...any) error {
	return errors.BadRequest(
		waitlistv1.ErrorReason_INVALID_WAITLIST_STATUS.String(),
		fmt.Sprintf(format, args...),
	)
}
