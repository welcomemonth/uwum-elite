package data

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entorder "github.com/welcomemonth/uwum-elite/internal/data/ent/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/payment"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
)

// toBizPayment 将 Ent 的 PO 转换为支付流水领域模型 DO。
func toBizPayment(po *ent.Payment) *paybiz.Payment {
	return &paybiz.Payment{
		ID:            po.ID,
		OrderID:       po.OrderID,
		Type:          po.Type,
		PrepayID:      po.PrepayID,
		TransactionID: po.TransactionID,
		RefundID:      po.RefundID,
		Amount:        po.Amount,
		Status:        po.Status,
		RawCallback:   po.RawCallback,
		NotifiedAt:    po.NotifiedAt,
		CreatedAt:     po.CreatedAt,
		UpdatedAt:     po.UpdatedAt,
	}
}

// mapPaymentConstraintError 将唯一约束冲突映射为领域错误。
func mapPaymentConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	if strings.Contains(msg, "transaction_id") || strings.Contains(msg, "refund_id") {
		return paybiz.ErrPaymentTransactionDuplicate
	}
	return err
}

// paymentRepo 实现 paybiz.PaymentRepo。
type paymentRepo struct {
	data *Data
}

// NewPaymentRepo 创建支付流水仓储，返回接口类型以保持依赖倒置。
func NewPaymentRepo(data *Data) paybiz.PaymentRepo {
	return &paymentRepo{data: data}
}

// FindByID 按主键查询流水。
func (r *paymentRepo) FindByID(ctx context.Context, id uuid.UUID) (*paybiz.Payment, error) {
	po, err := r.data.db.Payment.Query().Where(payment.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, paybiz.ErrPaymentNotFound
		}
		return nil, err
	}
	return toBizPayment(po), nil
}

// FindByTransactionID 按微信支付订单号查询流水。
func (r *paymentRepo) FindByTransactionID(ctx context.Context, transactionID string) (*paybiz.Payment, error) {
	po, err := r.data.db.Payment.Query().Where(payment.TransactionIDEQ(transactionID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, paybiz.ErrPaymentNotFound
		}
		return nil, err
	}
	return toBizPayment(po), nil
}

// ListPayments 按 biz 层传入的 ListOption 查询流水列表。
func (r *paymentRepo) ListPayments(ctx context.Context, opts ...biz.ListOption) ([]*paybiz.Payment, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.Payment.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*paybiz.Payment, 0, len(pos))
	for _, po := range pos {
		list = append(list, toBizPayment(po))
	}
	return list, nil
}

// RecordPayment 在同一事务内完成：
// 1. 交易号幂等检查（命中直接返回首条流水）；
// 2. 校验订单存在且为 pending_payment；
// 3. 写入流水；
// 4. 成功流水同步将订单置为 paid，并把关联的待支付报名单置为 active。
func (r *paymentRepo) RecordPayment(ctx context.Context, p *paybiz.Payment, now time.Time) (*paybiz.Payment, bool, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, false, err
	}
	rollback := func() { _ = tx.Rollback() }

	// 交易号幂等检查（事务内兜底并发）
	if p.TransactionID != nil {
		existing, err := tx.Payment.Query().Where(payment.TransactionIDEQ(*p.TransactionID)).Only(ctx)
		if err == nil {
			rollback()
			return toBizPayment(existing), false, nil
		}
		if !ent.IsNotFound(err) {
			rollback()
			return nil, false, err
		}
	}

	order, err := tx.Order.Query().Where(entorder.IDEQ(p.OrderID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, false, orderbiz.ErrOrderNotFound
		}
		return nil, false, err
	}
	if order.Status != string(orderbiz.StatusPendingPayment) {
		rollback()
		return nil, false, paybiz.ErrInvalidPaymentStatus
	}

	po, err := tx.Payment.Create().
		SetOrderID(p.OrderID).
		SetType(p.Type).
		SetNillablePrepayID(p.PrepayID).
		SetNillableTransactionID(p.TransactionID).
		SetNillableRefundID(p.RefundID).
		SetAmount(p.Amount).
		SetStatus(p.Status).
		SetNillableRawCallback(p.RawCallback).
		SetNillableNotifiedAt(p.NotifiedAt).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, false, mapPaymentConstraintError(err)
	}

	if p.Status == paybiz.StatusSuccess {
		updatedOrder, err := tx.Order.UpdateOneID(order.ID).
			Where(entorder.StatusEQ(string(orderbiz.StatusPendingPayment))).
			SetStatus(string(orderbiz.StatusPaid)).
			SetPaidAt(now).
			Save(ctx)
		if err != nil {
			rollback()
			if ent.IsNotFound(err) {
				return nil, false, paybiz.ErrInvalidPaymentStatus
			}
			return nil, false, err
		}
		_ = updatedOrder

		// 联动确认关联报名单：pending_payment → active
		items, err := tx.OrderItem.Query().
			Where(
				orderitem.OrderIDEQ(order.ID),
				orderitem.ItemTypeEQ(orderbiz.ItemTypeRegistrationFee),
			).
			All(ctx)
		if err != nil {
			rollback()
			return nil, false, err
		}
		for _, it := range items {
			if it.RefID == nil {
				continue
			}
			if _, err := tx.Registration.Update().
				Where(
					registration.IDEQ(*it.RefID),
					registration.StatusEQ(string(regbiz.StatusPendingPayment)),
				).
				SetStatus(string(regbiz.StatusActive)).
				SetConfirmedAt(now).
				SetUpdatedAt(now).
				Save(ctx); err != nil {
				rollback()
				return nil, false, err
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return toBizPayment(po), true, nil
}
