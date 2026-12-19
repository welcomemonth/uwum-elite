package ranking

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	rankingv1 "github.com/welcomemonth/uwum-elite/api/ranking/v1"
)

var (
	// ErrBoardNotFound 表示榜单不存在。
	ErrBoardNotFound = errors.NotFound(rankingv1.ErrorReason_RANKING_BOARD_NOT_FOUND.String(), "榜单不存在")
	// ErrBoardAlreadyExists 表示同一赛季同组别同舞种榜单已存在。
	ErrBoardAlreadyExists = errors.Conflict(rankingv1.ErrorReason_RANKING_BOARD_ALREADY_EXISTS.String(), "该榜单已存在")
	// ErrBoardNotPublished 表示榜单尚未发布。
	ErrBoardNotPublished = errors.BadRequest(rankingv1.ErrorReason_RANKING_BOARD_NOT_PUBLISHED.String(), "榜单尚未发布")
	// ErrResultNotFound 表示成绩记录不存在。
	ErrResultNotFound = errors.NotFound(rankingv1.ErrorReason_RESULT_NOT_FOUND.String(), "成绩记录不存在")
	// ErrResultAlreadyPublished 表示同一赛事同一榜单已存在已发布成绩。
	ErrResultAlreadyPublished = errors.Conflict(rankingv1.ErrorReason_RESULT_ALREADY_PUBLISHED.String(), "该赛事榜单成绩已发布，请使用纠错")
	// ErrInvalidResultStatus 表示当前成绩状态不允许该操作。
	ErrInvalidResultStatus = errors.BadRequest(rankingv1.ErrorReason_INVALID_RESULT_STATUS.String(), "当前成绩状态不允许该操作")
	// ErrPlayerPointNotFound 表示选手积分快照不存在或已隐藏。
	ErrPlayerPointNotFound = errors.NotFound(rankingv1.ErrorReason_PLAYER_POINT_NOT_FOUND.String(), "选手积分记录不存在")
	// ErrQualificationNotFound 表示资格记录不存在。
	ErrQualificationNotFound = errors.NotFound(rankingv1.ErrorReason_QUALIFICATION_NOT_FOUND.String(), "总决赛资格记录不存在")
	// ErrQualificationAlreadyExists 表示该选手已有有效资格。
	ErrQualificationAlreadyExists = errors.Conflict(rankingv1.ErrorReason_QUALIFICATION_ALREADY_EXISTS.String(), "该选手已有有效总决赛资格")
	// ErrPrizeNotFound 表示奖金记录不存在。
	ErrPrizeNotFound = errors.NotFound(rankingv1.ErrorReason_PRIZE_NOT_FOUND.String(), "奖金记录不存在")
	// ErrInvalidPrizeStatus 表示当前奖金状态不允许该操作。
	ErrInvalidPrizeStatus = errors.BadRequest(rankingv1.ErrorReason_INVALID_PRIZE_STATUS.String(), "当前奖金状态不允许该操作")
)

// invalidRankingParam 构造参数校验错误。
func invalidRankingParam(format string, args ...any) error {
	return errors.BadRequest(
		rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
