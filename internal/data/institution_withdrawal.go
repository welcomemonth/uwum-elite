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
	entwithdrawal "github.com/welcomemonth/uwum-elite/internal/data/ent/institutionwithdrawal"
	entpred "github.com/welcomemonth/uwum-elite/internal/data/ent/predicate"
)

// toBizInstitutionWithdrawal 将 Ent 的 PO 转换为提现单 DO。
func toBizInstitutionWithdrawal(po *ent.InstitutionWithdrawal) *institutionbiz.InstitutionWithdrawal {
	if po == nil {
		return nil
	}
	return &institutionbiz.InstitutionWithdrawal{
		ID:                po.ID,
		WithdrawalNo:      po.WithdrawalNo,
		InstitutionID:     po.InstitutionID,
		AccountID:         po.AccountID,
		RequestID:         po.RequestID,
		Amount:            po.Amount,
		Fee:               po.Fee,
		ActualAmount:      po.ActualAmount,
		PayoutChannel:     po.PayoutChannel,
		PayoutOpenID:      po.PayoutOpenid,
		PayoutName:        po.PayoutName,
		PayoutInfo:        po.PayoutInfo,
		Status:            po.Status,
		WxTransferNo:      po.WxTransferNo,
		WxTransferID:      po.WxTransferID,
		Attempts:          po.Attempts,
		LastError:         po.LastError,
		ApprovedByAdminID: po.ApprovedByAdminID,
		ApprovedAt:        po.ApprovedAt,
		PaidAt:            po.PaidAt,
		FailedAt:          po.FailedAt,
		RejectReason:      po.RejectReason,
		FailReason:        po.FailReason,
		Remark:            po.Remark,
		CreatedAt:         po.CreatedAt,
		UpdatedAt:         po.UpdatedAt,
	}
}

func toBizInstitutionWithdrawals(pos []*ent.InstitutionWithdrawal) []*institutionbiz.InstitutionWithdrawal {
	out := make([]*institutionbiz.InstitutionWithdrawal, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionWithdrawal(po))
	}
	return out
}

// mapWithdrawalConstraintError 将唯一约束冲突映射为领域错误。
func mapWithdrawalConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "uq_institution_withdrawals_request") ||
		(strings.Contains(msg, "institution_id") && strings.Contains(msg, "request_id")):
		return institutionbiz.ErrInstitutionWithdrawalRequestConflict
	case strings.Contains(msg, "uq_institution_withdrawals_wx_transfer_id") ||
		strings.Contains(msg, "wx_transfer_id"):
		return institutionbiz.ErrInstitutionWithdrawalTransferIDConflict
	case strings.Contains(msg, "withdrawal_no") || strings.Contains(msg, "wx_transfer_no"):
		return institutionbiz.ErrInstitutionWithdrawalNoConflict
	}
	return err
}

// institutionWithdrawalRepo 实现 institutionbiz.InstitutionWithdrawalRepo。
type institutionWithdrawalRepo struct {
	data *Data
}

// NewInstitutionWithdrawalRepo 创建机构提现仓储，返回接口类型以保持依赖倒置。
func NewInstitutionWithdrawalRepo(data *Data) institutionbiz.InstitutionWithdrawalRepo {
	return &institutionWithdrawalRepo{data: data}
}

// FindByID 按主键查询提现单。
func (r *institutionWithdrawalRepo) FindByID(ctx context.Context, id uuid.UUID) (*institutionbiz.InstitutionWithdrawal, error) {
	po, err := r.data.client(ctx).InstitutionWithdrawal.Query().
		Where(entwithdrawal.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionWithdrawalNotFound
		}
		return nil, err
	}
	return toBizInstitutionWithdrawal(po), nil
}

// FindByInstitutionRequest 按机构 + request_id 查询提现单（幂等键）。
func (r *institutionWithdrawalRepo) FindByInstitutionRequest(
	ctx context.Context,
	institutionID uuid.UUID,
	requestID string,
) (*institutionbiz.InstitutionWithdrawal, error) {
	po, err := r.data.client(ctx).InstitutionWithdrawal.Query().
		Where(
			entwithdrawal.InstitutionIDEQ(institutionID),
			entwithdrawal.RequestIDEQ(requestID),
		).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionWithdrawalNotFound
		}
		return nil, err
	}
	return toBizInstitutionWithdrawal(po), nil
}

// ListWithdrawals 后台按 ListOption 查询全部提现单。
func (r *institutionWithdrawalRepo) ListWithdrawals(
	ctx context.Context,
	opts ...biz.ListOption,
) ([]*institutionbiz.InstitutionWithdrawal, error) {
	return r.list(ctx, nil, opts...)
}

// ListByInstitution 机构端按 ListOption 查询本机构提现单；institution_id 条件强制 AND。
func (r *institutionWithdrawalRepo) ListByInstitution(
	ctx context.Context,
	institutionID uuid.UUID,
	opts ...biz.ListOption,
) ([]*institutionbiz.InstitutionWithdrawal, error) {
	return r.list(ctx, []entpred.InstitutionWithdrawal{
		entwithdrawal.InstitutionIDEQ(institutionID),
	}, opts...)
}

func (r *institutionWithdrawalRepo) list(
	ctx context.Context,
	base []entpred.InstitutionWithdrawal,
	opts ...biz.ListOption,
) ([]*institutionbiz.InstitutionWithdrawal, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	preds := append([]entpred.InstitutionWithdrawal{}, base...)
	preds = append(preds, ents.ApplyFilter(o.Filter))
	query := r.data.client(ctx).InstitutionWithdrawal.Query().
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
	return toBizInstitutionWithdrawals(pos), nil
}

// RunInTx 在数据库事务中执行 fn；ctx 已处于事务时直接复用当前事务。
func (r *institutionWithdrawalRepo) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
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

// CreateWithdrawal 写入提现单，唯一约束冲突映射为领域错误。
func (r *institutionWithdrawalRepo) CreateWithdrawal(
	ctx context.Context,
	in *institutionbiz.InstitutionWithdrawal,
) (*institutionbiz.InstitutionWithdrawal, error) {
	status := in.Status
	if status == "" {
		status = institutionbiz.WithdrawalStatusPending
	}
	po, err := r.data.client(ctx).InstitutionWithdrawal.Create().
		SetWithdrawalNo(in.WithdrawalNo).
		SetInstitutionID(in.InstitutionID).
		SetAccountID(in.AccountID).
		SetNillableRequestID(in.RequestID).
		SetAmount(in.Amount).
		SetFee(in.Fee).
		SetActualAmount(in.ActualAmount).
		SetPayoutChannel(in.PayoutChannel).
		SetNillablePayoutOpenid(in.PayoutOpenID).
		SetPayoutName(in.PayoutName).
		SetNillablePayoutInfo(in.PayoutInfo).
		SetStatus(status).
		SetWxTransferNo(in.WxTransferNo).
		SetNillableWxTransferID(in.WxTransferID).
		SetAttempts(in.Attempts).
		SetNillableLastError(in.LastError).
		SetNillableApprovedByAdminID(in.ApprovedByAdminID).
		SetNillableApprovedAt(in.ApprovedAt).
		SetNillablePaidAt(in.PaidAt).
		SetNillableFailedAt(in.FailedAt).
		SetNillableRejectReason(in.RejectReason).
		SetNillableFailReason(in.FailReason).
		SetNillableRemark(in.Remark).
		Save(ctx)
	if err != nil {
		return nil, mapWithdrawalConstraintError(err)
	}
	return toBizInstitutionWithdrawal(po), nil
}

// ApproveWithdrawal 条件更新 pending→approved。
func (r *institutionWithdrawalRepo) ApproveWithdrawal(
	ctx context.Context,
	id, adminID uuid.UUID,
	now time.Time,
) (*institutionbiz.InstitutionWithdrawal, bool, error) {
	client := r.data.client(ctx)
	n, err := client.InstitutionWithdrawal.Update().
		Where(
			entwithdrawal.IDEQ(id),
			entwithdrawal.StatusEQ(institutionbiz.WithdrawalStatusPending),
		).
		SetStatus(institutionbiz.WithdrawalStatusApproved).
		SetApprovedByAdminID(adminID).
		SetApprovedAt(now).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return nil, false, err
	}
	po, err := r.findWithClient(ctx, client, id)
	if err != nil {
		return nil, false, err
	}
	return toBizInstitutionWithdrawal(po), n > 0, nil
}

// RejectWithdrawal 条件更新 pending→rejected。
func (r *institutionWithdrawalRepo) RejectWithdrawal(
	ctx context.Context,
	id uuid.UUID,
	reason string,
	now time.Time,
) (*institutionbiz.InstitutionWithdrawal, bool, error) {
	client := r.data.client(ctx)
	n, err := client.InstitutionWithdrawal.Update().
		Where(
			entwithdrawal.IDEQ(id),
			entwithdrawal.StatusEQ(institutionbiz.WithdrawalStatusPending),
		).
		SetStatus(institutionbiz.WithdrawalStatusRejected).
		SetRejectReason(reason).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return nil, false, err
	}
	po, err := r.findWithClient(ctx, client, id)
	if err != nil {
		return nil, false, err
	}
	return toBizInstitutionWithdrawal(po), n > 0, nil
}

// StartPay 条件更新 fromStatus→paying 并累加 attempts。
func (r *institutionWithdrawalRepo) StartPay(
	ctx context.Context,
	id uuid.UUID,
	fromStatus string,
	now time.Time,
) (*institutionbiz.InstitutionWithdrawal, bool, error) {
	client := r.data.client(ctx)
	n, err := client.InstitutionWithdrawal.Update().
		Where(
			entwithdrawal.IDEQ(id),
			entwithdrawal.StatusEQ(fromStatus),
		).
		SetStatus(institutionbiz.WithdrawalStatusPaying).
		AddAttempts(1).
		SetUpdatedAt(now).
		ClearFailReason().
		Save(ctx)
	if err != nil {
		return nil, false, err
	}
	po, err := r.findWithClient(ctx, client, id)
	if err != nil {
		return nil, false, err
	}
	return toBizInstitutionWithdrawal(po), n > 0, nil
}

// MarkPaid 条件更新 paying→paid。
func (r *institutionWithdrawalRepo) MarkPaid(
	ctx context.Context,
	id uuid.UUID,
	transferID string,
	now time.Time,
) (*institutionbiz.InstitutionWithdrawal, bool, error) {
	client := r.data.client(ctx)
	upd := client.InstitutionWithdrawal.Update().
		Where(
			entwithdrawal.IDEQ(id),
			entwithdrawal.StatusEQ(institutionbiz.WithdrawalStatusPaying),
		).
		SetStatus(institutionbiz.WithdrawalStatusPaid).
		SetPaidAt(now).
		SetUpdatedAt(now).
		ClearFailReason().
		ClearLastError()
	if strings.TrimSpace(transferID) != "" {
		upd.SetWxTransferID(transferID)
	} else {
		upd.ClearWxTransferID()
	}
	n, err := upd.Save(ctx)
	if err != nil {
		return nil, false, mapWithdrawalConstraintError(err)
	}
	po, err := r.findWithClient(ctx, client, id)
	if err != nil {
		return nil, false, err
	}
	return toBizInstitutionWithdrawal(po), n > 0, nil
}

// MarkFailed 条件更新 paying→failed。
func (r *institutionWithdrawalRepo) MarkFailed(
	ctx context.Context,
	id uuid.UUID,
	reason string,
	now time.Time,
) (*institutionbiz.InstitutionWithdrawal, bool, error) {
	client := r.data.client(ctx)
	n, err := client.InstitutionWithdrawal.Update().
		Where(
			entwithdrawal.IDEQ(id),
			entwithdrawal.StatusEQ(institutionbiz.WithdrawalStatusPaying),
		).
		SetStatus(institutionbiz.WithdrawalStatusFailed).
		SetFailedAt(now).
		SetFailReason(reason).
		SetLastError(reason).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return nil, false, err
	}
	po, err := r.findWithClient(ctx, client, id)
	if err != nil {
		return nil, false, err
	}
	return toBizInstitutionWithdrawal(po), n > 0, nil
}

// findWithClient 使用指定客户端按 ID 查询提现单。
func (r *institutionWithdrawalRepo) findWithClient(
	ctx context.Context,
	client *ent.Client,
	id uuid.UUID,
) (*ent.InstitutionWithdrawal, error) {
	po, err := client.InstitutionWithdrawal.Query().Where(entwithdrawal.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionWithdrawalNotFound
		}
		return nil, err
	}
	return po, nil
}
