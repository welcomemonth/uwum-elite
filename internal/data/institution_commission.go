package data

import (
	"context"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/go-kratos/aip-go/ents"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entcommission "github.com/welcomemonth/uwum-elite/internal/data/ent/institutioncommission"
	entorder "github.com/welcomemonth/uwum-elite/internal/data/ent/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
)

// toBizInstitutionCommission 将 Ent 的 PO 转换为佣金领域模型 DO。
func toBizInstitutionCommission(po *ent.InstitutionCommission) *institutionbiz.InstitutionCommission {
	if po == nil {
		return nil
	}
	return &institutionbiz.InstitutionCommission{
		ID:                 po.ID,
		InstitutionID:      po.InstitutionID,
		AttributionID:      po.AttributionID,
		EventID:            po.EventID,
		RegistrationID:     po.RegistrationID,
		OrderID:            po.OrderID,
		OrderItemID:        po.OrderItemID,
		PlayerNameSnapshot: po.PlayerNameSnapshot,
		BaseAmount:         po.BaseAmount,
		CommissionRate:     po.CommissionRate,
		CommissionAmount:   po.CommissionAmount,
		ReversedAmount:     po.ReversedAmount,
		Status:             po.Status,
		SettledAt:          po.SettledAt,
		CanceledAt:         po.CanceledAt,
		CancelReason:       po.CancelReason,
		CreatedAt:          po.CreatedAt,
		UpdatedAt:          po.UpdatedAt,
	}
}

// commissionRepo 实现 institutionbiz.CommissionRepo。
type commissionRepo struct {
	data *Data
}

// NewCommissionRepo 创建返点佣金仓储，返回接口类型以保持依赖倒置。
func NewCommissionRepo(data *Data) institutionbiz.CommissionRepo {
	return &commissionRepo{data: data}
}

// FindByID 按 ID 查询佣金记录。
func (r *commissionRepo) FindByID(ctx context.Context, id uuid.UUID) (*institutionbiz.InstitutionCommission, error) {
	po, err := r.data.client(ctx).InstitutionCommission.Query().
		Where(entcommission.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionCommissionNotFound
		}
		return nil, err
	}
	return toBizInstitutionCommission(po), nil
}

// FindByOrderItemID 按订单明细 ID 查询佣金记录。
func (r *commissionRepo) FindByOrderItemID(ctx context.Context, orderItemID uuid.UUID) (*institutionbiz.InstitutionCommission, error) {
	po, err := r.data.client(ctx).InstitutionCommission.Query().
		Where(entcommission.OrderItemIDEQ(orderItemID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, institutionbiz.ErrInstitutionCommissionNotFound
		}
		return nil, err
	}
	return toBizInstitutionCommission(po), nil
}

// ListCommissions 按 ListOption 查询佣金列表。
func (r *commissionRepo) ListCommissions(ctx context.Context, opts ...biz.ListOption) ([]*institutionbiz.InstitutionCommission, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	query := r.data.client(ctx).InstitutionCommission.Query().
		Where(ents.ApplyFilter(o.Filter)).
		Offset(o.Offset)
	if o.Limit >= 0 {
		query = query.Limit(o.Limit)
	}
	pos, err := query.
		Order(ents.ApplyOrderBy(o.OrderBy)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.InstitutionCommission, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionCommission(po))
	}
	return out, nil
}

// CreateCommission 写入佣金；按 order_item_id 幂等，重复时返回已有记录且 created=false。
func (r *commissionRepo) CreateCommission(ctx context.Context, in *institutionbiz.InstitutionCommission) (*institutionbiz.InstitutionCommission, bool, error) {
	client := r.data.client(ctx)
	if existing, err := client.InstitutionCommission.Query().
		Where(entcommission.OrderItemIDEQ(in.OrderItemID)).Only(ctx); err == nil {
		return toBizInstitutionCommission(existing), false, nil
	} else if !ent.IsNotFound(err) {
		return nil, false, err
	}
	status := in.Status
	if status == "" {
		status = institutionbiz.CommissionStatusPending
	}
	create := client.InstitutionCommission.Create().
		SetInstitutionID(in.InstitutionID).
		SetAttributionID(in.AttributionID).
		SetEventID(in.EventID).
		SetNillableRegistrationID(in.RegistrationID).
		SetOrderID(in.OrderID).
		SetOrderItemID(in.OrderItemID).
		SetNillablePlayerNameSnapshot(in.PlayerNameSnapshot).
		SetBaseAmount(in.BaseAmount).
		SetCommissionRate(in.CommissionRate).
		SetCommissionAmount(in.CommissionAmount).
		SetReversedAmount(in.ReversedAmount).
		SetStatus(status).
		SetNillableSettledAt(in.SettledAt).
		SetNillableCanceledAt(in.CanceledAt).
		SetNillableCancelReason(in.CancelReason)
	po, err := create.Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) {
			if existing, findErr := client.InstitutionCommission.Query().
				Where(entcommission.OrderItemIDEQ(in.OrderItemID)).Only(ctx); findErr == nil {
				return toBizInstitutionCommission(existing), false, nil
			}
		}
		return nil, false, err
	}
	return toBizInstitutionCommission(po), true, nil
}

// LoadOrderForAccrual 读取订单与明细，并从报名费明细解析赛事/选手/报名单上下文。
func (r *commissionRepo) LoadOrderForAccrual(ctx context.Context, orderID uuid.UUID) (*institutionbiz.CommissionOrder, error) {
	client := r.data.client(ctx)
	orderPO, err := client.Order.Query().Where(entorder.IDEQ(orderID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, orderbiz.ErrOrderNotFound
		}
		return nil, err
	}
	itemPOs, err := client.OrderItem.Query().
		Where(orderitem.OrderIDEQ(orderID)).
		Order(orderitem.ByCreatedAt(sql.OrderAsc()), orderitem.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	return r.buildCommissionOrder(ctx, orderPO, itemPOs)
}

// buildCommissionOrder 将订单 PO 与明细 PO 解析为计佣聚合。
func (r *commissionRepo) buildCommissionOrder(
	ctx context.Context,
	orderPO *ent.Order,
	itemPOs []*ent.OrderItem,
) (*institutionbiz.CommissionOrder, error) {
	client := r.data.client(ctx)
	var regID, eventID, playerID uuid.UUID
	var playerName string
	for _, it := range itemPOs {
		if it.ItemType != orderbiz.ItemTypeRegistrationFee || it.RefID == nil {
			continue
		}
		regPO, err := client.Registration.Query().Where(registration.IDEQ(*it.RefID)).Only(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		regID = regPO.ID
		eventID = regPO.EventID
		playerID = regPO.PlayerID
		if playerPO, err := client.Player.Get(ctx, regPO.PlayerID); err == nil {
			playerName = playerPO.Name
		}
		break
	}
	out := &institutionbiz.CommissionOrder{
		OrderID: orderPO.ID,
		Status:  orderPO.Status,
		Items:   make([]*institutionbiz.CommissionOrderItem, 0, len(itemPOs)),
	}
	for _, it := range itemPOs {
		item := &institutionbiz.CommissionOrderItem{
			OrderItemID: it.ID,
			OrderID:     orderPO.ID,
			ItemType:    it.ItemType,
			Amount:      it.Amount,
		}
		if regID != uuid.Nil && eventID != uuid.Nil && playerID != uuid.Nil {
			item.EventID = eventID
			item.PlayerID = playerID
			item.PlayerName = playerName
			rid := regID
			item.RegistrationID = &rid
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// FindBackfillableItems 查询某赛事×选手已支付订单中可解析的订单明细（含增值服务明细）。
func (r *commissionRepo) FindBackfillableItems(ctx context.Context, eventID, playerID uuid.UUID) ([]*institutionbiz.CommissionOrderItem, error) {
	client := r.data.client(ctx)
	regs, err := client.Registration.Query().
		Where(registration.EventIDEQ(eventID), registration.PlayerIDEQ(playerID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	if len(regs) == 0 {
		return []*institutionbiz.CommissionOrderItem{}, nil
	}
	regIDs := make([]uuid.UUID, 0, len(regs))
	for _, reg := range regs {
		regIDs = append(regIDs, reg.ID)
	}
	feeItems, err := client.OrderItem.Query().
		Where(
			orderitem.ItemTypeEQ(orderbiz.ItemTypeRegistrationFee),
			orderitem.RefIDIn(regIDs...),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	orderIDSet := make(map[uuid.UUID]struct{}, len(feeItems))
	orderIDs := make([]uuid.UUID, 0, len(feeItems))
	for _, it := range feeItems {
		if _, ok := orderIDSet[it.OrderID]; ok {
			continue
		}
		orderIDSet[it.OrderID] = struct{}{}
		orderIDs = append(orderIDs, it.OrderID)
	}
	if len(orderIDs) == 0 {
		return []*institutionbiz.CommissionOrderItem{}, nil
	}
	orders, err := client.Order.Query().
		Where(
			entorder.IDIn(orderIDs...),
			entorder.StatusEQ(string(orderbiz.StatusPaid)),
		).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*institutionbiz.CommissionOrderItem, 0)
	for _, orderPO := range orders {
		itemPOs, err := client.OrderItem.Query().
			Where(orderitem.OrderIDEQ(orderPO.ID)).
			Order(orderitem.ByCreatedAt(sql.OrderAsc()), orderitem.ByID(sql.OrderAsc())).
			All(ctx)
		if err != nil {
			return nil, err
		}
		agg, err := r.buildCommissionOrder(ctx, orderPO, itemPOs)
		if err != nil {
			return nil, err
		}
		for _, item := range agg.Items {
			if item.EventID == eventID && item.PlayerID == playerID && item.EventID != uuid.Nil {
				out = append(out, item)
			}
		}
	}
	return out, nil
}

// CancelCommission 将 pending 佣金条件更新为 canceled 并记录取消原因/时间。
// 已取消时幂等返回已有记录且 transitioned=false；其他非 pending 状态返回不可取消错误。
func (r *commissionRepo) CancelCommission(
	ctx context.Context,
	id uuid.UUID,
	reason *string,
	now time.Time,
) (*institutionbiz.InstitutionCommission, bool, error) {
	upd := r.data.client(ctx).InstitutionCommission.Update().
		Where(
			entcommission.IDEQ(id),
			entcommission.StatusEQ(institutionbiz.CommissionStatusPending),
		).
		SetStatus(institutionbiz.CommissionStatusCanceled).
		SetCanceledAt(now).
		SetUpdatedAt(now)
	if reason != nil {
		upd.SetCancelReason(*reason)
	}
	n, err := upd.Save(ctx)
	if err != nil {
		return nil, false, err
	}
	if n == 0 {
		existing, findErr := r.FindByID(ctx, id)
		if findErr != nil {
			return nil, false, findErr
		}
		if existing.Status == institutionbiz.CommissionStatusCanceled {
			return existing, false, nil
		}
		return nil, false, institutionbiz.ErrInstitutionCommissionNotCancelable
	}
	updated, err := r.FindByID(ctx, id)
	if err != nil {
		return nil, false, err
	}
	return updated, true, nil
}

// RunInTx 在数据库事务中执行 fn；ctx 已处于事务时直接复用当前事务。
func (r *commissionRepo) RunInTx(ctx context.Context, fn func(ctx context.Context) error) error {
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
