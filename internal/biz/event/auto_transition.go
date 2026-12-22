package event

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

const defaultAutoTransitionBatchSize = 100

// chinaLocation 是赛事时间线使用的东八区时区（中国无夏令时，使用固定偏移避免依赖系统 tzdata）。
var chinaLocation = time.FixedZone("CST", 8*60*60)

// EventAutoTransitionRepo 是赛事状态自动流转的持久化接口，由 data 层实现。
type EventAutoTransitionRepo interface {
	// ListEventsForAutoTransition 查询当前时间已满足流转条件（或可能满足结束条件）的赛事。
	ListEventsForAutoTransition(ctx context.Context, now time.Time, limit int) ([]*Event, error)
	// TransitionEventStatus 仅当当前状态等于 from 时更新为 to，返回是否实际更新。
	TransitionEventStatus(ctx context.Context, eventID uuid.UUID, from, to EventStatus, now time.Time) (bool, error)
}

// AutoTransitionResult 是一轮赛事状态自动流转任务的统计结果。
type AutoTransitionResult struct {
	Checked      int
	Transitioned int
	Failed       int
}

// EventAutoTransitionUsecase 负责按时间线自动推进赛事状态。
type EventAutoTransitionUsecase struct {
	repo     EventAutoTransitionRepo
	recorder audit.Recorder
}

// NewEventAutoTransitionUsecase 创建赛事状态自动流转用例。
func NewEventAutoTransitionUsecase(repo EventAutoTransitionRepo, recorder audit.Recorder) *EventAutoTransitionUsecase {
	return &EventAutoTransitionUsecase{repo: repo, recorder: recorder}
}

// EventFinishedAt 计算赛事进入 finished 的时间：
// 比赛日期（event_date）与开始比赛时间（start_at）中较晚一天的次日 00:00（+08:00）。
// 两者均为空时返回 nil。
func EventFinishedAt(eventDate, startAt *time.Time) *time.Time {
	var latestDay time.Time
	found := false
	for _, t := range []*time.Time{eventDate, startAt} {
		if t == nil {
			continue
		}
		local := t.In(chinaLocation)
		day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, chinaLocation)
		if !found || day.After(latestDay) {
			latestDay = day
			found = true
		}
	}
	if !found {
		return nil
	}
	next := latestDay.AddDate(0, 0, 1)
	return &next
}

// AutoTransitionStatus 根据时间线推导赛事下一状态，只前进不回退。
// 返回目标状态以及是否需要流转；draft/unpublished/offline/finished 不参与自动流转。
func AutoTransitionStatus(e *Event, now time.Time) (EventStatus, bool) {
	if e == nil {
		return "", false
	}
	switch e.Status {
	case EventStatusRegistering, EventStatusRegClosed, EventStatusOngoing:
	default:
		return e.Status, false
	}
	// 比赛结束时间已到，直接进入终态 finished（避免中间状态缺失时卡住）。
	if finishedAt := EventFinishedAt(e.EventDate, e.Timeline.StartAt); finishedAt != nil && !now.Before(*finishedAt) {
		return EventStatusFinished, true
	}
	switch e.Status {
	case EventStatusRegistering:
		if e.Timeline.RegEndAt != nil && !now.Before(*e.Timeline.RegEndAt) {
			return EventStatusRegClosed, true
		}
	case EventStatusRegClosed:
		if e.Timeline.StartAt != nil && !now.Before(*e.Timeline.StartAt) {
			return EventStatusOngoing, true
		}
	}
	return e.Status, false
}

// RunEventAutoTransition 扫描并推进到期的赛事状态：
//   - registering → reg_closed：now ≥ reg_end_at；
//   - reg_closed → ongoing：now ≥ start_at；
//   - ongoing（及任一进行态）→ finished：now ≥ 比赛日期与开始比赛中较晚一天的次日 00:00（+08:00）；
//   - 写 admin.event.auto_transition 审计日志（系统动作，admin_id 为空）。
func (uc *EventAutoTransitionUsecase) RunEventAutoTransition(
	ctx context.Context,
	now time.Time,
	limit int,
) (*AutoTransitionResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if limit <= 0 {
		limit = defaultAutoTransitionBatchSize
	}
	events, err := uc.repo.ListEventsForAutoTransition(ctx, now, limit)
	if err != nil {
		return nil, err
	}
	result := &AutoTransitionResult{}
	logger := slog.Default()
	for _, e := range events {
		if e == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.Checked++
		target, changed := AutoTransitionStatus(e, now)
		if !changed {
			continue
		}
		updated, err := uc.repo.TransitionEventStatus(ctx, e.ID, e.Status, target, now)
		if err != nil {
			result.Failed++
			logger.ErrorContext(ctx, "赛事状态自动流转失败",
				slog.String("event", "event.auto_transition_failed"),
				slog.String("event_id", e.ID.String()),
				slog.String("from", string(e.Status)),
				slog.String("to", string(target)),
				slog.String("error", err.Error()),
			)
			continue
		}
		if !updated {
			// 并发下状态已被其他操作修改，跳过本轮。
			continue
		}
		result.Transitioned++
		logger.InfoContext(ctx, "赛事状态自动流转",
			slog.String("event", "event.auto_transition"),
			slog.String("event_id", e.ID.String()),
			slog.String("event_name", e.Name),
			slog.String("from", string(e.Status)),
			slog.String("to", string(target)),
		)
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventAutoTransition, "event", e.ID.String(),
			audit.Change(
				map[string]any{"status": string(e.Status)},
				map[string]any{
					"status":     string(target),
					"event_id":   e.ID.String(),
					"event_name": e.Name,
				},
			)))
	}
	return result, nil
}
