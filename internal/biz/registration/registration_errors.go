package registration

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	registrationv1 "github.com/welcomemonth/uwum-elite/api/registration/v1"
)

var (
	// ErrRegistrationNotFound 表示报名单不存在。
	ErrRegistrationNotFound = errors.NotFound(registrationv1.ErrorReason_REGISTRATION_NOT_FOUND.String(), "报名单不存在")
	// ErrInvalidRegistrationID 表示报名单 ID 不是合法 UUID。
	ErrInvalidRegistrationID = errors.BadRequest(registrationv1.ErrorReason_INVALID_REGISTRATION_ID.String(), "报名单 ID 不合法")
	// ErrRegistrationGroupConflict 表示同一报名单元已有进行中报名。
	ErrRegistrationGroupConflict = errors.Conflict(registrationv1.ErrorReason_REGISTRATION_GROUP_CONFLICT.String(), "该报名单元已有进行中报名")
	// ErrRegistrationLevelConflict 表示同一赛事同一选手同一组别级别已有进行中报名。
	ErrRegistrationLevelConflict = errors.Conflict(registrationv1.ErrorReason_REGISTRATION_LEVEL_CONFLICT.String(), "该选手在本赛事该组别已有进行中报名")
	// ErrInvalidRegistrationStatus 表示报名当前状态不允许该操作。
	ErrInvalidRegistrationStatus = errors.BadRequest(registrationv1.ErrorReason_INVALID_REGISTRATION_STATUS.String(), "报名当前状态不允许该操作")
)

// invalidRegistrationParam 构造参数校验错误。
func invalidRegistrationParam(format string, args ...any) error {
	return errors.BadRequest(
		registrationv1.ErrorReason_INVALID_REGISTRATION_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// invalidRegistrationStatus 构造状态流转错误。
func invalidRegistrationStatus(format string, args ...any) error {
	return errors.BadRequest(
		registrationv1.ErrorReason_INVALID_REGISTRATION_STATUS.String(),
		fmt.Sprintf(format, args...),
	).WithCause(ErrInvalidRegistrationStatus)
}
