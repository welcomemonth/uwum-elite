package data

import (
	"context"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entorder "github.com/welcomemonth/uwum-elite/internal/data/ent/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
)

// toBizOrder 将 Ent 的订单 PO 与明细转换为领域模型 DO。
func toBizOrder(po *ent.Order, itemPOs []*ent.OrderItem) *orderbiz.Order {
	items := make([]*orderbiz.OrderItem, 0, len(itemPOs))
	for _, ip := range itemPOs {
		items = append(items, &orderbiz.OrderItem{
			ID:           ip.ID,
			OrderID:      ip.OrderID,
			ItemType:     ip.ItemType,
			RefID:        ip.RefID,
			NameSnapshot: ip.NameSnapshot,
			UnitPrice:    ip.UnitPrice,
			Quantity:     ip.Quantity,
			Amount:       ip.Amount,
			CreatedAt:    ip.CreatedAt,
		})
	}
	return &orderbiz.Order{
		ID:               po.ID,
		OrderNo:          po.OrderNo,
		UserID:           po.UserID,
		Source:           po.Source,
		Status:           orderbiz.OrderStatus(po.Status),
		Amount:           po.Amount,
		RequestID:        po.RequestID,
		PrepayID:         po.PrepayID,
		ExpireAt:         po.ExpireAt,
		PaidAt:           po.PaidAt,
		CanceledAt:       po.CanceledAt,
		CancelReason:     po.CancelReason,
		CreatedByAdminID: po.CreatedByAdminID,
		Items:            items,
		CreatedAt:        po.CreatedAt,
		UpdatedAt:        po.UpdatedAt,
	}
}

// mapOrderConstraintError 将唯一约束冲突映射为领域错误。
func mapOrderConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "request_id"):
		return orderbiz.ErrOrderRequestDuplicate
	case strings.Contains(msg, "order_no"):
		return orderbiz.ErrOrderNoConflict
	case strings.Contains(msg, "ref_id") || strings.Contains(msg, "item_type"):
		return orderbiz.ErrOrderItemDuplicate
	default:
		return err
	}
}

// orderRepo 实现 orderbiz.OrderRepo。
type orderRepo struct {
	data *Data
}

// NewOrderRepo 创建订单仓储，返回接口类型以保持依赖倒置。
func NewOrderRepo(data *Data) orderbiz.OrderRepo {
	return &orderRepo{data: data}
}

// loadOrderItems 查询订单明细，按创建时间、ID 升序。
func (r *orderRepo) loadOrderItems(ctx context.Context, orderID uuid.UUID) ([]*ent.OrderItem, error) {
	return r.data.db.OrderItem.Query().
		Where(orderitem.OrderIDEQ(orderID)).
		Order(orderitem.ByCreatedAt(sql.OrderAsc()), orderitem.ByID(sql.OrderAsc())).
		All(ctx)
}

// FindByID 按主键查询订单及其明细。
func (r *orderRepo) FindByID(ctx context.Context, id uuid.UUID) (*orderbiz.Order, error) {
	po, err := r.data.db.Order.Query().Where(entorder.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, orderbiz.ErrOrderNotFound
		}
		return nil, err
	}
	items, err := r.loadOrderItems(ctx, id)
	if err != nil {
		return nil, err
	}
	return toBizOrder(po, items), nil
}

// FindByUserAndRequest 按用户与幂等键查询订单。
func (r *orderRepo) FindByUserAndRequest(ctx context.Context, userID uuid.UUID, requestID string) (*orderbiz.Order, error) {
	po, err := r.data.db.Order.Query().
		Where(entorder.UserIDEQ(userID), entorder.RequestIDEQ(requestID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, orderbiz.ErrOrderNotFound
		}
		return nil, err
	}
	items, err := r.loadOrderItems(ctx, po.ID)
	if err != nil {
		return nil, err
	}
	return toBizOrder(po, items), nil
}

// ListOrders 按 biz 层传入的 ListOption 查询订单列表（含明细）。
func (r *orderRepo) ListOrders(ctx context.Context, opts ...biz.ListOption) ([]*orderbiz.Order, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	pos, err := r.data.db.Order.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy)).
		Offset(o.Offset).
		Limit(o.Limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*orderbiz.Order, 0, len(pos))
	for _, po := range pos {
		items, err := r.loadOrderItems(ctx, po.ID)
		if err != nil {
			return nil, err
		}
		list = append(list, toBizOrder(po, items))
	}
	return list, nil
}

// CreateOrder 在同一事务内写入订单与全部明细，任一步失败整体回滚。
func (r *orderRepo) CreateOrder(ctx context.Context, o *orderbiz.Order) (*orderbiz.Order, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	create := tx.Order.Create().
		SetOrderNo(o.OrderNo).
		SetNillableUserID(o.UserID).
		SetSource(o.Source).
		SetStatus(string(o.Status)).
		SetAmount(o.Amount).
		SetNillableRequestID(o.RequestID).
		SetNillablePrepayID(o.PrepayID).
		SetNillableExpireAt(o.ExpireAt).
		SetNillablePaidAt(o.PaidAt).
		SetNillableCanceledAt(o.CanceledAt).
		SetNillableCancelReason(o.CancelReason).
		SetNillableCreatedByAdminID(o.CreatedByAdminID)
	po, err := create.Save(ctx)
	if err != nil {
		rollback()
		return nil, mapOrderConstraintError(err)
	}

	itemPOs := make([]*ent.OrderItem, 0, len(o.Items))
	for _, it := range o.Items {
		ipo, err := tx.OrderItem.Create().
			SetOrderID(po.ID).
			SetItemType(it.ItemType).
			SetNillableRefID(it.RefID).
			SetNameSnapshot(it.NameSnapshot).
			SetUnitPrice(it.UnitPrice).
			SetQuantity(it.Quantity).
			SetAmount(it.Amount).
			Save(ctx)
		if err != nil {
			rollback()
			return nil, mapOrderConstraintError(err)
		}
		itemPOs = append(itemPOs, ipo)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizOrder(po, itemPOs), nil
}

// PayOrder 将 pending_payment 订单置为 paid 并记录支付时间。
func (r *orderRepo) PayOrder(ctx context.Context, id uuid.UUID, now time.Time) (*orderbiz.Order, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.Order.Query().Where(entorder.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, orderbiz.ErrOrderNotFound
		}
		return nil, err
	}
	if po.Status != string(orderbiz.StatusPendingPayment) {
		rollback()
		return nil, orderbiz.ErrInvalidOrderStatus
	}
	updated, err := tx.Order.UpdateOneID(id).
		SetStatus(string(orderbiz.StatusPaid)).
		SetPaidAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	items, err := tx.OrderItem.Query().
		Where(orderitem.OrderIDEQ(id)).
		Order(orderitem.ByCreatedAt(sql.OrderAsc()), orderitem.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizOrder(updated, items), nil
}

// CancelOrder 将 pending_payment 订单置为 canceled；已取消订单幂等返回。
func (r *orderRepo) CancelOrder(ctx context.Context, id uuid.UUID, reason *string, now time.Time) (*orderbiz.Order, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.Order.Query().Where(entorder.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, orderbiz.ErrOrderNotFound
		}
		return nil, err
	}
	if po.Status == string(orderbiz.StatusCanceled) {
		items, err := tx.OrderItem.Query().
			Where(orderitem.OrderIDEQ(id)).
			Order(orderitem.ByCreatedAt(sql.OrderAsc()), orderitem.ByID(sql.OrderAsc())).
			All(ctx)
		rollback()
		if err != nil {
			return nil, err
		}
		return toBizOrder(po, items), nil
	}
	if po.Status != string(orderbiz.StatusPendingPayment) {
		rollback()
		return nil, orderbiz.ErrInvalidOrderStatus
	}
	update := tx.Order.UpdateOneID(id).
		SetStatus(string(orderbiz.StatusCanceled)).
		SetCanceledAt(now)
	if reason != nil {
		update.SetCancelReason(*reason)
	} else {
		update.ClearCancelReason()
	}
	updated, err := update.Save(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	items, err := tx.OrderItem.Query().
		Where(orderitem.OrderIDEQ(id)).
		Order(orderitem.ByCreatedAt(sql.OrderAsc()), orderitem.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		rollback()
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizOrder(updated, items), nil
}
