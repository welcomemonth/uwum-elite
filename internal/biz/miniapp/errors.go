package miniapp

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
)

// 小程序报名下单领域错误。
var (
	// ErrInvalidRegistrationRequest 表示报名请求参数校验失败。
	ErrInvalidRegistrationRequest = errors.BadRequest(
		miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String(), "报名参数不合法")
	// ErrGroupLevelMismatch 表示选手出生年份与所选组别级别不匹配。
	ErrGroupLevelMismatch = errors.BadRequest(
		miniappv1.ErrorReason_GROUP_LEVEL_MISMATCH.String(), "选手年龄不符合所选组别要求")
	// ErrRegistrationRequestConflict 表示同一 request_id 对应订单已结束，不可复用。
	ErrRegistrationRequestConflict = errors.Conflict(
		miniappv1.ErrorReason_REGISTRATION_REQUEST_CONFLICT.String(), "该请求对应的订单已结束，请重新提交报名")
	// ErrWaitlistGroupNotFull 表示所选组别名额未满，无需提交候补。
	ErrWaitlistGroupNotFull = errors.BadRequest(
		miniappv1.ErrorReason_WAITLIST_GROUP_NOT_FULL.String(), "所选组别名额未满，无需候补")
	// ErrWaitlistCannotCancel 表示候补已通知或已转报名，不可自助取消。
	ErrWaitlistCannotCancel = errors.BadRequest(
		miniappv1.ErrorReason_WAITLIST_CANNOT_CANCEL.String(), "候补已通知或已转报名，不可取消")
	// ErrInvalidMiniappListParam 表示我的列表分页参数非法。
	ErrInvalidMiniappListParam = errors.BadRequest(
		miniappv1.ErrorReason_INVALID_MINAPP_LIST_PARAMETER.String(), "分页参数不合法")
	// ErrInvalidMiniappParam 表示小程序通用参数校验失败。
	ErrInvalidMiniappParam = errors.BadRequest(
		miniappv1.ErrorReason_INVALID_MINAPP_PARAMETER.String(), "参数不合法")
)

// invalidWaitlistParam 构造小程序候补参数校验错误。
func invalidWaitlistParam(format string, args ...any) error {
	return errors.BadRequest(
		miniappv1.ErrorReason_INVALID_MINAPP_WAITLIST_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// invalidMiniappParam 构造小程序公开接口参数校验错误。
func invalidMiniappParam(format string, args ...any) error {
	return errors.BadRequest(
		miniappv1.ErrorReason_INVALID_MINAPP_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// invalidRegistrationParam 构造小程序报名参数校验错误。
func invalidRegistrationParam(format string, args ...any) error {
	return errors.BadRequest(
		miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
