package data

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entinstitution "github.com/welcomemonth/uwum-elite/internal/data/ent/institution"
)

// toBizInstitution 将 Ent 的 PO 转换为机构领域模型 DO。
func toBizInstitution(po *ent.Institution) *institutionbiz.Institution {
	if po == nil {
		return nil
	}
	return &institutionbiz.Institution{
		ID:             po.ID,
		Name:           po.Name,
		ShortName:      po.ShortName,
		ContactName:    po.ContactName,
		ContactPhone:   po.ContactPhone,
		ReferralCode:   po.ReferralCode,
		CommissionRate: po.CommissionRate,
		Status:         po.Status,
		CreatedAt:      po.CreatedAt,
		UpdatedAt:      po.UpdatedAt,
	}
}

// mapInstitutionConstraintError 将数据库唯一约束冲突映射为领域错误。
func mapInstitutionConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "referral_code") {
		return institutionbiz.ErrInstitutionReferralCodeExists
	}
	if strings.Contains(msg, "name") {
		return institutionbiz.ErrInstitutionNameExists
	}
	return err
}

// institutionRepo 实现 institutionbiz.InstitutionRepo。
type institutionRepo struct {
	data *Data
}

// NewInstitutionRepo 创建机构仓储，返回接口类型以保持依赖倒置。
func NewInstitutionRepo(data *Data) institutionbiz.InstitutionRepo {
	return &institutionRepo{data: data}
}

// FindByID 按主键查询机构。
func (r *institutionRepo) FindByID(ctx context.Context, id uuid.UUID) (*institutionbiz.Institution, error) {
	po, err := r.data.db.Institution.Query().Where(entinstitution.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionNotFound
		}
		return nil, err
	}
	return toBizInstitution(po), nil
}

// FindByReferralCode 按推荐码查询机构。
func (r *institutionRepo) FindByReferralCode(ctx context.Context, code string) (*institutionbiz.Institution, error) {
	po, err := r.data.db.Institution.Query().Where(entinstitution.ReferralCodeEQ(code)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionNotFound
		}
		return nil, err
	}
	return toBizInstitution(po), nil
}

// ListInstitutions 按 biz 层传入的 ListOption 查询机构列表。
func (r *institutionRepo) ListInstitutions(ctx context.Context, opts ...biz.ListOption) ([]*institutionbiz.Institution, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.Institution.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.Institution, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitution(po))
	}
	return out, nil
}

// CreateInstitution 新增机构。
func (r *institutionRepo) CreateInstitution(ctx context.Context, in *institutionbiz.Institution) (*institutionbiz.Institution, error) {
	status := in.Status
	if status == "" {
		status = institutionbiz.StatusPending
	}
	po, err := r.data.db.Institution.Create().
		SetName(in.Name).
		SetNillableShortName(in.ShortName).
		SetNillableContactName(in.ContactName).
		SetNillableContactPhone(in.ContactPhone).
		SetNillableReferralCode(in.ReferralCode).
		SetCommissionRate(in.CommissionRate).
		SetStatus(status).
		Save(ctx)
	if err != nil {
		return nil, mapInstitutionConstraintError(err)
	}
	return toBizInstitution(po), nil
}

// UpdateInstitution 更新机构基础信息与返点比例；状态不在此处修改。
func (r *institutionRepo) UpdateInstitution(ctx context.Context, in *institutionbiz.Institution) (*institutionbiz.Institution, error) {
	update := r.data.db.Institution.UpdateOneID(in.ID).
		SetName(in.Name).
		SetCommissionRate(in.CommissionRate)
	if in.ShortName != nil {
		update.SetShortName(*in.ShortName)
	} else {
		update.ClearShortName()
	}
	if in.ContactName != nil {
		update.SetContactName(*in.ContactName)
	} else {
		update.ClearContactName()
	}
	if in.ContactPhone != nil {
		update.SetContactPhone(*in.ContactPhone)
	} else {
		update.ClearContactPhone()
	}
	if in.ReferralCode != nil {
		update.SetReferralCode(*in.ReferralCode)
	} else {
		update.ClearReferralCode()
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionNotFound
		}
		return nil, mapInstitutionConstraintError(err)
	}
	return toBizInstitution(po), nil
}

// UpdateInstitutionStatus 更新机构状态并刷新 updated_at。
func (r *institutionRepo) UpdateInstitutionStatus(ctx context.Context, id uuid.UUID, status string, now time.Time) (*institutionbiz.Institution, error) {
	update := r.data.db.Institution.UpdateOneID(id).SetStatus(status)
	if !now.IsZero() {
		update.SetUpdatedAt(now)
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionNotFound
		}
		return nil, mapInstitutionConstraintError(err)
	}
	return toBizInstitution(po), nil
}
