package lottery

import (
	"fmt"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	lotteryv1 "github.com/welcomemonth/uwum-elite/api/lottery/v1"
)

var (
	// ErrLotterySessionNotFound 表示抽签会话不存在。
	ErrLotterySessionNotFound = errors.NotFound(lotteryv1.ErrorReason_LOTTERY_SESSION_NOT_FOUND.String(), "抽签会话不存在")
	// ErrInvalidLotterySessionID 表示抽签会话 ID 不是合法 UUID。
	ErrInvalidLotterySessionID = errors.BadRequest(lotteryv1.ErrorReason_INVALID_LOTTERY_SESSION_ID.String(), "抽签会话 ID 不合法")
	// ErrInvalidLotteryEntryID 表示抽签条目 ID 不是合法 UUID。
	ErrInvalidLotteryEntryID = errors.BadRequest(lotteryv1.ErrorReason_INVALID_LOTTERY_ENTRY_ID.String(), "抽签条目 ID 不合法")
	// ErrLotteryEntryNotFound 表示抽签条目不存在。
	ErrLotteryEntryNotFound = errors.NotFound(lotteryv1.ErrorReason_LOTTERY_ENTRY_NOT_FOUND.String(), "抽签条目不存在")
	// ErrLotteryEntryDuplicate 表示同一场次同一选手同一舞种条目重复。
	ErrLotteryEntryDuplicate = errors.Conflict(lotteryv1.ErrorReason_LOTTERY_ENTRY_DUPLICATE.String(), "抽签条目重复")
	// ErrLotteryEntryAlreadyDrawn 表示条目已抽签。
	ErrLotteryEntryAlreadyDrawn = errors.BadRequest(lotteryv1.ErrorReason_LOTTERY_ENTRY_ALREADY_DRAWN.String(), "该条目已完成抽签")
	// ErrLotteryGroupNotFound 表示指定的字母分组不存在。
	ErrLotteryGroupNotFound = errors.NotFound(lotteryv1.ErrorReason_LOTTERY_GROUP_NOT_FOUND.String(), "字母分组不存在")
	// ErrLotteryNoSlot 表示无可用分组或槽位。
	ErrLotteryNoSlot = errors.Conflict(lotteryv1.ErrorReason_LOTTERY_NO_SLOT.String(), "无可用分组或槽位")
	// ErrLotteryH5Unauthorized 表示抽签 H5 未完成公众号网页授权或授权已过期。
	ErrLotteryH5Unauthorized = errors.Unauthorized(lotteryv1.ErrorReason_LOTTERY_H5_UNAUTHORIZED.String(), "请先完成微信授权")
	// ErrLotteryH5LinkDisabled 表示抽签 H5 关联的公开链接已停用。
	ErrLotteryH5LinkDisabled = errors.Conflict(lotteryv1.ErrorReason_LOTTERY_H5_LINK_DISABLED.String(), "抽签链接已停用")
	// ErrLotteryH5NotStarted 表示抽签尚未开始。
	ErrLotteryH5NotStarted = errors.Conflict(lotteryv1.ErrorReason_LOTTERY_H5_NOT_STARTED.String(), "抽签尚未开始")
	// ErrLotteryH5NotMatched 表示未查询到匹配的报名信息（不区分姓名/证件号/状态）。
	ErrLotteryH5NotMatched = errors.NotFound(lotteryv1.ErrorReason_LOTTERY_H5_NOT_MATCHED.String(), "未查询到报名信息，请核对姓名与证件号")
)

// invalidLotteryParam 构造参数校验错误。
func invalidLotteryParam(format string, args ...any) error {
	return errors.BadRequest(
		lotteryv1.ErrorReason_INVALID_LOTTERY_SESSION_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// lotteryH5NotStartedErr 构造带开始时间的抽签未开始错误。
func lotteryH5NotStartedErr(start time.Time) error {
	return errors.Conflict(
		lotteryv1.ErrorReason_LOTTERY_H5_NOT_STARTED.String(),
		fmt.Sprintf("抽签尚未开始，开始时间：%s", start.In(time.Local).Format("2006-01-02 15:04")),
	)
}
