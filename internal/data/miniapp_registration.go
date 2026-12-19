package data

import (
	"context"
	"fmt"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/eventgroup"
	entorder "github.com/welcomemonth/uwum-elite/internal/data/ent/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	entplayer "github.com/welcomemonth/uwum-elite/internal/data/ent/player"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/predicate"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	entwaitlist "github.com/welcomemonth/uwum-elite/internal/data/ent/waitlist"
)

// miniappRegistrationCheckoutRepo 实现 miniappbiz.RegistrationCheckoutRepo，
// 在单个 ent 事务内完成选手匹配/建档、重复校验、原子占名额、报名单、订单与明细写入及候补转换。
type miniappRegistrationCheckoutRepo struct {
	data *Data
}

// NewMiniappRegistrationCheckoutRepo 创建小程序报名下单事务仓储。
func NewMiniappRegistrationCheckoutRepo(data *Data) miniappbiz.RegistrationCheckoutRepo {
	return &miniappRegistrationCheckoutRepo{data: data}
}

// miniappOrderItemDO 将订单明细 PO 转为领域模型。
func miniappOrderItemDO(po *ent.OrderItem) *orderbiz.OrderItem {
	return &orderbiz.OrderItem{
		ID: po.ID, OrderID: po.OrderID, ItemType: po.ItemType, RefID: po.RefID,
		NameSnapshot: po.NameSnapshot, UnitPrice: po.UnitPrice, Quantity: po.Quantity,
		Amount: po.Amount, CreatedAt: po.CreatedAt,
	}
}

// miniappOrderItemDOList 批量转换订单明细 PO。
func miniappOrderItemDOList(pos []*ent.OrderItem) []*orderbiz.OrderItem {
	items := make([]*orderbiz.OrderItem, 0, len(pos))
	for _, po := range pos {
		items = append(items, miniappOrderItemDO(po))
	}
	return items
}

// loadCheckoutSnapshot 按订单加载报名单、选手与明细，组装事务结果快照。
// 同时适用于 ent Client 与 Tx（二者对应查询客户端类型一致）。
func loadCheckoutSnapshot(
	ctx context.Context,
	orderClient *ent.OrderClient,
	itemClient *ent.OrderItemClient,
	regClient *ent.RegistrationClient,
	playerClient *ent.PlayerClient,
	orderPO *ent.Order,
) (*miniappbiz.RegistrationCheckoutSnapshot, error) {
	items, err := itemClient.Query().
		Where(orderitem.OrderIDEQ(orderPO.ID)).
		Order(orderitem.ByCreatedAt(sql.OrderAsc()), orderitem.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	orderDO := toBizOrder(orderPO, items)
	snap := &miniappbiz.RegistrationCheckoutSnapshot{
		Order:   orderDO,
		Created: false,
	}
	// 报名费明细的 ref_id 指向报名单
	var regID *uuid.UUID
	for _, it := range items {
		if it.ItemType == orderbiz.ItemTypeRegistrationFee && it.RefID != nil {
			id := *it.RefID
			regID = &id
			break
		}
	}
	if regID == nil {
		return nil, fmt.Errorf("订单 %s 缺少报名费明细", orderPO.OrderNo)
	}
	regPO, err := regClient.Query().Where(registration.IDEQ(*regID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, regbiz.ErrRegistrationNotFound
		}
		return nil, err
	}
	snap.Registration = toBizRegistration(regPO)
	playerPO, err := playerClient.Query().Where(entplayer.IDEQ(regPO.PlayerID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, playerbiz.ErrPlayerNotFound
		}
		return nil, err
	}
	snap.Player = toBizPlayer(playerPO)
	return snap, nil
}

// FindByRequest 按用户与 request_id 查询已有订单及关联报名单/选手。
// 订单已结束（非 pending_payment）返回 ErrRegistrationRequestConflict。
func (r *miniappRegistrationCheckoutRepo) FindByRequest(ctx context.Context, userID uuid.UUID, requestID string) (*miniappbiz.RegistrationCheckoutSnapshot, error) {
	orderPO, err := r.data.db.Order.Query().
		Where(entorder.UserIDEQ(userID), entorder.RequestIDEQ(requestID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, orderbiz.ErrOrderNotFound
		}
		return nil, err
	}
	if orderPO.Status != string(orderbiz.StatusPendingPayment) {
		return nil, miniappbiz.ErrRegistrationRequestConflict
	}
	return loadCheckoutSnapshot(ctx, r.data.db.Order, r.data.db.OrderItem,
		r.data.db.Registration, r.data.db.Player, orderPO)
}

// CreateCheckout 在单个事务内完成报名下单：
//  1. 按 request_id 幂等检查（已有待支付订单直接返回，已结束返回冲突）；
//  2. 校验组别归属/启用/名额；
//  3. 按证件号哈希匹配已有选手，否则按规则建档（player_no 冲突重试）；
//  4. 校验进行中报名唯一性（组别、级别）；
//  5. 原子条件 UPDATE 占用名额（taken < quota 且 enabled=true）；
//  6. 写入 registration(pending_payment)、orders(pending_payment) 与 order_items 快照；
//  7. 转换匹配的候补记录（回填 converted_registration_id 并置 converted）。
//
// 任一步失败整体回滚，名额、选手、报名单、订单与候补状态均不残留。
func (r *miniappRegistrationCheckoutRepo) CreateCheckout(ctx context.Context, in *miniappbiz.RegistrationCheckoutData) (*miniappbiz.RegistrationCheckoutSnapshot, error) {
	// SQLite 并发写事务可能返回 SQLITE_BUSY（锁升级竞争），整体重试事务；
	// 每次失败均已回滚，重试不会产生部分写入。非 SQLite 驱动不会命中此分支。
	var lastErr error
	for attempt := 0; attempt < 8; attempt++ {
		snap, err := r.createCheckoutOnce(ctx, in)
		if err == nil {
			return snap, nil
		}
		if !isSQLiteBusyError(err) {
			return nil, err
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 15 * time.Millisecond):
		}
	}
	return nil, lastErr
}

// isSQLiteBusyError 判断是否 SQLite 写锁竞争错误。
func isSQLiteBusyError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "SQLITE_BUSY") ||
		strings.Contains(msg, "database is locked") ||
		strings.Contains(msg, "database table is locked")
}

// createCheckoutOnce 执行单次报名下单事务。
func (r *miniappRegistrationCheckoutRepo) createCheckoutOnce(ctx context.Context, in *miniappbiz.RegistrationCheckoutData) (*miniappbiz.RegistrationCheckoutSnapshot, error) {
	if in == nil || in.Player == nil || in.Registration == nil || in.Order == nil || in.RegistrationFee == nil {
		return nil, fmt.Errorf("报名下单事务输入不完整")
	}
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	regDO := in.Registration
	orderDO := in.Order
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	// 1. 幂等检查：同用户同 request_id 已存在
	if orderDO.UserID != nil && orderDO.RequestID != nil {
		existingPO, err := tx.Order.Query().
			Where(entorder.UserIDEQ(*orderDO.UserID), entorder.RequestIDEQ(*orderDO.RequestID)).
			Only(ctx)
		if err == nil {
			snap, lerr := loadCheckoutSnapshot(ctx, tx.Order, tx.OrderItem, tx.Registration, tx.Player, existingPO)
			if lerr != nil {
				return nil, lerr
			}
			if existingPO.Status != string(orderbiz.StatusPendingPayment) {
				return nil, miniappbiz.ErrRegistrationRequestConflict
			}
			return snap, nil
		}
		if !ent.IsNotFound(err) {
			return nil, err
		}
	}

	// 2. 组别归属/启用/名额校验
	group, err := tx.EventGroup.Query().Where(eventgroup.IDEQ(regDO.GroupID)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, eventbiz.ErrEventGroupNotFound
		}
		return nil, err
	}
	if group.EventID != regDO.EventID {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	if !group.Enabled {
		return nil, eventbiz.ErrEventGroupDisabled
	}

	// 3. 选手匹配/建档（同一事务）
	playerPO, err := r.resolveOrCreatePlayerTx(ctx, tx, in.Player)
	if err != nil {
		return nil, err
	}

	inFlight := []string{string(regbiz.StatusPendingPayment), string(regbiz.StatusActive)}
	// 4. 重复报名校验：同报名单元、同级别
	groupDup, err := tx.Registration.Query().
		Where(
			registration.EventIDEQ(regDO.EventID),
			registration.PlayerIDEQ(playerPO.ID),
			registration.GroupIDEQ(regDO.GroupID),
			registration.StatusIn(inFlight...),
		).
		Exist(ctx)
	if err != nil {
		return nil, err
	}
	if groupDup {
		return nil, regbiz.ErrRegistrationGroupConflict
	}
	levelDup, err := tx.Registration.Query().
		Where(
			registration.EventIDEQ(regDO.EventID),
			registration.PlayerIDEQ(playerPO.ID),
			registration.LevelEQ(regDO.Level),
			registration.StatusIn(inFlight...),
		).
		Exist(ctx)
	if err != nil {
		return nil, err
	}
	if levelDup {
		return nil, regbiz.ErrRegistrationLevelConflict
	}
	// 重复校验优先于名额已满提示，便于前端展示准确原因
	if group.Taken >= group.Quota {
		return nil, eventbiz.ErrEventGroupFull
	}

	// 5. 原子条件占用名额：UPDATE event_groups SET taken = taken + 1
	//    WHERE id = ? AND enabled = true AND taken < quota
	affected, err := tx.EventGroup.Update().
		Where(
			eventgroup.IDEQ(group.ID),
			eventgroup.EnabledEQ(true),
			takenLessThanQuota(),
		).
		AddTaken(1).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, eventbiz.ErrEventGroupFull
	}

	// 6. 写入报名单
	submittedAt := regDO.SubmittedAt
	if submittedAt.IsZero() {
		submittedAt = now
	}
	status := regDO.Status
	if status == "" {
		status = regbiz.StatusPendingPayment
	}
	source := regDO.Source
	if source == "" {
		source = regbiz.SourceMiniapp
	}
	regPO, err := tx.Registration.Create().
		SetEventID(regDO.EventID).
		SetGroupID(regDO.GroupID).
		SetPlayerID(playerPO.ID).
		SetNillableUserID(regDO.UserID).
		SetLevel(regDO.Level).
		SetDanceType(regDO.DanceType).
		SetNillableContactPhone(regDO.ContactPhone).
		SetStatus(string(status)).
		SetSource(source).
		SetNillableCreatedByAdminID(regDO.CreatedByAdminID).
		SetSubmittedAt(submittedAt).
		Save(ctx)
	if err != nil {
		return nil, mapRegistrationConstraintError(err)
	}

	// 写入订单（request_id 唯一约束兜底并发重复提交）
	orderStatus := orderDO.Status
	if orderStatus == "" {
		orderStatus = orderbiz.StatusPendingPayment
	}
	orderSource := orderDO.Source
	if orderSource == "" {
		orderSource = orderbiz.SourceMiniapp
	}
	orderPO, err := tx.Order.Create().
		SetOrderNo(orderDO.OrderNo).
		SetNillableUserID(orderDO.UserID).
		SetSource(orderSource).
		SetStatus(string(orderStatus)).
		SetAmount(orderDO.Amount).
		SetNillableRequestID(orderDO.RequestID).
		SetNillablePrepayID(orderDO.PrepayID).
		SetNillableExpireAt(orderDO.ExpireAt).
		SetNillablePaidAt(orderDO.PaidAt).
		SetNillableCanceledAt(orderDO.CanceledAt).
		SetNillableCancelReason(orderDO.CancelReason).
		SetNillableCreatedByAdminID(orderDO.CreatedByAdminID).
		Save(ctx)
	if err != nil {
		if ent.IsConstraintError(err) && strings.Contains(err.Error(), "request_id") {
			// 并发重复提交：回滚后按幂等语义查询已存在订单
			_ = tx.Rollback()
			committed = true // 已显式回滚，避免 defer 重复回滚
			if orderDO.UserID != nil && orderDO.RequestID != nil {
				return r.FindByRequest(ctx, *orderDO.UserID, *orderDO.RequestID)
			}
		}
		return nil, mapOrderConstraintError(err)
	}

	// 写入订单明细：报名费（ref_id=报名单）+ 增值服务快照（ref_id=增值服务目录）
	itemPOs := make([]*ent.OrderItem, 0, 1+len(in.AddOnItems))
	fee := in.RegistrationFee
	feePO, err := tx.OrderItem.Create().
		SetOrderID(orderPO.ID).
		SetItemType(fee.ItemType).
		SetRefID(regPO.ID).
		SetNameSnapshot(fee.NameSnapshot).
		SetUnitPrice(fee.UnitPrice).
		SetQuantity(fee.Quantity).
		SetAmount(fee.Amount).
		Save(ctx)
	if err != nil {
		return nil, mapOrderConstraintError(err)
	}
	itemPOs = append(itemPOs, feePO)
	for _, it := range in.AddOnItems {
		if it == nil {
			continue
		}
		quantity := it.Quantity
		if quantity <= 0 {
			quantity = 1
		}
		ipo, err := tx.OrderItem.Create().
			SetOrderID(orderPO.ID).
			SetItemType(it.ItemType).
			SetNillableRefID(it.RefID).
			SetNameSnapshot(it.NameSnapshot).
			SetUnitPrice(it.UnitPrice).
			SetQuantity(quantity).
			SetAmount(it.Amount).
			Save(ctx)
		if err != nil {
			return nil, mapOrderConstraintError(err)
		}
		itemPOs = append(itemPOs, ipo)
	}

	// 7. 候补转报名关联：同赛事同组别、匹配该选手（或同用户的无选手候补）的最早等待/已通知记录
	snap := &miniappbiz.RegistrationCheckoutSnapshot{
		Registration: toBizRegistration(regPO),
		Order:        toBizOrder(orderPO, itemPOs),
		Player:       toBizPlayer(playerPO),
		Created:      true,
	}
	waitPreds := []predicate.Waitlist{
		entwaitlist.EventIDEQ(regDO.EventID),
		entwaitlist.GroupIDEQ(regDO.GroupID),
		entwaitlist.StatusIn(string(waitbiz.StatusWaiting), string(waitbiz.StatusNotified)),
	}
	waitPreds = append(waitPreds, entwaitlist.Or(
		entwaitlist.PlayerIDEQ(playerPO.ID),
		entwaitlist.And(
			entwaitlist.PlayerIDIsNil(),
			entwaitlist.UserIDEQ(func() uuid.UUID {
				if regDO.UserID != nil {
					return *regDO.UserID
				}
				return uuid.Nil
			}()),
		),
	))
	wlPO, err := tx.Waitlist.Query().
		Where(waitPreds...).
		Order(entwaitlist.ByPositionNo(sql.OrderAsc()), entwaitlist.ByID(sql.OrderAsc())).
		First(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if err == nil {
		update := tx.Waitlist.UpdateOneID(wlPO.ID).
			SetStatus(string(waitbiz.StatusConverted)).
			SetConvertedRegistrationID(regPO.ID).
			SetHandledAt(now)
		if wlPO.PlayerID == nil {
			update.SetPlayerID(playerPO.ID)
		}
		if _, err := update.Save(ctx); err != nil {
			return nil, mapWaitlistConstraintError(err)
		}
		waitlistID := wlPO.ID
		snap.ConvertedWaitlistID = &waitlistID
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	committed = true
	return snap, nil
}

// resolveOrCreatePlayerTx 在事务内按证件号哈希匹配已有选手；不存在时按规则建档。
// 已合并档案会沿 merged_into 指向目标档案。
func (r *miniappRegistrationCheckoutRepo) resolveOrCreatePlayerTx(ctx context.Context, tx *ent.Tx, candidate *playerbiz.Player) (*ent.Player, error) {
	if candidate.IDCardHash != nil && strings.TrimSpace(*candidate.IDCardHash) != "" {
		po, err := tx.Player.Query().
			Where(entplayer.IDCardHashEQ(*candidate.IDCardHash)).
			Only(ctx)
		if err == nil {
			// 跟随已合并档案指向（最多 5 层，防止异常环）
			for i := 0; i < 5 && po.MergedInto != nil; i++ {
				target, terr := tx.Player.Query().Where(entplayer.IDEQ(*po.MergedInto)).Only(ctx)
				if terr != nil {
					if ent.IsNotFound(terr) {
						break
					}
					return nil, terr
				}
				po = target
			}
			return po, nil
		}
		if !ent.IsNotFound(err) {
			return nil, err
		}
	}

	idType := candidate.IDType
	if idType == "" {
		idType = playerbiz.IDTypeIDCard
	}
	const maxPlayerNoAttempts = 5
	for i := 0; i < maxPlayerNoAttempts; i++ {
		no, err := playerbiz.GeneratePlayerNo()
		if err != nil {
			return nil, err
		}
		po, err := tx.Player.Create().
			SetPlayerNo(no).
			SetName(candidate.Name).
			SetNillableIDCardHash(candidate.IDCardHash).
			SetIDType(idType).
			SetNillableGender(candidate.Gender).
			SetNillableBirthDate(candidate.BirthDate).
			SetNillableNationality(candidate.Nationality).
			SetNillableAvatarPath(candidate.AvatarPath).
			Save(ctx)
		if err == nil {
			return po, nil
		}
		if ent.IsConstraintError(err) {
			msg := err.Error()
			if strings.Contains(msg, "player_no") {
				continue
			}
			if strings.Contains(msg, "id_card_hash") {
				// 并发建档同一证件号：返回已存在档案（若当前事务内可查到）
				if existing, qerr := tx.Player.Query().Where(entplayer.IDCardHashEQ(*candidate.IDCardHash)).Only(ctx); qerr == nil {
					return existing, nil
				}
				return nil, playerbiz.ErrPlayerIDCardExists
			}
		}
		return nil, mapPlayerConstraintError(err)
	}
	return nil, playerbiz.ErrPlayerNoConflict
}
