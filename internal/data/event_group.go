package data

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/eventgroup"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/predicate"
)

// toBizEventGroup 将 Ent 的 PO 转换为赛事组别领域模型 DO。
func toBizEventGroup(po *ent.EventGroup) *eventbiz.EventGroup {
	return &eventbiz.EventGroup{
		ID:            po.ID,
		EventID:       po.EventID,
		Level:         po.Level,
		DanceType:     po.DanceType,
		BirthYearFrom: po.BirthYearFrom,
		BirthYearTo:   po.BirthYearTo,
		Quota:         po.Quota,
		Taken:         po.Taken,
		Enabled:       po.Enabled,
		CreatedAt:     po.CreatedAt,
		UpdatedAt:     po.UpdatedAt,
	}
}

// eventGroupRepo 实现 eventbiz.EventGroupRepo。
type eventGroupRepo struct {
	data *Data
}

// NewEventGroupRepo 创建赛事组别仓储，返回接口类型以保持依赖倒置。
func NewEventGroupRepo(data *Data) eventbiz.EventGroupRepo {
	return &eventGroupRepo{data: data}
}

// FindEventGroupByID 按主键查询组别，不存在时映射为领域错误。
func (r *eventGroupRepo) FindEventGroupByID(ctx context.Context, id uuid.UUID) (*eventbiz.EventGroup, error) {
	po, err := r.data.db.EventGroup.Query().Where(eventgroup.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, eventbiz.ErrEventGroupNotFound
		}
		return nil, err
	}
	return toBizEventGroup(po), nil
}

// ListEventGroupsByEvent 查询某赛事下的全部组别，按组别、舞种排序保证输出稳定。
func (r *eventGroupRepo) ListEventGroupsByEvent(ctx context.Context, eventID uuid.UUID) ([]*eventbiz.EventGroup, error) {
	pos, err := r.data.db.EventGroup.Query().
		Where(eventgroup.EventIDEQ(eventID)).
		Order(
			eventgroup.ByLevel(sql.OrderAsc()),
			eventgroup.ByDanceType(sql.OrderAsc()),
			eventgroup.ByCreatedAt(sql.OrderAsc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	groups := make([]*eventbiz.EventGroup, 0, len(pos))
	for _, po := range pos {
		groups = append(groups, toBizEventGroup(po))
	}
	return groups, nil
}

// CreateEventGroup 新增组别，唯一约束冲突映射为 ErrEventGroupAlreadyExists。
func (r *eventGroupRepo) CreateEventGroup(ctx context.Context, g *eventbiz.EventGroup) (*eventbiz.EventGroup, error) {
	po, err := r.data.db.EventGroup.Create().
		SetEventID(g.EventID).
		SetLevel(g.Level).
		SetDanceType(g.DanceType).
		SetBirthYearFrom(g.BirthYearFrom).
		SetBirthYearTo(g.BirthYearTo).
		SetQuota(g.Quota).
		SetTaken(g.Taken).
		SetEnabled(g.Enabled).
		Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			return nil, eventbiz.ErrEventGroupAlreadyExists
		}
		return nil, err
	}
	return toBizEventGroup(po), nil
}

// DeleteEventGroup 物理删除组别。调用方（biz）已限制只有可编辑赛事可删除。
func (r *eventGroupRepo) DeleteEventGroup(ctx context.Context, id uuid.UUID) error {
	err := r.data.db.EventGroup.DeleteOneID(id).Exec(ctx)
	if ent.IsNotFound(err) {
		return eventbiz.ErrEventGroupNotFound
	}
	return err
}

// UpdateEventGroupQuota 调整名额上限。
// 条件 UPDATE 保证新名额不小于已占名额（taken <= quota）。
func (r *eventGroupRepo) UpdateEventGroupQuota(ctx context.Context, id uuid.UUID, quota int) (*eventbiz.EventGroup, error) {
	po, err := r.data.db.EventGroup.UpdateOneID(id).
		Where(eventgroup.TakenLTE(quota)).
		SetQuota(quota).
		Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			// 区分「组别不存在」与「名额小于已占名额」
			if _, findErr := r.FindEventGroupByID(ctx, id); findErr == nil {
				return nil, eventbiz.ErrEventGroupFull
			}
			return nil, eventbiz.ErrEventGroupNotFound
		}
		return nil, err
	}
	return toBizEventGroup(po), nil
}

// SetEventGroupEnabled 切换组别开关。
func (r *eventGroupRepo) SetEventGroupEnabled(ctx context.Context, id uuid.UUID, enabled bool) (*eventbiz.EventGroup, error) {
	po, err := r.data.db.EventGroup.UpdateOneID(id).SetEnabled(enabled).Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, eventbiz.ErrEventGroupNotFound
		}
		return nil, err
	}
	return toBizEventGroup(po), nil
}

// takenLessThanQuota 构造 taken < quota 的原始谓词，用于原子占用名额。
func takenLessThanQuota() predicate.EventGroup {
	return func(s *sql.Selector) {
		s.Where(sql.ExprP("taken < quota"))
	}
}

// takenGreaterThanZero 构造 taken > 0 的原始谓词，用于原子释放名额。
func takenGreaterThanZero() predicate.EventGroup {
	return func(s *sql.Selector) {
		s.Where(sql.ExprP("taken > 0"))
	}
}

// ReserveSeat 原子占用一个名额：
// UPDATE event_groups SET taken = taken + 1 WHERE id = ? AND enabled = true AND taken < quota
func (r *eventGroupRepo) ReserveSeat(ctx context.Context, id uuid.UUID) (*eventbiz.EventGroup, error) {
	affected, err := r.data.db.EventGroup.Update().
		Where(
			eventgroup.IDEQ(id),
			eventgroup.EnabledEQ(true),
			takenLessThanQuota(),
		).
		AddTaken(1).
		SetUpdatedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		// 未更新时根据当前状态给出明确错误
		po, findErr := r.data.db.EventGroup.Query().Where(eventgroup.IDEQ(id)).Only(ctx)
		if findErr != nil {
			if ent.IsNotFound(findErr) {
				return nil, eventbiz.ErrEventGroupNotFound
			}
			return nil, findErr
		}
		if !po.Enabled {
			return nil, eventbiz.ErrEventGroupDisabled
		}
		return nil, eventbiz.ErrEventGroupFull
	}
	return r.FindEventGroupByID(ctx, id)
}

// ReleaseSeat 原子释放一个名额：
// UPDATE event_groups SET taken = taken - 1 WHERE id = ? AND taken > 0
func (r *eventGroupRepo) ReleaseSeat(ctx context.Context, id uuid.UUID) (*eventbiz.EventGroup, error) {
	if _, err := r.data.db.EventGroup.Update().
		Where(
			eventgroup.IDEQ(id),
			takenGreaterThanZero(),
		).
		AddTaken(-1).
		SetUpdatedAt(time.Now()).
		Save(ctx); err != nil {
		return nil, err
	}
	return r.FindEventGroupByID(ctx, id)
}
