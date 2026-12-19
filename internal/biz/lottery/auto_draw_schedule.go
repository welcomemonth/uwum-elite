package lottery

import (
	"context"
	"log/slog"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
)

// AutoDrawDueResult 是一轮抽签截止自动分配任务的统计结果。
type AutoDrawDueResult struct {
	Checked         int
	Drawn           int
	Short           int
	SkippedSessions int
	Failed          int
}

// AutoDrawDueSessions 扫描已到截止时间且仍有未抽条目的抽签会话并自动分配剩余槽位：
//   - 关联公开链接非 active（已停用）时跳过；
//   - 槽位不足时事务回滚，输出 lottery.auto_drawn_short 告警（skipped 为未抽条目数）；
//   - 单场处理失败输出 lottery.sweep_failed 告警并继续其他场次；
//   - 自动分配成功输出 lottery.auto_drawn 事件日志并写审计。
//
// 说明：按当前要求抽签暂不发送短信通知（提醒/结果短信后续接入 pkg/sms）。
func (uc *LotterySessionUsecase) AutoDrawDueSessions(
	ctx context.Context,
	now time.Time,
	limit int,
) (*AutoDrawDueResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if limit <= 0 {
		limit = 100
	}
	sessions, err := uc.repo.ListDueAutoDrawSessions(ctx, now, limit)
	if err != nil {
		return nil, err
	}
	result := &AutoDrawDueResult{}
	logger := slog.Default()
	for _, session := range sessions {
		if session == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.Checked++
		if session.LinkStatus != linkbiz.StatusActive {
			// 公开链接已停用：跳过自动分配，数据保留
			result.SkippedSessions++
			continue
		}
		pending := countUndrawnEntries(session.Entries)
		if pending == 0 {
			continue
		}
		if _, err := uc.AutoDraw(ctx, session.ID); err != nil {
			if errors.Is(err, ErrLotteryNoSlot) {
				result.Short++
				logger.WarnContext(ctx, "抽签截止自动分配槽位不足",
					slog.String("event", "lottery.auto_drawn_short"),
					slog.String("session_id", session.ID.String()),
					slog.String("event_name", session.EventName),
					slog.Int("skipped", pending),
				)
				continue
			}
			result.Failed++
			logger.WarnContext(ctx, "抽签定时任务处理单个赛事失败",
				slog.String("event", "lottery.sweep_failed"),
				slog.String("session_id", session.ID.String()),
				slog.String("event_name", session.EventName),
				slog.String("error", err.Error()),
			)
			continue
		}
		result.Drawn += pending
		logger.InfoContext(ctx, "抽签截止自动分配完成",
			slog.String("event", "lottery.auto_drawn"),
			slog.String("session_id", session.ID.String()),
			slog.String("event_name", session.EventName),
			slog.Int("drawn", pending),
			slog.Int("skipped", 0),
		)
	}
	return result, nil
}
