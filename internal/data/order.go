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
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/eventgroup"
	entorder "github.com/welcomemonth/uwum-elite/internal/data/ent/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	entpayment "github.com/welcomemonth/uwum-elite/internal/data/ent/payment"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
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

// ListExpiredPendingOrders 查询已超过有效期的待支付订单（expire_at <= now；
// expire_at 为空时按 created_at + DefaultOrderExpireMinutes 兜底），按创建时间升序返回。
func (r *orderRepo) ListExpiredPendingOrders(ctx context.Context, now time.Time, limit int) ([]*orderbiz.Order, error) {
	if limit <= 0 {
		limit = 100
	}
	fallbackBefore := now.Add(-time.Duration(orderbiz.DefaultOrderExpireMinutes) * time.Minute)
	pos, err := r.data.db.Order.Query().
		Where(
			entorder.StatusEQ(string(orderbiz.StatusPendingPayment)),
			entorder.Or(
				entorder.And(entorder.ExpireAtNotNil(), entorder.ExpireAtLTE(now)),
				entorder.And(entorder.ExpireAtIsNil(), entorder.CreatedAtLTE(fallbackBefore)),
			),
		).
		Order(entorder.ByCreatedAt(sql.OrderAsc()), entorder.ByID(sql.OrderAsc())).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]*orderbiz.Order, 0, len(pos))
	for _, po := range pos {
		items, err := r.data.db.OrderItem.Query().
			Where(orderitem.OrderIDEQ(po.ID)).
			Order(orderitem.ByCreatedAt(sql.OrderAsc()), orderitem.ByID(sql.OrderAsc())).
			All(ctx)
		if err != nil {
			return nil, err
		}
		list = append(list, toBizOrder(po, items))
	}
	return list, nil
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

// FindByOrderNo 按商户订单号查询订单及其明细。
func (r *orderRepo) FindByOrderNo(ctx context.Context, orderNo string) (*orderbiz.Order, error) {
	po, err := r.data.db.Order.Query().Where(entorder.OrderNoEQ(strings.TrimSpace(orderNo))).Only(ctx)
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

// SetPrepayID 条件写入 orders.prepay_id：仅 pending_payment 且 prepay_id 为空时生效。
// 已存在时返回已有 prepay_id（saved=false），不覆盖；状态不允许返回 ErrInvalidOrderStatus。
func (r *orderRepo) SetPrepayID(ctx context.Context, id uuid.UUID, prepayID string) (string, bool, error) {
	prepayID = strings.TrimSpace(prepayID)
	if prepayID == "" {
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return "", false, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.Order.Query().Where(entorder.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return "", false, orderbiz.ErrOrderNotFound
		}
		return "", false, err
	}
	if po.Status != string(orderbiz.StatusPendingPayment) {
		rollback()
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	if po.PrepayID != nil && strings.TrimSpace(*po.PrepayID) != "" {
		existing := *po.PrepayID
		rollback()
		return existing, false, nil
	}
	affected, err := tx.Order.Update().
		Where(
			entorder.IDEQ(id),
			entorder.StatusEQ(string(orderbiz.StatusPendingPayment)),
			entorder.Or(entorder.PrepayIDIsNil(), entorder.PrepayIDEQ("")),
		).
		SetPrepayID(prepayID).
		SetUpdatedAt(time.Now().UTC()).
		Save(ctx)
	if err != nil {
		rollback()
		return "", false, err
	}
	if affected == 0 {
		// 并发写入或状态变更：以最新记录为准
		current, err := tx.Order.Query().Where(entorder.IDEQ(id)).Only(ctx)
		if err != nil {
			rollback()
			if ent.IsNotFound(err) {
				return "", false, orderbiz.ErrOrderNotFound
			}
			return "", false, err
		}
		rollback()
		if current.PrepayID != nil && strings.TrimSpace(*current.PrepayID) != "" {
			return *current.PrepayID, false, nil
		}
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	if err := tx.Commit(); err != nil {
		return "", false, err
	}
	return prepayID, true, nil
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

// CancelOrderWithRegistrations 在同一事务内取消 pending_payment 订单，并取消关联的待支付报名单、释放名额。
// 已取消订单幂等返回，且不会重复释放名额。
func (r *orderRepo) CancelOrderWithRegistrations(ctx context.Context, id uuid.UUID, reason *string, now time.Time) (*orderbiz.Order, []uuid.UUID, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, nil, err
	}
	rollback := func() { _ = tx.Rollback() }
	po, itemPOs, regs, err := cancelOrderWithRegistrationsTx(ctx, tx, id, reason, now)
	if err != nil {
		rollback()
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return toBizOrder(po, itemPOs), regs, nil
}

// cancelOrderWithRegistrationsTx 在调用方事务内取消订单并取消关联待支付报名单、释放名额。
func cancelOrderWithRegistrationsTx(
	ctx context.Context,
	tx *ent.Tx,
	id uuid.UUID,
	reason *string,
	now time.Time,
) (*ent.Order, []*ent.OrderItem, []uuid.UUID, error) {
	po, err := tx.Order.Query().Where(entorder.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, nil, nil, orderbiz.ErrOrderNotFound
		}
		return nil, nil, nil, err
	}
	itemPOs, err := tx.OrderItem.Query().
		Where(orderitem.OrderIDEQ(id)).
		Order(orderitem.ByCreatedAt(sql.OrderAsc()), orderitem.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	if po.Status == string(orderbiz.StatusCanceled) {
		return po, itemPOs, []uuid.UUID{}, nil
	}
	if po.Status != string(orderbiz.StatusPendingPayment) {
		return nil, nil, nil, orderbiz.ErrInvalidOrderStatus
	}
	update := tx.Order.UpdateOneID(id).
		SetStatus(string(orderbiz.StatusCanceled)).
		SetCanceledAt(now).
		SetUpdatedAt(now)
	if reason != nil {
		update.SetCancelReason(*reason)
	} else {
		update.ClearCancelReason()
	}
	updated, err := update.Save(ctx)
	if err != nil {
		return nil, nil, nil, err
	}

	canceledRegistrationIDs := make([]uuid.UUID, 0)
	for _, it := range itemPOs {
		if it.ItemType != orderbiz.ItemTypeRegistrationFee || it.RefID == nil {
			continue
		}
		reg, err := tx.Registration.Query().
			Where(
				registration.IDEQ(*it.RefID),
				registration.StatusEQ("pending_payment"),
			).
			Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return nil, nil, nil, err
		}
		if _, err := tx.EventGroup.Update().
			Where(eventgroup.IDEQ(reg.GroupID), takenGreaterThanZero()).
			AddTaken(-1).
			SetUpdatedAt(now).
			Save(ctx); err != nil {
			return nil, nil, nil, err
		}
		if _, err := tx.Registration.UpdateOneID(reg.ID).
			SetStatus("canceled").
			SetCanceledAt(now).
			Save(ctx); err != nil {
			return nil, nil, nil, err
		}
		canceledRegistrationIDs = append(canceledRegistrationIDs, reg.ID)
	}
	return updated, itemPOs, canceledRegistrationIDs, nil
}

// RefreshPrepayID 仅当订单为 pending_payment 且 prepay_id 仍等于 expectedOld 时替换为新值。
func (r *orderRepo) RefreshPrepayID(ctx context.Context, id uuid.UUID, expectedOld, prepayID string) (string, bool, error) {
	prepayID = strings.TrimSpace(prepayID)
	expectedOld = strings.TrimSpace(expectedOld)
	if prepayID == "" || expectedOld == "" {
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return "", false, err
	}
	rollback := func() { _ = tx.Rollback() }

	po, err := tx.Order.Query().Where(entorder.IDEQ(id)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return "", false, orderbiz.ErrOrderNotFound
		}
		return "", false, err
	}
	if po.Status != string(orderbiz.StatusPendingPayment) {
		rollback()
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	current := ""
	if po.PrepayID != nil {
		current = strings.TrimSpace(*po.PrepayID)
	}
	if current != expectedOld {
		rollback()
		if current != "" {
			return current, false, nil
		}
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	now := time.Now().UTC()
	affected, err := tx.Order.Update().
		Where(
			entorder.IDEQ(id),
			entorder.StatusEQ(string(orderbiz.StatusPendingPayment)),
			entorder.PrepayIDEQ(expectedOld),
		).
		SetPrepayID(prepayID).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		rollback()
		return "", false, err
	}
	if affected == 0 {
		currentPO, err := tx.Order.Query().Where(entorder.IDEQ(id)).Only(ctx)
		rollback()
		if err != nil {
			if ent.IsNotFound(err) {
				return "", false, orderbiz.ErrOrderNotFound
			}
			return "", false, err
		}
		if currentPO.PrepayID != nil && strings.TrimSpace(*currentPO.PrepayID) != "" {
			return strings.TrimSpace(*currentPO.PrepayID), false, nil
		}
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	if err := tx.Commit(); err != nil {
		return "", false, err
	}
	return prepayID, true, nil
}

// NewOrderExportRepo 创建订单导出只读仓储。
func NewOrderExportRepo(data *Data) orderbiz.OrderExportRepo {
	return &orderRepo{data: data}
}

// ListOrderExports 按列表筛选/排序条件查询订单，并补全导出所需的赛事/选手/支付单号信息。
// 导出不分页：未显式传入正整数 Limit 时返回全部匹配订单。
func (r *orderRepo) ListOrderExports(ctx context.Context, opts ...biz.ListOption) ([]*orderbiz.OrderExportRow, error) {
	o := biz.ListOptions{}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.db.Order.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Order(ents.ApplyOrderBy(o.OrderBy))
	if o.Offset > 0 {
		query = query.Offset(o.Offset)
	}
	if o.Limit > 0 {
		query = query.Limit(o.Limit)
	}
	pos, err := query.All(ctx)
	if err != nil {
		return nil, err
	}

	// 聚合查询缓存：同一报名/赛事/选手避免重复查询
	regCache := make(map[uuid.UUID]*ent.Registration)
	eventNames := make(map[uuid.UUID]string)
	playerCache := make(map[uuid.UUID]*ent.Player)

	out := make([]*orderbiz.OrderExportRow, 0, len(pos))
	for _, po := range pos {
		row := &orderbiz.OrderExportRow{
			OrderNo:   po.OrderNo,
			Amount:    po.Amount,
			Status:    orderbiz.OrderStatus(po.Status),
			Source:    po.Source,
			PaidAt:    po.PaidAt,
			CreatedAt: po.CreatedAt,
		}

		// 报名费明细关联报名单，进而取得赛事、组别、舞种与选手信息
		items, err := r.loadOrderItems(ctx, po.ID)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			if it.ItemType != orderbiz.ItemTypeRegistrationFee || it.RefID == nil {
				continue
			}
			regID := *it.RefID
			reg, ok := regCache[regID]
			if !ok {
				regPO, err := r.data.db.Registration.Get(ctx, regID)
				if err != nil {
					if !ent.IsNotFound(err) {
						return nil, err
					}
				} else {
					reg = regPO
				}
				regCache[regID] = reg
			}
			if reg == nil {
				continue
			}
			row.Level = reg.Level
			row.DanceType = reg.DanceType

			eventName, ok := eventNames[reg.EventID]
			if !ok {
				eventPO, err := r.data.db.Event.Get(ctx, reg.EventID)
				if err != nil {
					if !ent.IsNotFound(err) {
						return nil, err
					}
				} else {
					eventName = eventPO.Name
				}
				eventNames[reg.EventID] = eventName
			}
			row.EventName = eventName

			player, ok := playerCache[reg.PlayerID]
			if !ok {
				playerPO, err := r.data.db.Player.Get(ctx, reg.PlayerID)
				if err != nil {
					if !ent.IsNotFound(err) {
						return nil, err
					}
				} else {
					player = playerPO
				}
				playerCache[reg.PlayerID] = player
			}
			if player != nil {
				row.PlayerNo = player.PlayerNo
				row.PlayerName = player.Name
				row.IDType = player.IDType
			}
			break
		}

		// 取最近一条成功支付流水的微信支付单号
		payPO, err := r.data.db.Payment.Query().
			Where(
				entpayment.OrderIDEQ(po.ID),
				entpayment.TypeEQ(paybiz.TypePay),
				entpayment.StatusEQ(paybiz.StatusSuccess),
				entpayment.TransactionIDNotNil(),
			).
			Order(entpayment.ByCreatedAt(sql.OrderDesc()), entpayment.ByID(sql.OrderDesc())).
			First(ctx)
		if err == nil {
			if payPO.TransactionID != nil {
				row.TransactionID = *payPO.TransactionID
			}
		} else if !ent.IsNotFound(err) {
			return nil, err
		}

		out = append(out, row)
	}
	return out, nil
}
