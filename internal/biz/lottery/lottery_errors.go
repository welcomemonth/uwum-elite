package lottery

import (
	"fmt"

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
)

// invalidLotteryParam 构造参数校验错误。
func invalidLotteryParam(format string, args ...any) error {
	return errors.BadRequest(
		lotteryv1.ErrorReason_INVALID_LOTTERY_SESSION_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
