package data

import (
	"context"
	"time"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entbalance "github.com/welcomemonth/uwum-elite/internal/data/ent/institutionbalance"
	entlog "github.com/welcomemonth/uwum-elite/internal/data/ent/institutionbalancelog"
)

// toBizInstitutionBalance 将 Ent 的 PO 转换为机构余额 DO。
func toBizInstitutionBalance(po *ent.InstitutionBalance) *institutionbiz.InstitutionBalance {
	if po == nil {
		return nil
	}
	return &institutionbiz.InstitutionBalance{
		InstitutionID:     po.ID,
		PendingAmount:     po.PendingAmount,
		AvailableAmount:   po.AvailableAmount,
		WithdrawingAmount: po.WithdrawingAmount,
		TotalEarned:       po.TotalEarned,
		TotalWithdrawn:    po.TotalWithdrawn,
		CreatedAt:         po.CreatedAt,
		UpdatedAt:         po.UpdatedAt,
	}
}

// toBizInstitutionBalanceLog 将 Ent 的流水 PO 转换为 DO。
func toBizInstitutionBalanceLog(po *ent.InstitutionBalanceLog) *institutionbiz.InstitutionBalanceLog {
	if po == nil {
		return nil
	}
	return &institutionbiz.InstitutionBalanceLog{
		ID:                po.ID,
		InstitutionID:     po.InstitutionID,
		Type:              po.Type,
		Amount:            po.Amount,
		PendingBefore:     po.PendingBefore,
		PendingAfter:      po.PendingAfter,
		AvailableBefore:   po.AvailableBefore,
		AvailableAfter:    po.AvailableAfter,
		WithdrawingBefore: po.WithdrawingBefore,
		WithdrawingAfter:  po.WithdrawingAfter,
		RefType:           po.RefType,
		RefID:             po.RefID,
		IdempotencyKey:    po.IdempotencyKey,
		OperatorAdminID:   po.OperatorAdminID,
		Remark:            po.Remark,
		CreatedAt:         po.CreatedAt,
	}
}

// balanceRepo 实现 institutionbiz.BalanceRepo。
type balanceRepo struct {
	data *Data
}

// NewBalanceRepo 创建机构余额仓储，返回接口类型以保持依赖倒置。
func NewBalanceRepo(data *Data) institutionbiz.BalanceRepo {
	return &balanceRepo{data: data}
}

// FindBalance 查询机构余额；未发生任何动账时返回 ErrInstitutionBalanceNotFound。
func (r *balanceRepo) FindBalance(ctx context.Context, institutionID uuid.UUID) (*institutionbiz.InstitutionBalance, error) {
	po, err := r.data.client(ctx).InstitutionBalance.Query().
		Where(entbalance.IDEQ(institutionID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionBalanceNotFound
		}
		return nil, err
	}
	return toBizInstitutionBalance(po), nil
}

// ListBalances 按 ListOption 查询机构余额列表。
func (r *balanceRepo) ListBalances(ctx context.Context, opts ...biz.ListOption) ([]*institutionbiz.InstitutionBalance, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.client(ctx).InstitutionBalance.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Offset(o.Offset)
	if o.Limit >= 0 {
		query = query.Limit(o.Limit)
	}
	pos, err := query.Order(ents.ApplyOrderBy(o.OrderBy)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.InstitutionBalance, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionBalance(po))
	}
	return out, nil
}

// ListBalanceLogs 按 ListOption 查询机构余额流水。
func (r *balanceRepo) ListBalanceLogs(ctx context.Context, opts ...biz.ListOption) ([]*institutionbiz.InstitutionBalanceLog, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.client(ctx).InstitutionBalanceLog.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Offset(o.Offset)
	if o.Limit >= 0 {
		query = query.Limit(o.Limit)
	}
	pos, err := query.Order(ents.ApplyOrderBy(o.OrderBy)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.InstitutionBalanceLog, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionBalanceLog(po))
	}
	return out, nil
}

// ApplyBalanceChange 原子完成幂等检查、条件更新余额、写入流水。
// ctx 已携带事务时加入该事务；否则自行开启并提交/回滚事务。
func (r *balanceRepo) ApplyBalanceChange(
	ctx context.Context,
	change *institutionbiz.BalanceChange,
) (*institutionbiz.InstitutionBalanceLog, *institutionbiz.InstitutionBalance, bool, error) {
	if change == nil || change.InstitutionID == uuid.Nil {
		return nil, nil, false, institutionbiz.ErrInvalidInstitutionBalanceParameter
	}
	ownTx := false
	if _, ok := txFromContext(ctx); !ok {
		tx, err := r.data.db.Tx(ctx)
		if err != nil {
			return nil, nil, false, err
		}
		ctx = withTx(ctx, tx)
		ownTx = true
	}
	var tx *ent.Tx
	if t, ok := txFromContext(ctx); ok {
		tx = t
	}
	rollback := func() {
		if ownTx && tx != nil {
			_ = tx.Rollback()
		}
	}
	commit := func() error {
		if ownTx && tx != nil {
			return tx.Commit()
		}
		return nil
	}

	client := r.data.client(ctx)

	// 1. 幂等检查：命中已有流水直接返回（不重复动账）
	if existing, err := client.InstitutionBalanceLog.Query().
		Where(entlog.IdempotencyKeyEQ(change.IdempotencyKey)).Only(ctx); err == nil {
		if existing.InstitutionID != change.InstitutionID {
			rollback()
			return nil, nil, false, institutionbiz.ErrInvalidInstitutionBalanceParameter
		}
		bal, findErr := r.findBalanceWithClient(ctx, client, change.InstitutionID)
		if findErr != nil {
			rollback()
			return nil, nil, false, findErr
		}
		if err := commit(); err != nil {
			return nil, nil, false, err
		}
		return toBizInstitutionBalanceLog(existing), bal, false, nil
	} else if !ent.IsNotFound(err) {
		rollback()
		return nil, nil, false, err
	}

	// 2. 确保余额行存在（不存在则初始化为全 0）
	balPO, err := client.InstitutionBalance.Query().
		Where(entbalance.IDEQ(change.InstitutionID)).Only(ctx)
	if err != nil {
		if !ent.IsNotFound(err) {
			rollback()
			return nil, nil, false, err
		}
		created, createErr := client.InstitutionBalance.Create().
			SetID(change.InstitutionID).
			Save(ctx)
		if createErr != nil {
			if ent.IsConstraintError(createErr) {
				balPO, err = client.InstitutionBalance.Query().
					Where(entbalance.IDEQ(change.InstitutionID)).Only(ctx)
				if err != nil {
					rollback()
					return nil, nil, false, err
				}
			} else {
				rollback()
				return nil, nil, false, createErr
			}
		} else {
			balPO = created
		}
	}
	pendingBefore := balPO.PendingAmount
	availableBefore := balPO.AvailableAmount
	withdrawingBefore := balPO.WithdrawingAmount

	// 3. 条件 UPDATE 原子更新三桶与累计字段：负向变动在 WHERE 中校验余额充足防透支
	now := time.Now().UTC()
	upd := client.InstitutionBalance.Update().
		Where(entbalance.IDEQ(change.InstitutionID))
	if d := change.PendingDelta; d != 0 {
		if d < 0 {
			upd.Where(entbalance.PendingAmountGTE(-d))
		}
		upd.AddPendingAmount(d)
	}
	if d := change.AvailableDelta; d != 0 {
		if d < 0 && !change.AllowNegativeAvailable {
			upd.Where(entbalance.AvailableAmountGTE(-d))
		}
		upd.AddAvailableAmount(d)
	}
	if d := change.WithdrawingDelta; d != 0 {
		if d < 0 {
			upd.Where(entbalance.WithdrawingAmountGTE(-d))
		}
		upd.AddWithdrawingAmount(d)
	}
	if d := change.TotalEarnedDelta; d != 0 {
		upd.AddTotalEarned(d)
	}
	if d := change.TotalWithdrawnDelta; d != 0 {
		upd.AddTotalWithdrawn(d)
	}
	upd.SetUpdatedAt(now)
	affected, err := upd.Save(ctx)
	if err != nil {
		rollback()
		return nil, nil, false, err
	}
	if affected == 0 {
		rollback()
		return nil, nil, false, institutionbiz.ErrInstitutionBalanceInsufficient
	}

	// 4. 读取更新后的余额并写入只追加流水（before/after 恒等式）
	updated, err := client.InstitutionBalance.Query().
		Where(entbalance.IDEQ(change.InstitutionID)).Only(ctx)
	if err != nil {
		rollback()
		return nil, nil, false, err
	}
	logCreate := client.InstitutionBalanceLog.Create().
		SetInstitutionID(change.InstitutionID).
		SetType(change.Type).
		SetAmount(change.Amount).
		SetPendingBefore(pendingBefore).
		SetPendingAfter(updated.PendingAmount).
		SetAvailableBefore(availableBefore).
		SetAvailableAfter(updated.AvailableAmount).
		SetWithdrawingBefore(withdrawingBefore).
		SetWithdrawingAfter(updated.WithdrawingAmount).
		SetIdempotencyKey(change.IdempotencyKey).
		SetNillableRefType(change.RefType).
		SetNillableRefID(change.RefID).
		SetNillableOperatorAdminID(change.OperatorAdminID).
		SetNillableRemark(change.Remark)
	logPO, err := logCreate.Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			rollback()
			if ownTx {
				// 并发下同一幂等键已被其他事务写入：回滚后返回已有流水
				existing, findErr := r.data.db.InstitutionBalanceLog.Query().
					Where(entlog.IdempotencyKeyEQ(change.IdempotencyKey)).Only(context.Background())
				if findErr == nil {
					bal, balErr := r.findBalanceWithClient(context.Background(), r.data.db, existing.InstitutionID)
					if balErr != nil {
						return nil, nil, false, balErr
					}
					return toBizInstitutionBalanceLog(existing), bal, false, nil
				}
			}
			return nil, nil, false, err
		}
		rollback()
		return nil, nil, false, err
	}

	if err := commit(); err != nil {
		return nil, nil, false, err
	}
	return toBizInstitutionBalanceLog(logPO), toBizInstitutionBalance(updated), true, nil
}

// findBalanceWithClient 使用指定客户端查询余额。
func (r *balanceRepo) findBalanceWithClient(
	ctx context.Context,
	client *ent.Client,
	institutionID uuid.UUID,
) (*institutionbiz.InstitutionBalance, error) {
	po, err := client.InstitutionBalance.Query().
		Where(entbalance.IDEQ(institutionID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionBalanceNotFound
		}
		return nil, err
	}
	return toBizInstitutionBalance(po), nil
}

// FindBalanceLogByIdempotencyKey 按幂等键查询流水；不存在时返回 (nil, nil)。
func (r *balanceRepo) FindBalanceLogByIdempotencyKey(ctx context.Context, key string) (*institutionbiz.InstitutionBalanceLog, error) {
	po, err := r.data.client(ctx).InstitutionBalanceLog.Query().
		Where(entlog.IdempotencyKeyEQ(key)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return toBizInstitutionBalanceLog(po), nil
}
