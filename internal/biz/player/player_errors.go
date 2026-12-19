package player

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	playerv1 "github.com/welcomemonth/uwum-elite/api/player/v1"
)

var (
	// ErrPlayerNotFound 表示选手档案不存在。
	ErrPlayerNotFound = errors.NotFound(playerv1.ErrorReason_PLAYER_NOT_FOUND.String(), "选手档案不存在")
	// ErrInvalidPlayerID 表示选手 ID 不是合法 UUID。
	ErrInvalidPlayerID = errors.BadRequest(playerv1.ErrorReason_INVALID_PLAYER_ID.String(), "选手 ID 不合法")
	// ErrPlayerIDCardExists 表示证件号已存在档案。
	ErrPlayerIDCardExists = errors.Conflict(playerv1.ErrorReason_PLAYER_ID_CARD_EXISTS.String(), "该证件号已存在选手档案")
	// ErrPlayerAlreadyMerged 表示档案已合并。
	ErrPlayerAlreadyMerged = errors.Conflict(playerv1.ErrorReason_PLAYER_ALREADY_MERGED.String(), "选手档案已合并")
	// ErrInvalidPlayerIDCard 表示 18 位大陆身份证号格式不合法。
	ErrInvalidPlayerIDCard = errors.BadRequest(playerv1.ErrorReason_INVALID_PLAYER_PARAMETER.String(), "证件号格式不合法")
	// ErrInvalidPlayerMerge 表示合并操作不合法。
	ErrInvalidPlayerMerge = errors.BadRequest(playerv1.ErrorReason_INVALID_PLAYER_MERGE.String(), "合并操作不合法")
	// ErrPlayerNoConflict 表示选手编号生成冲突。
	ErrPlayerNoConflict = errors.Conflict(playerv1.ErrorReason_PLAYER_NO_CONFLICT.String(), "选手编号生成冲突")
)

// invalidPlayerParam 构造参数校验错误。
func invalidPlayerParam(format string, args ...any) error {
	return errors.BadRequest(
		playerv1.ErrorReason_INVALID_PLAYER_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
