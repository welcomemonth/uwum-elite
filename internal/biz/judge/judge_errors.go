package judge

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	judgev1 "github.com/welcomemonth/uwum-elite/api/judge/v1"
)

var (
	// ErrScoringLinkNotFound 表示评委评分链接不存在或 token 无效。
	ErrScoringLinkNotFound = errors.NotFound(judgev1.ErrorReason_JUDGE_SCORING_LINK_NOT_FOUND.String(), "评委评分链接不存在或链接无效")
	// ErrInvalidScoringLinkID 表示评委评分链接 ID 不是合法 UUID。
	ErrInvalidScoringLinkID = errors.BadRequest(judgev1.ErrorReason_INVALID_JUDGE_SCORING_LINK_ID.String(), "评委评分链接 ID 不合法")
	// ErrLinkDisabled 表示关联公共链接已停用。
	ErrLinkDisabled = errors.BadRequest(judgev1.ErrorReason_JUDGE_LINK_DISABLED.String(), "评委评分链接已停用")
	// ErrNotStarted 表示未到比赛日开放时间。
	ErrNotStarted = errors.BadRequest(judgev1.ErrorReason_JUDGE_NOT_STARTED.String(), "未到比赛日，暂未开放")
	// ErrEnded 表示已超过比赛日结束时间。
	ErrEnded = errors.BadRequest(judgev1.ErrorReason_JUDGE_ENDED.String(), "评分已结束")
	// ErrDeviceLimitReached 表示同时在线设备数已达上限。
	ErrDeviceLimitReached = errors.Conflict(judgev1.ErrorReason_JUDGE_DEVICE_LIMIT_REACHED.String(), "当前评分设备数已达上限（3 台），请联系管理员")
	// ErrDeviceNotFound 表示设备未注册或已离线释放。
	ErrDeviceNotFound = errors.NotFound(judgev1.ErrorReason_JUDGE_DEVICE_NOT_FOUND.String(), "评分设备未注册或已离线，请重新进入")
	// ErrLotteryNotReady 表示抽签尚未完成或没有出场顺序。
	ErrLotteryNotReady = errors.BadRequest(judgev1.ErrorReason_JUDGE_LOTTERY_NOT_READY.String(), "抽签尚未完成，暂不能打分")
	// ErrScopeNotEntered 表示设备尚未选择评分组合。
	ErrScopeNotEntered = errors.BadRequest(judgev1.ErrorReason_JUDGE_SCOPE_NOT_ENTERED.String(), "请先选择舞种、组别和轮次")
	// ErrScoreAlreadySubmitted 表示该评委已给当前选手提交过分。
	ErrScoreAlreadySubmitted = errors.Conflict(judgev1.ErrorReason_JUDGE_SCORE_ALREADY_SUBMITTED.String(), "该评委已提交过当前选手的评分")
	// ErrStateConflict 表示当前选手已变化，需要刷新后重试。
	ErrStateConflict = errors.Conflict(judgev1.ErrorReason_JUDGE_STATE_CONFLICT.String(), "当前选手已变化，请刷新后重试")
	// ErrScoringLinkAlreadyExists 表示该赛事已生成评委评分链接。
	ErrScoringLinkAlreadyExists = errors.Conflict(judgev1.ErrorReason_JUDGE_SCORING_LINK_ALREADY_EXISTS.String(), "该赛事已生成评委评分链接")
	// ErrLinkTokenConflict 表示 token 生成冲突（服务端重试耗尽）。
	ErrLinkTokenConflict = errors.Conflict(judgev1.ErrorReason_JUDGE_LINK_TOKEN_CONFLICT.String(), "链接 token 生成冲突，请重试")
)

// invalidJudgeParam 构造参数校验错误。
func invalidJudgeParam(format string, args ...any) error {
	return errors.BadRequest(
		judgev1.ErrorReason_INVALID_JUDGE_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
