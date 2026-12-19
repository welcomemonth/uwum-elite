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
	entpayout "github.com/welcomemonth/uwum-elite/internal/data/ent/institutionpayoutaccount"
	entpred "github.com/welcomemonth/uwum-elite/internal/data/ent/predicate"
)

// toBizInstitutionPayoutAccount 将 Ent 的 PO 转换为机构收款账户领域模型 DO。
func toBizInstitutionPayoutAccount(po *ent.InstitutionPayoutAccount) *institutionbiz.InstitutionPayoutAccount {
	if po == nil {
		return nil
	}
	return &institutionbiz.InstitutionPayoutAccount{
		ID:            po.ID,
		InstitutionID: po.InstitutionID,
		Channel:       po.Channel,
		WxAppID:       po.WxAppID,
		WxOpenID:      po.WxOpenid,
		PayeeName:     po.PayeeName,
		BankName:      po.BankName,
		BankAccount:   po.BankAccount,
		BankHolder:    po.BankHolder,
		Verified:      po.Verified,
		IsDefault:     po.IsDefault,
		Status:        po.Status,
		CreatedAt:     po.CreatedAt,
		UpdatedAt:     po.UpdatedAt,
	}
}

func toBizInstitutionPayoutAccounts(pos []*ent.InstitutionPayoutAccount) []*institutionbiz.InstitutionPayoutAccount {
	out := make([]*institutionbiz.InstitutionPayoutAccount, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionPayoutAccount(po))
	}
	return out
}

// mapPayoutAccountConstraintError 将默认账户部分唯一索引冲突映射为领域错误。
func mapPayoutAccountConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(strings.ToUpper(msg), "UNIQUE") || strings.Contains(msg, "uq_payout_account_default") {
		return institutionbiz.ErrInstitutionPayoutAccountDefaultConflict
	}
	return err
}

// applyPayoutAccountCreate 将 DO 字段写入 ent 创建构造器。
func applyPayoutAccountCreate(
	c *ent.InstitutionPayoutAccountCreate,
	in *institutionbiz.InstitutionPayoutAccount,
	status string,
) *ent.InstitutionPayoutAccountCreate {
	return c.
		SetInstitutionID(in.InstitutionID).
		SetChannel(in.Channel).
		SetNillableWxAppID(in.WxAppID).
		SetNillableWxOpenid(in.WxOpenID).
		SetPayeeName(in.PayeeName).
		SetNillableBankName(in.BankName).
		SetNillableBankAccount(in.BankAccount).
		SetNillableBankHolder(in.BankHolder).
		SetVerified(in.Verified).
		SetIsDefault(in.IsDefault).
		SetStatus(status)
}

// institutionPayoutAccountRepo 实现 institutionbiz.InstitutionPayoutAccountRepo。
type institutionPayoutAccountRepo struct {
	data *Data
}

// NewInstitutionPayoutAccountRepo 创建机构收款账户仓储，返回接口类型以保持依赖倒置。
func NewInstitutionPayoutAccountRepo(data *Data) institutionbiz.InstitutionPayoutAccountRepo {
	return &institutionPayoutAccountRepo{data: data}
}

// FindByID 按主键查询收款账户。
func (r *institutionPayoutAccountRepo) FindByID(ctx context.Context, id uuid.UUID) (*institutionbiz.InstitutionPayoutAccount, error) {
	po, err := r.data.db.InstitutionPayoutAccount.Query().Where(entpayout.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionPayoutAccountNotFound
		}
		return nil, err
	}
	return toBizInstitutionPayoutAccount(po), nil
}

// FindDefaultByInstitution 查询机构当前 active 默认收款账户。
func (r *institutionPayoutAccountRepo) FindDefaultByInstitution(ctx context.Context, institutionID uuid.UUID) (*institutionbiz.InstitutionPayoutAccount, error) {
	po, err := r.data.db.InstitutionPayoutAccount.Query().
		Where(
			entpayout.InstitutionIDEQ(institutionID),
			entpayout.IsDefault(true),
			entpayout.StatusEQ(institutionbiz.PayoutStatusActive),
		).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionPayoutAccountNotFound
		}
		return nil, err
	}
	return toBizInstitutionPayoutAccount(po), nil
}

// ListAll 按 ListOption 查询全部机构收款账户（后台）。
func (r *institutionPayoutAccountRepo) ListAll(ctx context.Context, opts ...biz.ListOption) ([]*institutionbiz.InstitutionPayoutAccount, error) {
	return r.list(ctx, nil, opts...)
}

// ListByInstitution 按 ListOption 查询指定机构的收款账户；institution_id 条件强制 AND。
func (r *institutionPayoutAccountRepo) ListByInstitution(
	ctx context.Context,
	institutionID uuid.UUID,
	opts ...biz.ListOption,
) ([]*institutionbiz.InstitutionPayoutAccount, error) {
	return r.list(ctx, []entpred.InstitutionPayoutAccount{
		entpayout.InstitutionIDEQ(institutionID),
	}, opts...)
}

// list 统一处理筛选、排序与分页。
func (r *institutionPayoutAccountRepo) list(
	ctx context.Context,
	base []entpred.InstitutionPayoutAccount,
	opts ...biz.ListOption,
) ([]*institutionbiz.InstitutionPayoutAccount, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	preds := append([]entpred.InstitutionPayoutAccount{}, base...)
	preds = append(preds, ents.ApplyFilter(o.Filter))
	query := r.data.db.InstitutionPayoutAccount.Query().
		Where(preds...).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset)
	if o.Limit >= 0 {
		query = query.Limit(o.Limit)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, err
	}
	return toBizInstitutionPayoutAccounts(pos), nil
}

// Create 创建收款账户；IsDefault=true 时在事务内先取消该机构原 active 默认。
func (r *institutionPayoutAccountRepo) Create(
	ctx context.Context,
	in *institutionbiz.InstitutionPayoutAccount,
) (*institutionbiz.InstitutionPayoutAccount, error) {
	status := in.Status
	if status == "" {
		status = institutionbiz.PayoutStatusActive
	}
	if !in.IsDefault || status != institutionbiz.PayoutStatusActive {
		po, err := applyPayoutAccountCreate(r.data.db.InstitutionPayoutAccount.Create(), in, status).Save(ctx)
		if err != nil {
			return nil, mapPayoutAccountConstraintError(err)
		}
		return toBizInstitutionPayoutAccount(po), nil
	}

	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }
	if _, err := tx.InstitutionPayoutAccount.Update().
		Where(
			entpayout.InstitutionIDEQ(in.InstitutionID),
			entpayout.IsDefault(true),
			entpayout.StatusEQ(institutionbiz.PayoutStatusActive),
		).
		SetIsDefault(false).
		SetUpdatedAt(time.Now().UTC()).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}
	po, err := applyPayoutAccountCreate(tx.InstitutionPayoutAccount.Create(), in, status).Save(ctx)
	if err != nil {
		rollback()
		return nil, mapPayoutAccountConstraintError(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizInstitutionPayoutAccount(po), nil
}

// Update 更新收款账户可写字段（渠道、收款字段、verified、is_default、status）。
func (r *institutionPayoutAccountRepo) Update(
	ctx context.Context,
	in *institutionbiz.InstitutionPayoutAccount,
) (*institutionbiz.InstitutionPayoutAccount, error) {
	update := r.data.db.InstitutionPayoutAccount.UpdateOneID(in.ID).
		SetChannel(in.Channel).
		SetPayeeName(in.PayeeName).
		SetVerified(in.Verified).
		SetIsDefault(in.IsDefault)
	if in.WxAppID != nil {
		update.SetWxAppID(*in.WxAppID)
	} else {
		update.ClearWxAppID()
	}
	if in.WxOpenID != nil {
		update.SetWxOpenid(*in.WxOpenID)
	} else {
		update.ClearWxOpenid()
	}
	if in.BankName != nil {
		update.SetBankName(*in.BankName)
	} else {
		update.ClearBankName()
	}
	if in.BankAccount != nil {
		update.SetBankAccount(*in.BankAccount)
	} else {
		update.ClearBankAccount()
	}
	if in.BankHolder != nil {
		update.SetBankHolder(*in.BankHolder)
	} else {
		update.ClearBankHolder()
	}
	if in.Status != "" {
		update.SetStatus(in.Status)
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionPayoutAccountNotFound
		}
		return nil, mapPayoutAccountConstraintError(err)
	}
	return toBizInstitutionPayoutAccount(po), nil
}

// Disable 在同一机构范围内停用账户：status=disabled 且 is_default=false；重复停用幂等。
func (r *institutionPayoutAccountRepo) Disable(
	ctx context.Context,
	institutionID, id uuid.UUID,
	now time.Time,
) (*institutionbiz.InstitutionPayoutAccount, error) {
	target, err := r.data.db.InstitutionPayoutAccount.Query().
		Where(entpayout.IDEQ(id), entpayout.InstitutionIDEQ(institutionID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionPayoutAccountNotFound
		}
		return nil, err
	}
	if target.Status == institutionbiz.PayoutStatusDisabled && !target.IsDefault {
		return toBizInstitutionPayoutAccount(target), nil
	}
	po, err := r.data.db.InstitutionPayoutAccount.UpdateOneID(id).
		SetStatus(institutionbiz.PayoutStatusDisabled).
		SetIsDefault(false).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionPayoutAccountNotFound
		}
		return nil, err
	}
	return toBizInstitutionPayoutAccount(po), nil
}

// SetDefault 在事务内取消该机构旧 active 默认并设置目标账户为默认。
// 目标不存在（或不属于该机构）返回 ErrNotFound；目标非 active 返回 ErrDisabled。
func (r *institutionPayoutAccountRepo) SetDefault(
	ctx context.Context,
	institutionID, id uuid.UUID,
	now time.Time,
) (*institutionbiz.InstitutionPayoutAccount, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }
	target, err := tx.InstitutionPayoutAccount.Query().
		Where(entpayout.IDEQ(id), entpayout.InstitutionIDEQ(institutionID)).
		Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionPayoutAccountNotFound
		}
		return nil, err
	}
	if target.Status != institutionbiz.PayoutStatusActive {
		rollback()
		return nil, institutionbiz.ErrInstitutionPayoutAccountDisabled
	}
	if _, err := tx.InstitutionPayoutAccount.Update().
		Where(
			entpayout.InstitutionIDEQ(institutionID),
			entpayout.IsDefault(true),
			entpayout.StatusEQ(institutionbiz.PayoutStatusActive),
		).
		SetIsDefault(false).
		SetUpdatedAt(now).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}
	po, err := tx.InstitutionPayoutAccount.UpdateOneID(id).
		SetIsDefault(true).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, mapPayoutAccountConstraintError(err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizInstitutionPayoutAccount(po), nil
}

// SetVerified 更新后台核验状态。
func (r *institutionPayoutAccountRepo) SetVerified(
	ctx context.Context,
	id uuid.UUID,
	verified bool,
	now time.Time,
) (*institutionbiz.InstitutionPayoutAccount, error) {
	po, err := r.data.db.InstitutionPayoutAccount.UpdateOneID(id).
		SetVerified(verified).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionPayoutAccountNotFound
		}
		return nil, err
	}
	return toBizInstitutionPayoutAccount(po), nil
}
