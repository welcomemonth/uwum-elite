package data

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	refundbiz "github.com/welcomemonth/uwum-elite/internal/biz/refund"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/eventgroup"
	entorder "github.com/welcomemonth/uwum-elite/internal/data/ent/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	entpayment "github.com/welcomemonth/uwum-elite/internal/data/ent/payment"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/refundticket"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
)

// toBizRefundTicket 将 Ent 的 PO 转换为退款工单领域模型 DO。
func toBizRefundTicket(po *ent.RefundTicket) *refundbiz.RefundTicket {
	return &refundbiz.RefundTicket{
		ID:               po.ID,
		TicketNo:         po.TicketNo,
		OrderID:          po.OrderID,
		Reason:           po.Reason,
		Applicant:        po.Applicant,
		Amount:           po.Amount,
		Status:           refundbiz.RefundTicketStatus(po.Status),
		HandlerID:        po.HandlerID,
		RejectReason:     po.RejectReason,
		HandledAt:        po.HandledAt,
		CreatedByAdminID: po.CreatedByAdminID,
		CreatedAt:        po.CreatedAt,
		UpdatedAt:        po.UpdatedAt,
	}
}

// mapRefundConstraintError 将唯一约束冲突映射为领域错误。
func mapRefundConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	if strings.Contains(err.Error(), "ticket_no") {
		return refundbiz.ErrRefundTicketNoConflict
	}
	return err
}

// CommissionReverser 是退款完成事务内的佣金冲正钩子（由 T09 CommissionUsecase 实现）。
type CommissionReverser interface {
	ReverseForRefund(ctx context.Context, input institutionbiz.RefundReversalInput) error
}

// NewRefundCommissionReverser 将机构佣金用例适配为退款事务冲正接口。
func NewRefundCommissionReverser(uc *institutionbiz.CommissionUsecase) CommissionReverser {
	return uc
}

// refundTicketRepo 实现 refundbiz.RefundTicketRepo。
type refundTicketRepo struct {
	data     *Data
	reverser CommissionReverser
}

// NewRefundTicketRepo 创建退款工单仓储，返回接口类型以保持依赖倒置。
// reverser 可选：传入时在同一事务内按退款金额/比例冲正机构佣金。
func NewRefundTicketRepo(data *Data, reversers ...CommissionReverser) refundbiz.RefundTicketRepo {
	var reverser CommissionReverser
	if len(reversers) > 0 {
		reverser = reversers[0]
	}
	return &refundTicketRepo{data: data, reverser: reverser}
}

// NewRefundTicketRepoWithReverser 供 Wire 使用：显式注入佣金冲正钩子。
func NewRefundTicketRepoWithReverser(data *Data, reverser CommissionReverser) refundbiz.RefundTicketRepo {
	return NewRefundTicketRepo(data, reverser)
}

// FindByID 按主键查询退款工单。
func (r *refundTicketRepo) FindByID(ctx context.Context, id uuid.UUID) (*refundbiz.RefundTicket, error) {
	po, err := r.data.db.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	return toBizRefundTicket(po), nil
}

// FindOpenByOrder 查询订单下未完结的退款工单（pending/processing/approved/refund_failed）。
func (r *refundTicketRepo) FindOpenByOrder(ctx context.Context, orderID uuid.UUID) (*refundbiz.RefundTicket, error) {
	po, err := r.data.db.RefundTicket.Query().
		Where(
			refundticket.OrderIDEQ(orderID),
			refundticket.StatusIn(
				string(refundbiz.StatusPending),
				string(refundbiz.StatusProcessing),
				string(refundbiz.StatusApproved),
				string(refundbiz.StatusRefundFailed),
			),
		).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	return toBizRefundTicket(po), nil
}

// ListRefundTickets 按 biz 层传入的 ListOption 查询工单列表。
func (r *refundTicketRepo) ListRefundTickets(ctx context.Context, opts ...biz.ListOption) ([]*refundbiz.RefundTicket, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.RefundTicket.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*refundbiz.RefundTicket, 0, len(pos))
	for _, po := range pos {
		list = append(list, toBizRefundTicket(po))
	}
	return list, nil
}

// CreateRefundTicket 新增退款工单。
func (r *refundTicketRepo) CreateRefundTicket(ctx context.Context, t *refundbiz.RefundTicket) (*refundbiz.RefundTicket, error) {
	po, err := r.data.db.RefundTicket.Create().
		SetTicketNo(t.TicketNo).
		SetOrderID(t.OrderID).
		SetReason(t.Reason).
		SetNillableApplicant(t.Applicant).
		SetAmount(t.Amount).
		SetStatus(string(t.Status)).
		SetNillableHandlerID(t.HandlerID).
		SetNillableRejectReason(t.RejectReason).
		SetNillableHandledAt(t.HandledAt).
		SetNillableCreatedByAdminID(t.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		return nil, mapRefundConstraintError(err)
	}
	return toBizRefundTicket(po), nil
}

// ApproveRefund 同意退款：工单置 approved，订单置 refunding。
func (r *refundTicketRepo) ApproveRefund(ctx context.Context, id uuid.UUID, amount int64, adminID uuid.UUID, now time.Time) (*refundbiz.RefundTicket, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	switch po.Status {
	case string(refundbiz.StatusPending), string(refundbiz.StatusProcessing), string(refundbiz.StatusRefundFailed):
	default:
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}
	order, err := tx.Order.Query().Where(entorder.IDEQ(po.OrderID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, orderbiz.ErrOrderNotFound
		}
		return nil, err
	}
	if order.Status != string(orderbiz.StatusPaid) {
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}
	updated, err := tx.RefundTicket.UpdateOneID(id).
		SetStatus(string(refundbiz.StatusApproved)).
		SetAmount(amount).
		SetHandlerID(adminID).
		SetHandledAt(now).
		ClearRejectReason().
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if _, err := tx.Order.UpdateOneID(order.ID).
		SetStatus(string(orderbiz.StatusRefunding)).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRefundTicket(updated), nil
}

// RejectRefund 驳回退款：工单置 rejected，若订单退款中则回退 paid。
func (r *refundTicketRepo) RejectRefund(ctx context.Context, id uuid.UUID, reason string, adminID uuid.UUID, now time.Time) (*refundbiz.RefundTicket, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	switch po.Status {
	case string(refundbiz.StatusPending), string(refundbiz.StatusProcessing), string(refundbiz.StatusRefundFailed):
	default:
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}
	updated, err := tx.RefundTicket.UpdateOneID(id).
		SetStatus(string(refundbiz.StatusRejected)).
		SetRejectReason(reason).
		SetHandlerID(adminID).
		SetHandledAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if _, err := tx.Order.Update().
		Where(
			entorder.IDEQ(po.OrderID),
			entorder.StatusEQ(string(orderbiz.StatusRefunding)),
		).
		SetStatus(string(orderbiz.StatusPaid)).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRefundTicket(updated), nil
}

// FailRefund 标记退款失败：工单 refund_failed，订单回退 paid 以支持重试。
func (r *refundTicketRepo) FailRefund(ctx context.Context, id uuid.UUID, _ *string, now time.Time) (*refundbiz.RefundTicket, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	if po.Status != string(refundbiz.StatusApproved) {
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}
	updated, err := tx.RefundTicket.UpdateOneID(id).
		SetStatus(string(refundbiz.StatusRefundFailed)).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if _, err := tx.Order.Update().
		Where(
			entorder.IDEQ(po.OrderID),
			entorder.StatusEQ(string(orderbiz.StatusRefunding)),
		).
		SetStatus(string(orderbiz.StatusPaid)).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRefundTicket(updated), nil
}

// CompleteRefund 完成退款：工单 refunded、订单 refunded、关联报名单 withdrawn
// 并释放名额、写入 type=refund 支付流水；任一步失败整体回滚。
func (r *refundTicketRepo) CompleteRefund(ctx context.Context, id uuid.UUID, refundID string, now time.Time) (*refundbiz.RefundTicket, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.RefundTicket.Query().Where(refundticket.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, refundbiz.ErrRefundTicketNotFound
		}
		return nil, err
	}
	if po.Status != string(refundbiz.StatusApproved) {
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}
	order, err := tx.Order.Query().Where(entorder.IDEQ(po.OrderID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, orderbiz.ErrOrderNotFound
		}
		return nil, err
	}
	if order.Status != string(orderbiz.StatusRefunding) {
		rollback()
		return nil, refundbiz.ErrInvalidRefundTicketStatus
	}

	// 写入退款流水（refund_id 唯一，冲突回滚）
	if _, err := tx.Payment.Create().
		SetOrderID(order.ID).
		SetType(paybiz.TypeRefund).
		SetRefundID(refundID).
		SetAmount(po.Amount).
		SetStatus(paybiz.StatusSuccess).
		SetNotifiedAt(now).
		Save(ctx); err != nil {
		rollback()
		return nil, mapPaymentConstraintError(err)
	}

	// 订单置 refunded
	if _, err := tx.Order.UpdateOneID(order.ID).
		SetStatus(string(orderbiz.StatusRefunded)).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}

	// 关联报名单退赛并释放名额
	items, err := tx.OrderItem.Query().
		Where(
			orderitem.OrderIDEQ(order.ID),
			orderitem.ItemTypeEQ(orderbiz.ItemTypeRegistrationFee),
		).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	for _, it := range items {
		if it.RefID == nil {
			continue
		}
		reg, err := tx.Registration.Query().Where(registration.IDEQ(*it.RefID)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			rollback()
			return nil, err
		}
		if reg.Status != "active" {
			continue
		}
		if _, err := tx.Registration.UpdateOneID(reg.ID).
			SetStatus("withdrawn").
			SetWithdrawnAt(now).
			Save(ctx); err != nil {
			rollback()
			return nil, err
		}
		if _, err := tx.EventGroup.Update().
			Where(
				eventgroup.IDEQ(reg.GroupID),
				takenGreaterThanZero(),
			).
			AddTaken(-1).
			SetUpdatedAt(now).
			Save(ctx); err != nil {
			rollback()
			return nil, err
		}
	}

	updated, err := tx.RefundTicket.UpdateOneID(id).
		SetStatus(string(refundbiz.StatusRefunded)).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}

	// 同事务联动机构佣金冲正：传入本次退款金额与累计退款金额/比例（含本次退款流水）
	if r.reverser != nil {
		refundPays, err := tx.Payment.Query().
			Where(
				entpayment.OrderIDEQ(order.ID),
				entpayment.TypeEQ(paybiz.TypeRefund),
				entpayment.StatusEQ(paybiz.StatusSuccess),
			).
			All(ctx)
		if err != nil {
			rollback()
			return nil, err
		}
		var cumulativeRefunded int64
		for _, p := range refundPays {
			cumulativeRefunded += p.Amount
		}
		if err := r.reverser.ReverseForRefund(withTx(ctx, tx), institutionbiz.RefundReversalInput{
			OrderID:            order.ID,
			RefundID:           refundID,
			RefundAmount:       po.Amount,
			OrderAmount:        order.Amount,
			CumulativeRefunded: cumulativeRefunded,
		}); err != nil {
			rollback()
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizRefundTicket(updated), nil
}
