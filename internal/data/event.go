package data

import (
	"context"
	"time"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entevent "github.com/welcomemonth/uwum-elite/internal/data/ent/event"
)

// toBizEvent 将 Ent 的 PO 转换为赛事领域模型 DO。
func toBizEvent(po *ent.Event) *eventbiz.Event {
	return &eventbiz.Event{
		ID:        po.ID,
		SeasonID:  po.SeasonID,
		Name:      po.Name,
		Level:     po.Level,
		City:      po.City,
		Venue:     po.Venue,
		EventDate: po.EventDate,
		Fee:       po.Fee,
		CoverPath: po.CoverPath,
		Timeline: eventbiz.EventTimeline{
			RegStartAt:      po.RegStartAt,
			RegEndAt:        po.RegEndAt,
			LotteryAt:       po.LotteryAt,
			MaterialCheckAt: po.MaterialCheckAt,
			StartAt:         po.StartAt,
		},
		Status:             eventbiz.EventStatus(po.Status),
		ScoreRules:         po.ScoreRules,
		PrizeRules:         po.PrizeRules,
		RefundPolicy:       po.RefundPolicy,
		WorkDurationLimit:  po.WorkDurationLimit,
		ProcessDesc:        po.ProcessDesc,
		HonorDesc:          po.HonorDesc,
		ExcludeFromPrize:   po.ExcludeFromPrize,
		MaterialsCleanedAt: po.MaterialsCleanedAt,
		CreatedAt:          po.CreatedAt,
		UpdatedAt:          po.UpdatedAt,
	}
}

// eventRepo 实现 eventbiz.EventRepo。
type eventRepo struct {
	data *Data
}

// NewEventRepo 创建赛事仓储，返回接口类型以保持依赖倒置。
func NewEventRepo(data *Data) eventbiz.EventRepo {
	return &eventRepo{data: data}
}

// FindByID 按主键查询赛事，不存在时映射为领域错误。
func (r *eventRepo) FindByID(ctx context.Context, id uuid.UUID) (*eventbiz.Event, error) {
	po, err := r.data.db.Event.Query().Where(entevent.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, eventbiz.ErrEventNotFound
		}
		return nil, err
	}
	return toBizEvent(po), nil
}

// ListEvents 按 biz 层传入的 ListOption 查询赛事列表。
func (r *eventRepo) ListEvents(ctx context.Context, opts ...biz.ListOption) ([]*eventbiz.Event, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.db.Event.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy))
	// Limit < 0 表示不分页（如公开赛事列表需要读取全部赛事），不追加 LIMIT；
	// MySQL 不支持 LIMIT -1，直接传入会触发语法错误。
	if o.Limit >= 0 {
		query = query.Offset(o.Offset).Limit(o.Limit)
	} else if o.Offset > 0 {
		query = query.Offset(o.Offset)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	events := make([]*eventbiz.Event, 0, len(pos))
	for _, po := range pos {
		events = append(events, toBizEvent(po))
	}
	return events, nil
}

// CreateEvent 新增赛事，可空时间字段使用 SetNillable 写入。
func (r *eventRepo) CreateEvent(ctx context.Context, e *eventbiz.Event) (*eventbiz.Event, error) {
	po, err := r.data.db.Event.Create().
		SetSeasonID(e.SeasonID).
		SetName(e.Name).
		SetLevel(e.Level).
		SetCity(e.City).
		SetVenue(e.Venue).
		SetNillableEventDate(e.EventDate).
		SetFee(e.Fee).
		SetCoverPath(e.CoverPath).
		SetNillableRegStartAt(e.Timeline.RegStartAt).
		SetNillableRegEndAt(e.Timeline.RegEndAt).
		SetNillableLotteryAt(e.Timeline.LotteryAt).
		SetNillableMaterialCheckAt(e.Timeline.MaterialCheckAt).
		SetNillableStartAt(e.Timeline.StartAt).
		SetStatus(string(e.Status)).
		SetScoreRules(e.ScoreRules).
		SetPrizeRules(e.PrizeRules).
		SetRefundPolicy(e.RefundPolicy).
		SetWorkDurationLimit(e.WorkDurationLimit).
		SetProcessDesc(e.ProcessDesc).
		SetHonorDesc(e.HonorDesc).
		SetExcludeFromPrize(e.ExcludeFromPrize).
		SetNillableMaterialsCleanedAt(e.MaterialsCleanedAt).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	return toBizEvent(po), nil
}

// UpdateEvent 更新赛事全部业务字段；可空时间字段为 nil 时显式清空。
func (r *eventRepo) UpdateEvent(ctx context.Context, e *eventbiz.Event) (*eventbiz.Event, error) {
	update := r.data.db.Event.UpdateOneID(e.ID).
		SetSeasonID(e.SeasonID).
		SetName(e.Name).
		SetLevel(e.Level).
		SetCity(e.City).
		SetVenue(e.Venue).
		SetFee(e.Fee).
		SetCoverPath(e.CoverPath).
		SetStatus(string(e.Status)).
		SetScoreRules(e.ScoreRules).
		SetPrizeRules(e.PrizeRules).
		SetRefundPolicy(e.RefundPolicy).
		SetWorkDurationLimit(e.WorkDurationLimit).
		SetProcessDesc(e.ProcessDesc).
		SetHonorDesc(e.HonorDesc).
		SetExcludeFromPrize(e.ExcludeFromPrize)

	applyNullableEventTime(e.EventDate,
		func(v time.Time) { update.SetEventDate(v) },
		func() { update.ClearEventDate() })
	applyNullableEventTime(e.Timeline.RegStartAt,
		func(v time.Time) { update.SetRegStartAt(v) },
		func() { update.ClearRegStartAt() })
	applyNullableEventTime(e.Timeline.RegEndAt,
		func(v time.Time) { update.SetRegEndAt(v) },
		func() { update.ClearRegEndAt() })
	applyNullableEventTime(e.Timeline.LotteryAt,
		func(v time.Time) { update.SetLotteryAt(v) },
		func() { update.ClearLotteryAt() })
	applyNullableEventTime(e.Timeline.MaterialCheckAt,
		func(v time.Time) { update.SetMaterialCheckAt(v) },
		func() { update.ClearMaterialCheckAt() })
	applyNullableEventTime(e.Timeline.StartAt,
		func(v time.Time) { update.SetStartAt(v) },
		func() { update.ClearStartAt() })
	applyNullableEventTime(e.MaterialsCleanedAt,
		func(v time.Time) { update.SetMaterialsCleanedAt(v) },
		func() { update.ClearMaterialsCleanedAt() })

	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, eventbiz.ErrEventNotFound
		}
		return nil, err
	}
	return toBizEvent(po), nil
}

// applyNullableEventTime 根据值是否为空执行写入或清空。
func applyNullableEventTime(v *time.Time, set func(time.Time), clear func()) {
	if v == nil {
		clear()
		return
	}
	set(*v)
}

// DeleteEvent 物理删除赛事。调用方（biz）已限制只有 draft/unpublished 可删除。
func (r *eventRepo) DeleteEvent(ctx context.Context, id uuid.UUID) error {
	err := r.data.db.Event.DeleteOneID(id).Exec(ctx)
	if ent.IsNotFound(err) {
		return eventbiz.ErrEventNotFound
	}
	return err
}
