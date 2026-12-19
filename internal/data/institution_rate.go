package data

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entrate "github.com/welcomemonth/uwum-elite/internal/data/ent/institutioneventrate"
)

// toBizInstitutionEventRate 将 Ent 的 PO 转换为赛事专属返点比例领域模型 DO。
func toBizInstitutionEventRate(po *ent.InstitutionEventRate) *institutionbiz.InstitutionEventRate {
	if po == nil {
		return nil
	}
	return &institutionbiz.InstitutionEventRate{
		ID:               po.ID,
		EventID:          po.EventID,
		InstitutionID:    po.InstitutionID,
		CommissionRate:   po.CommissionRate,
		CreatedByAdminID: po.CreatedByAdminID,
		CreatedAt:        po.CreatedAt,
		UpdatedAt:        po.UpdatedAt,
	}
}

// institutionRateRepo 实现 institutionbiz.InstitutionRateRepo。
type institutionRateRepo struct {
	data *Data
}

// NewInstitutionRateRepo 创建赛事专属返点比例仓储，返回接口类型以保持依赖倒置。
func NewInstitutionRateRepo(data *Data) institutionbiz.InstitutionRateRepo {
	return &institutionRateRepo{data: data}
}

// FindByEventInstitution 按赛事×机构查询比例，不存在映射为领域错误。
func (r *institutionRateRepo) FindByEventInstitution(ctx context.Context, eventID, institutionID uuid.UUID) (*institutionbiz.InstitutionEventRate, error) {
	po, err := r.findPO(ctx, eventID, institutionID)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionRateNotFound
		}
		return nil, err
	}
	return toBizInstitutionEventRate(po), nil
}

// ListByEvent 查询某赛事下的全部专属比例，按创建时间升序保证输出稳定。
func (r *institutionRateRepo) ListByEvent(ctx context.Context, eventID uuid.UUID) ([]*institutionbiz.InstitutionEventRate, error) {
	pos, err := r.data.db.InstitutionEventRate.Query().
		Where(entrate.EventIDEQ(eventID)).
		Order(
			entrate.ByCreatedAt(sql.OrderAsc()),
			entrate.ByID(sql.OrderAsc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.InstitutionEventRate, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionEventRate(po))
	}
	return out, nil
}

// ListByInstitution 查询某机构下的全部赛事专属比例，按创建时间升序保证输出稳定。
func (r *institutionRateRepo) ListByInstitution(ctx context.Context, institutionID uuid.UUID) ([]*institutionbiz.InstitutionEventRate, error) {
	pos, err := r.data.db.InstitutionEventRate.Query().
		Where(entrate.InstitutionIDEQ(institutionID)).
		Order(
			entrate.ByCreatedAt(sql.OrderAsc()),
			entrate.ByID(sql.OrderAsc()),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.InstitutionEventRate, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionEventRate(po))
	}
	return out, nil
}

// Upsert 按 (event_id, institution_id) 新增或更新比例。
// 更新时保留 id 与 created_at；CreatedByAdminID 非空时同步更新操作管理员。
func (r *institutionRateRepo) Upsert(ctx context.Context, in *institutionbiz.InstitutionEventRate) (*institutionbiz.InstitutionEventRate, error) {
	existing, err := r.findPO(ctx, in.EventID, in.InstitutionID)
	if err == nil {
		return r.updatePO(ctx, existing.ID, in)
	}
	if !ent.IsNotFound(err) {
		return nil, err
	}

	create := r.data.db.InstitutionEventRate.Create().
		SetEventID(in.EventID).
		SetInstitutionID(in.InstitutionID).
		SetCommissionRate(in.CommissionRate)
	if in.CreatedByAdminID != nil {
		create.SetCreatedByAdminID(*in.CreatedByAdminID)
	}
	po, err := create.Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			// 并发插入触发唯一约束时回退为更新已有记录
			conflict, findErr := r.findPO(ctx, in.EventID, in.InstitutionID)
			if findErr != nil {
				return nil, findErr
			}
			return r.updatePO(ctx, conflict.ID, in)
		}
		return nil, err
	}
	return toBizInstitutionEventRate(po), nil
}

// DeleteByEventInstitution 删除指定赛事×机构的专属比例。
func (r *institutionRateRepo) DeleteByEventInstitution(ctx context.Context, eventID, institutionID uuid.UUID) error {
	n, err := r.data.db.InstitutionEventRate.Delete().
		Where(entrate.EventIDEQ(eventID), entrate.InstitutionIDEQ(institutionID)).
		Exec(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return institutionbiz.ErrInstitutionRateNotFound
	}
	return nil
}

// findPO 查询原始 PO，供内部更新与错误映射复用。
func (r *institutionRateRepo) findPO(ctx context.Context, eventID, institutionID uuid.UUID) (*ent.InstitutionEventRate, error) {
	return r.data.db.InstitutionEventRate.Query().
		Where(entrate.EventIDEQ(eventID), entrate.InstitutionIDEQ(institutionID)).
		Only(ctx)
}

// updatePO 更新已有记录的比例、操作管理员与 updated_at。
func (r *institutionRateRepo) updatePO(ctx context.Context, id uuid.UUID, in *institutionbiz.InstitutionEventRate) (*institutionbiz.InstitutionEventRate, error) {
	update := r.data.db.InstitutionEventRate.UpdateOneID(id).
		SetCommissionRate(in.CommissionRate).
		SetUpdatedAt(time.Now().UTC())
	if in.CreatedByAdminID != nil {
		update.SetCreatedByAdminID(*in.CreatedByAdminID)
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionRateNotFound
		}
		return nil, err
	}
	return toBizInstitutionEventRate(po), nil
}
