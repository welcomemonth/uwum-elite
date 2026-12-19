package data

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entevent "github.com/welcomemonth/uwum-elite/internal/data/ent/event"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registrationmaterial"
)

// materialCleanupRepo 实现 materialbiz.MaterialCleanupRepo。
type materialCleanupRepo struct {
	data *Data
}

var _ materialbiz.MaterialCleanupRepo = (*materialCleanupRepo)(nil)

// NewMaterialCleanupRepo 创建赛后媒体清理仓储，返回接口类型保持依赖倒置。
func NewMaterialCleanupRepo(data *Data) materialbiz.MaterialCleanupRepo {
	return &materialCleanupRepo{data: data}
}

// ListDueMaterialCleanupEvents 查询 finished 且 updated_at <= finishedBefore、
// 尚未写 materials_cleaned_at 的赛事，按 updated_at 升序返回。
func (r *materialCleanupRepo) ListDueMaterialCleanupEvents(
	ctx context.Context,
	finishedBefore time.Time,
	limit int,
) ([]*eventbiz.Event, error) {
	if limit <= 0 {
		limit = 100
	}
	pos, err := r.data.db.Event.Query().
		Where(
			entevent.StatusEQ(string(eventbiz.EventStatusFinished)),
			entevent.MaterialsCleanedAtIsNil(),
			entevent.UpdatedAtLTE(finishedBefore),
		).
		Order(entevent.ByUpdatedAt(sql.OrderAsc()), entevent.ByID(sql.OrderAsc())).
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

// MarkMaterialsCleaned 在同一事务内：
//  1. 将赛事关联报名单的 registration_materials 非 cleaned 行置 cleaned/cleaned_at；
//  2. 写入 events.materials_cleaned_at；
//  3. 若赛事非 finished 或已清理则幂等返回 updated=false。
func (r *materialCleanupRepo) MarkMaterialsCleaned(
	ctx context.Context,
	eventID uuid.UUID,
	now time.Time,
) (int, bool, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return 0, false, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.Event.Query().Where(entevent.IDEQ(eventID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return 0, false, eventbiz.ErrEventNotFound
		}
		return 0, false, err
	}
	if po.Status != string(eventbiz.EventStatusFinished) || po.MaterialsCleanedAt != nil {
		rollback()
		return 0, false, nil
	}

	regIDs, err := tx.Registration.Query().
		Where(registration.EventIDEQ(eventID)).
		IDs(ctx)
	if err != nil {
		rollback()
		return 0, false, err
	}
	cleanedCount := 0
	if len(regIDs) > 0 {
		cleanedCount, err = tx.RegistrationMaterial.Update().
			Where(
				registrationmaterial.RegistrationIDIn(regIDs...),
				registrationmaterial.StatusNEQ(materialbiz.StatusCleaned),
			).
			SetStatus(materialbiz.StatusCleaned).
			SetCleanedAt(now).
			Save(ctx)
		if err != nil {
			rollback()
			return 0, false, err
		}
	}

	affected, err := tx.Event.Update().
		Where(
			entevent.IDEQ(eventID),
			entevent.StatusEQ(string(eventbiz.EventStatusFinished)),
			entevent.MaterialsCleanedAtIsNil(),
		).
		SetMaterialsCleanedAt(now).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return 0, false, err
	}
	if affected == 0 {
		rollback()
		return 0, false, nil
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return cleanedCount, true, nil
}
