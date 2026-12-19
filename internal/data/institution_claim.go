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
	entclaim "github.com/welcomemonth/uwum-elite/internal/data/ent/institutionstudentclaim"
)

// toBizInstitutionStudentClaim 将 Ent 的 PO 转换为认领申请领域模型 DO。
func toBizInstitutionStudentClaim(po *ent.InstitutionStudentClaim) *institutionbiz.InstitutionStudentClaim {
	if po == nil {
		return nil
	}
	return &institutionbiz.InstitutionStudentClaim{
		ID:                 po.ID,
		InstitutionID:      po.InstitutionID,
		EventID:            po.EventID,
		PlayerID:           po.PlayerID,
		NameSnapshot:       po.NameSnapshot,
		Status:             po.Status,
		AppliedByAccountID: po.AppliedByAccountID,
		ReviewedByAdminID:  po.ReviewedByAdminID,
		ReviewedAt:         po.ReviewedAt,
		RejectReason:       po.RejectReason,
		CreatedAt:          po.CreatedAt,
		UpdatedAt:          po.UpdatedAt,
	}
}

// mapClaimConstraintError 将 pending 部分唯一约束冲突映射为领域错误。
func mapClaimConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "uq_claims_pending") ||
		(strings.Contains(msg, "institution_id") && strings.Contains(msg, "event_id") && strings.Contains(msg, "player_id")) {
		return institutionbiz.ErrInstitutionClaimAlreadyPending
	}
	return err
}

// institutionClaimRepo 实现 institutionbiz.InstitutionStudentClaimRepo。
type institutionClaimRepo struct {
	data *Data
}

// NewInstitutionStudentClaimRepo 创建机构认领申请仓储，返回接口类型以保持依赖倒置。
func NewInstitutionStudentClaimRepo(data *Data) institutionbiz.InstitutionStudentClaimRepo {
	return &institutionClaimRepo{data: data}
}

// FindByID 按主键查询认领申请。
func (r *institutionClaimRepo) FindByID(ctx context.Context, id uuid.UUID) (*institutionbiz.InstitutionStudentClaim, error) {
	po, err := r.data.client(ctx).InstitutionStudentClaim.Query().
		Where(entclaim.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionClaimNotFound
		}
		return nil, err
	}
	return toBizInstitutionStudentClaim(po), nil
}

// ListClaims 按 biz 层 ListOption 查询认领申请列表（后台）。
func (r *institutionClaimRepo) ListClaims(ctx context.Context, opts ...biz.ListOption) ([]*institutionbiz.InstitutionStudentClaim, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.client(ctx).InstitutionStudentClaim.Query().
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
	return toBizInstitutionStudentClaims(pos), nil
}

// ListByInstitution 按机构查询认领申请，支持状态/赛事过滤与分页。
func (r *institutionClaimRepo) ListByInstitution(
	ctx context.Context,
	institutionID uuid.UUID,
	status string,
	eventID *uuid.UUID,
	limit, offset int,
) ([]*institutionbiz.InstitutionStudentClaim, error) {
	query := r.data.client(ctx).InstitutionStudentClaim.Query().
		Where(entclaim.InstitutionIDEQ(institutionID))
	if status != "" {
		query = query.Where(entclaim.StatusEQ(status))
	}
	if eventID != nil {
		query = query.Where(entclaim.EventIDEQ(*eventID))
	}
	query = query.Order(
		entclaim.ByCreatedAt(sql.OrderDesc()),
		entclaim.ByID(sql.OrderDesc()),
	).Offset(offset)
	if limit > 0 {
		query = query.Limit(limit)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	return toBizInstitutionStudentClaims(pos), nil
}

func toBizInstitutionStudentClaims(pos []*ent.InstitutionStudentClaim) []*institutionbiz.InstitutionStudentClaim {
	out := make([]*institutionbiz.InstitutionStudentClaim, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionStudentClaim(po))
	}
	return out
}

// CreateClaim 新增认领申请；pending 唯一冲突映射为 ErrInstitutionClaimAlreadyPending。
func (r *institutionClaimRepo) CreateClaim(ctx context.Context, in *institutionbiz.InstitutionStudentClaim) (*institutionbiz.InstitutionStudentClaim, error) {
	status := in.Status
	if status == "" {
		status = institutionbiz.ClaimStatusPending
	}
	create := r.data.client(ctx).InstitutionStudentClaim.Create().
		SetInstitutionID(in.InstitutionID).
		SetEventID(in.EventID).
		SetPlayerID(in.PlayerID).
		SetNameSnapshot(in.NameSnapshot).
		SetStatus(status).
		SetAppliedByAccountID(in.AppliedByAccountID).
		SetNillableReviewedByAdminID(in.ReviewedByAdminID).
		SetNillableReviewedAt(in.ReviewedAt).
		SetNillableRejectReason(in.RejectReason)
	po, err := create.Save(ctx)
	if err != nil {
		return nil, mapClaimConstraintError(err)
	}
	return toBizInstitutionStudentClaim(po), nil
}

// CancelClaim 仅将属于该机构的 pending 申请置为 canceled。
func (r *institutionClaimRepo) CancelClaim(ctx context.Context, id, institutionID uuid.UUID, now time.Time) (*institutionbiz.InstitutionStudentClaim, error) {
	n, err := r.data.client(ctx).InstitutionStudentClaim.Update().
		Where(
			entclaim.IDEQ(id),
			entclaim.InstitutionIDEQ(institutionID),
			entclaim.StatusEQ(institutionbiz.ClaimStatusPending),
		).
		SetStatus(institutionbiz.ClaimStatusCanceled).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		existing, findErr := r.FindByID(ctx, id)
		if findErr != nil {
			return nil, findErr
		}
		if existing.InstitutionID != institutionID {
			return nil, institutionbiz.ErrInstitutionClaimNotFound
		}
		return nil, institutionbiz.ErrInstitutionClaimNotPending
	}
	return r.FindByID(ctx, id)
}

// ApproveClaim 仅将 pending 申请置为 approved，写入审核管理员与审核时间。
func (r *institutionClaimRepo) ApproveClaim(
	ctx context.Context,
	id uuid.UUID,
	adminID *uuid.UUID,
	reviewedAt time.Time,
) (*institutionbiz.InstitutionStudentClaim, error) {
	upd := r.data.client(ctx).InstitutionStudentClaim.Update().
		Where(
			entclaim.IDEQ(id),
			entclaim.StatusEQ(institutionbiz.ClaimStatusPending),
		).
		SetStatus(institutionbiz.ClaimStatusApproved).
		SetReviewedAt(reviewedAt).
		ClearRejectReason().
		SetUpdatedAt(reviewedAt)
	if adminID != nil {
		upd.SetReviewedByAdminID(*adminID)
	} else {
		upd.ClearReviewedByAdminID()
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
		if existing.Status != institutionbiz.ClaimStatusPending {
			return nil, institutionbiz.ErrInstitutionClaimNotPending
		}
		return nil, institutionbiz.ErrInstitutionClaimNotFound
	}
	return r.FindByID(ctx, id)
}

// RejectClaim 仅将 pending 申请置为 rejected，写入审核管理员、时间与驳回原因。
func (r *institutionClaimRepo) RejectClaim(
	ctx context.Context,
	id uuid.UUID,
	adminID *uuid.UUID,
	reviewedAt time.Time,
	reason string,
) (*institutionbiz.InstitutionStudentClaim, error) {
	upd := r.data.client(ctx).InstitutionStudentClaim.Update().
		Where(
			entclaim.IDEQ(id),
			entclaim.StatusEQ(institutionbiz.ClaimStatusPending),
		).
		SetStatus(institutionbiz.ClaimStatusRejected).
		SetReviewedAt(reviewedAt).
		SetRejectReason(reason).
		SetUpdatedAt(reviewedAt)
	if adminID != nil {
		upd.SetReviewedByAdminID(*adminID)
	} else {
		upd.ClearReviewedByAdminID()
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
		if existing.Status != institutionbiz.ClaimStatusPending {
			return nil, institutionbiz.ErrInstitutionClaimNotPending
		}
		return nil, institutionbiz.ErrInstitutionClaimNotFound
	}
	return r.FindByID(ctx, id)
}

// RunInTx 在数据库事务中执行 fn；ctx 已处于事务时直接复用当前事务。
// 回调返回错误时整体回滚，保证 claim 状态、归属与佣金补建同事务生效。
func (r *institutionClaimRepo) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, ok := txFromContext(ctx); ok {
		return fn(ctx)
	}
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	if err := fn(withTx(ctx, tx)); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return nil
}
