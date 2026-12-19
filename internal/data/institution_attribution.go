package data

import (
	"context"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/eventstudentinstitution"
	attributionpred "github.com/welcomemonth/uwum-elite/internal/data/ent/predicate"
)

// toBizAttribution 将 Ent 的 PO 转换为归属领域模型 DO。
func toBizAttribution(po *ent.EventStudentInstitution) *institutionbiz.EventStudentInstitution {
	if po == nil {
		return nil
	}
	return &institutionbiz.EventStudentInstitution{
		ID:               po.ID,
		EventID:          po.EventID,
		PlayerID:         po.PlayerID,
		InstitutionID:    po.InstitutionID,
		Source:           po.Source,
		ClaimID:          po.ClaimID,
		Status:           po.Status,
		CreatedByUserID:  po.CreatedByUserID,
		CreatedByAdminID: po.CreatedByAdminID,
		RevokedAt:        po.RevokedAt,
		RevokeReason:     po.RevokeReason,
		CreatedAt:        po.CreatedAt,
		UpdatedAt:        po.UpdatedAt,
	}
}

// mapAttributionConstraintError 将 active 部分唯一约束冲突映射为领域错误。
func mapAttributionConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "uq_event_student_institution_active") ||
		(strings.Contains(msg, "event_id") && strings.Contains(msg, "player_id")) {
		return institutionbiz.ErrAttributionAlreadyActive
	}
	return err
}

// applyAttributionCreate 将 DO 字段写入 ent 创建构造器。
func applyAttributionCreate(c *ent.EventStudentInstitutionCreate, in *institutionbiz.EventStudentInstitution) *ent.EventStudentInstitutionCreate {
	status := in.Status
	if status == "" {
		status = institutionbiz.StatusAttributionActive
	}
	return c.
		SetEventID(in.EventID).
		SetPlayerID(in.PlayerID).
		SetInstitutionID(in.InstitutionID).
		SetSource(in.Source).
		SetNillableClaimID(in.ClaimID).
		SetStatus(status).
		SetNillableCreatedByUserID(in.CreatedByUserID).
		SetNillableCreatedByAdminID(in.CreatedByAdminID).
		SetNillableRevokedAt(in.RevokedAt).
		SetNillableRevokeReason(in.RevokeReason)
}

// attributionRepo 实现 institutionbiz.AttributionRepo。
type attributionRepo struct {
	data *Data
}

// NewAttributionRepo 创建机构归属仓储，返回接口类型以保持依赖倒置。
func NewAttributionRepo(data *Data) institutionbiz.AttributionRepo {
	return &attributionRepo{data: data}
}

// FindByID 按主键查询归属记录。
func (r *attributionRepo) FindByID(ctx context.Context, id uuid.UUID) (*institutionbiz.EventStudentInstitution, error) {
	po, err := r.data.client(ctx).EventStudentInstitution.Query().Where(eventstudentinstitution.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrAttributionNotFound
		}
		return nil, err
	}
	return toBizAttribution(po), nil
}

// FindActive 按赛事×选手查询当前 active 归属。
func (r *attributionRepo) FindActive(ctx context.Context, eventID, playerID uuid.UUID) (*institutionbiz.EventStudentInstitution, error) {
	po, err := r.data.client(ctx).EventStudentInstitution.Query().
		Where(
			eventstudentinstitution.EventIDEQ(eventID),
			eventstudentinstitution.PlayerIDEQ(playerID),
			eventstudentinstitution.StatusEQ(institutionbiz.StatusAttributionActive),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrAttributionNotFound
		}
		return nil, err
	}
	return toBizAttribution(po), nil
}

// ListAttributions 按 biz 层 ListOption 查询归属列表（含历史）。
func (r *attributionRepo) ListAttributions(ctx context.Context, opts ...biz.ListOption) ([]*institutionbiz.EventStudentInstitution, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.client(ctx).EventStudentInstitution.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset)
	if o.Limit >= 0 {
		query = query.Limit(o.Limit)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.EventStudentInstitution, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizAttribution(po))
	}
	return out, nil
}

// ListByEvent 查询某赛事下的全部归属记录。
func (r *attributionRepo) ListByEvent(ctx context.Context, eventID uuid.UUID) ([]*institutionbiz.EventStudentInstitution, error) {
	pos, err := r.data.client(ctx).EventStudentInstitution.Query().
		Where(eventstudentinstitution.EventIDEQ(eventID)).
		Order(eventstudentinstitution.ByCreatedAt(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return toBizAttributions(pos), nil
}

// ListByInstitution 查询某机构下的归属记录，可按赛事过滤。
func (r *attributionRepo) ListByInstitution(ctx context.Context, institutionID uuid.UUID, eventID *uuid.UUID) ([]*institutionbiz.EventStudentInstitution, error) {
	preds := []attributionpred.EventStudentInstitution{
		eventstudentinstitution.InstitutionIDEQ(institutionID),
	}
	if eventID != nil {
		preds = append(preds, eventstudentinstitution.EventIDEQ(*eventID))
	}
	pos, err := r.data.client(ctx).EventStudentInstitution.Query().
		Where(preds...).
		Order(eventstudentinstitution.ByCreatedAt(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return toBizAttributions(pos), nil
}

// ListHistory 查询某赛事×选手的全部归属记录（active + revoked），按创建时间升序。
func (r *attributionRepo) ListHistory(ctx context.Context, eventID, playerID uuid.UUID) ([]*institutionbiz.EventStudentInstitution, error) {
	pos, err := r.data.client(ctx).EventStudentInstitution.Query().
		Where(
			eventstudentinstitution.EventIDEQ(eventID),
			eventstudentinstitution.PlayerIDEQ(playerID),
		).
		Order(eventstudentinstitution.ByCreatedAt(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return toBizAttributions(pos), nil
}

func toBizAttributions(pos []*ent.EventStudentInstitution) []*institutionbiz.EventStudentInstitution {
	out := make([]*institutionbiz.EventStudentInstitution, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizAttribution(po))
	}
	return out
}

// CreateAttribution 创建归属记录；active 唯一冲突映射为 ErrAttributionAlreadyActive。
func (r *attributionRepo) CreateAttribution(ctx context.Context, in *institutionbiz.EventStudentInstitution) (*institutionbiz.EventStudentInstitution, error) {
	po, err := applyAttributionCreate(r.data.client(ctx).EventStudentInstitution.Create(), in).Save(ctx)
	if err != nil {
		return nil, mapAttributionConstraintError(err)
	}
	return toBizAttribution(po), nil
}

// RevokeAttribution 撤销 active 归属并写入 revoked_at / revoke_reason。
// 使用条件更新保证仅 active 可撤销，历史字段保持不变。
func (r *attributionRepo) RevokeAttribution(
	ctx context.Context,
	id uuid.UUID,
	revokedAt time.Time,
	reason string,
) (*institutionbiz.EventStudentInstitution, error) {
	upd := r.data.client(ctx).EventStudentInstitution.Update().
		Where(
			eventstudentinstitution.IDEQ(id),
			eventstudentinstitution.StatusEQ(institutionbiz.StatusAttributionActive),
		).
		SetStatus(institutionbiz.StatusAttributionRevoked).
		SetRevokedAt(revokedAt).
		SetUpdatedAt(revokedAt)
	if reason != "" {
		upd.SetRevokeReason(reason)
	} else {
		upd.ClearRevokeReason()
	}
	n, err := upd.Save(ctx)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		existing, findErr := r.FindByID(ctx, id)
		if findErr != nil {
			return nil, findErr
		}
		if !existing.IsActive() {
			return nil, institutionbiz.ErrAttributionAlreadyRevoked
		}
		return nil, institutionbiz.ErrAttributionNotFound
	}
	return r.FindByID(ctx, id)
}

// ChangeAttribution 在同一事务内撤销当前 active 归属并新建 next 归属。
// 任意一步失败整体回滚，保证同一赛事×选手仅有一条 active 归属。
func (r *attributionRepo) ChangeAttribution(
	ctx context.Context,
	currentID uuid.UUID,
	revokedAt time.Time,
	reason string,
	next *institutionbiz.EventStudentInstitution,
) (*institutionbiz.EventStudentInstitution, error) {
	tx, err := r.data.client(ctx).Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	upd := tx.EventStudentInstitution.Update().
		Where(
			eventstudentinstitution.IDEQ(currentID),
			eventstudentinstitution.StatusEQ(institutionbiz.StatusAttributionActive),
		).
		SetStatus(institutionbiz.StatusAttributionRevoked).
		SetRevokedAt(revokedAt).
		SetUpdatedAt(revokedAt)
	if reason != "" {
		upd.SetRevokeReason(reason)
	} else {
		upd.ClearRevokeReason()
	}
	n, err := upd.Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if n == 0 {
		rollback()
		// 事务回滚后读取当前状态以区分不存在与已撤销
		existing, findErr := r.FindByID(ctx, currentID)
		if findErr != nil {
			return nil, findErr
		}
		if !existing.IsActive() {
			return nil, institutionbiz.ErrAttributionAlreadyRevoked
		}
		return nil, institutionbiz.ErrAttributionNotFound
	}

	po, err := applyAttributionCreate(tx.EventStudentInstitution.Create(), next).Save(ctx)
	if err != nil {
		rollback()
		return nil, mapAttributionConstraintError(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizAttribution(po), nil
}
