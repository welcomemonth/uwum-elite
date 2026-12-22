package data

import (
	"context"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	entevent "github.com/welcomemonth/uwum-elite/internal/data/ent/event"
)

// eventAutoTransitionRepo 实现 eventbiz.EventAutoTransitionRepo。
type eventAutoTransitionRepo struct {
	data *Data
}

var _ eventbiz.EventAutoTransitionRepo = (*eventAutoTransitionRepo)(nil)

// NewEventAutoTransitionRepo 创建赛事状态自动流转仓储，返回接口类型保持依赖倒置。
func NewEventAutoTransitionRepo(data *Data) eventbiz.EventAutoTransitionRepo {
	return &eventAutoTransitionRepo{data: data}
}

// ListEventsForAutoTransition 查询到期待流转的赛事：
//   - registering 且 reg_end_at <= now；
//   - reg_closed 且 start_at <= now；
//   - ongoing 且配置了 event_date/start_at（可能已到结束时间）；
//   - 任一进行态且 event_date 已过（结束边界由 biz 按 +08:00 精确判断）。
func (r *eventAutoTransitionRepo) ListEventsForAutoTransition(
	ctx context.Context,
	now time.Time,
	limit int,
) ([]*eventbiz.Event, error) {
	if limit <= 0 {
		limit = 100
	}
	registering := string(eventbiz.EventStatusRegistering)
	regClosed := string(eventbiz.EventStatusRegClosed)
	ongoing := string(eventbiz.EventStatusOngoing)
	pos, err := r.data.db.Event.Query().
		Where(entevent.Or(
			entevent.And(
				entevent.StatusEQ(registering),
				entevent.RegEndAtNotNil(),
				entevent.RegEndAtLTE(now),
			),
			entevent.And(
				entevent.StatusEQ(regClosed),
				entevent.StartAtNotNil(),
				entevent.StartAtLTE(now),
			),
			entevent.And(
				entevent.StatusEQ(ongoing),
				entevent.Or(entevent.EventDateNotNil(), entevent.StartAtNotNil()),
			),
			entevent.And(
				entevent.StatusIn(registering, regClosed, ongoing),
				entevent.EventDateNotNil(),
				entevent.EventDateLT(now),
			),
		)).
		Order(entevent.ByUpdatedAt(), entevent.ByID()).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	events := make([]*eventbiz.Event, 0, len(pos))
	for _, po := range pos {
		events = append(events, toBizEvent(po))
	}
	return events, nil
}

// TransitionEventStatus 以当前状态作为条件更新目标状态，避免覆盖并发修改。
func (r *eventAutoTransitionRepo) TransitionEventStatus(
	ctx context.Context,
	eventID uuid.UUID,
	from, to eventbiz.EventStatus,
	now time.Time,
) (bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	affected, err := r.data.db.Event.Update().
		Where(
			entevent.IDEQ(eventID),
			entevent.StatusEQ(string(from)),
		).
		SetStatus(string(to)).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}
