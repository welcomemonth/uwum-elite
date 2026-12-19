package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
)

func baseOrder(no string, items ...*orderbiz.OrderItem) *orderbiz.Order {
	if len(items) == 0 {
		ref := uuid.New()
		items = []*orderbiz.OrderItem{
			{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &ref, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
		}
	}
	total := int64(0)
	for _, it := range items {
		if it.Amount == 0 {
			it.Amount = it.UnitPrice * int64(it.Quantity)
		}
		total += it.Amount
	}
	return &orderbiz.Order{
		OrderNo: no,
		Source:  orderbiz.SourceManual,
		Status:  orderbiz.StatusPendingPayment,
		Amount:  total,
		Items:   items,
	}
}

func TestOrderRepo_CreateAndLoad(t *testing.T) {
	d := newTestData(t)
	repo := NewOrderRepo(d)
	ctx := context.Background()
	userID := uuid.New()
	adminID := uuid.New()
	ref1, ref2 := uuid.New(), uuid.New()
	o := baseOrder("20270101093000000001",
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeAddOn, RefID: &ref1, NameSnapshot: "赛事摄影", UnitPrice: 29900, Quantity: 2, Amount: 59800},
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &ref2, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
	)
	o.UserID = &userID
	o.CreatedByAdminID = &adminID
	created, err := repo.CreateOrder(ctx, o)
	if err != nil {
		t.Fatalf("创建订单失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Amount != 157800 || len(created.Items) != 2 {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if created.Items[0].OrderID != created.ID || created.Items[0].ID == uuid.Nil || created.Items[0].CreatedAt.IsZero() {
		t.Fatalf("明细落库异常: %+v", created.Items[0])
	}

	got, err := repo.FindByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("查询订单失败: %v", err)
	}
	if got.OrderNo != "20270101093000000001" || len(got.Items) != 2 || got.UserID == nil || *got.UserID != userID {
		t.Fatalf("查询结果异常: %+v", got)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); err != orderbiz.ErrOrderNotFound {
		t.Fatalf("不存在应返回 ErrOrderNotFound，实际=%v", err)
	}
}

func TestOrderRepo_UniqueConstraints(t *testing.T) {
	d := newTestData(t)
	repo := NewOrderRepo(d)
	ctx := context.Background()
	userID := uuid.New()
	reqID := "req-0001"

	o1 := baseOrder("20270101093000000011")
	o1.UserID = &userID
	o1.RequestID = &reqID
	if _, err := repo.CreateOrder(ctx, o1); err != nil {
		t.Fatal(err)
	}
	// 同用户同 request_id 冲突
	o2 := baseOrder("20270101093000000012")
	o2.UserID = &userID
	o2.RequestID = &reqID
	if _, err := repo.CreateOrder(ctx, o2); err != orderbiz.ErrOrderRequestDuplicate {
		t.Fatalf("重复幂等键应返回 ErrOrderRequestDuplicate，实际=%v", err)
	}
	// 不同用户同 request_id 允许
	otherUser := uuid.New()
	o3 := baseOrder("20270101093000000013")
	o3.UserID = &otherUser
	o3.RequestID = &reqID
	if _, err := repo.CreateOrder(ctx, o3); err != nil {
		t.Fatalf("不同用户同幂等键应允许: %v", err)
	}
	// request_id 为空的多条订单允许
	for _, no := range []string{"20270101093000000014", "20270101093000000015"} {
		if _, err := repo.CreateOrder(ctx, baseOrder(no)); err != nil {
			t.Fatalf("request_id 为空应允许重复: %v", err)
		}
	}
	// order_no 唯一
	if _, err := repo.CreateOrder(ctx, baseOrder("20270101093000000011")); err != orderbiz.ErrOrderNoConflict {
		t.Fatalf("重复 order_no 应返回 ErrOrderNoConflict，实际=%v", err)
	}
	// 同订单同类型同 ref_id 冲突
	ref := uuid.New()
	dup := baseOrder("20270101093000000016",
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeAddOn, RefID: &ref, NameSnapshot: "x", UnitPrice: 100, Quantity: 1, Amount: 100},
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeAddOn, RefID: &ref, NameSnapshot: "y", UnitPrice: 100, Quantity: 1, Amount: 100},
	)
	if _, err := repo.CreateOrder(ctx, dup); err != orderbiz.ErrOrderItemDuplicate {
		t.Fatalf("重复明细 ref 应返回 ErrOrderItemDuplicate，实际=%v", err)
	}
	// 冲突事务回滚：不应残留订单
	found, err := repo.FindByUserAndRequest(ctx, userID, reqID)
	if err != nil || found.OrderNo != "20270101093000000011" {
		t.Fatalf("FindByUserAndRequest 异常: found=%+v err=%v", found, err)
	}
}

func TestOrderRepo_PayAndCancel(t *testing.T) {
	d := newTestData(t)
	repo := NewOrderRepo(d)
	ctx := context.Background()

	o1, err := repo.CreateOrder(ctx, baseOrder("20270101093000000021"))
	if err != nil {
		t.Fatal(err)
	}
	paid, err := repo.PayOrder(ctx, o1.ID, time.Now().UTC())
	if err != nil || paid.Status != orderbiz.StatusPaid || paid.PaidAt == nil {
		t.Fatalf("支付失败: paid=%+v err=%v", paid, err)
	}
	if _, err := repo.PayOrder(ctx, o1.ID, time.Now().UTC()); err != orderbiz.ErrInvalidOrderStatus {
		t.Fatalf("重复支付应返回 ErrInvalidOrderStatus，实际=%v", err)
	}
	if _, err := repo.CancelOrder(ctx, o1.ID, nil, time.Now().UTC()); err != orderbiz.ErrInvalidOrderStatus {
		t.Fatalf("已支付订单取消应返回 ErrInvalidOrderStatus，实际=%v", err)
	}

	o2, err := repo.CreateOrder(ctx, baseOrder("20270101093000000022"))
	if err != nil {
		t.Fatal(err)
	}
	reason := orderbiz.CancelReasonUserCancel
	canceled, err := repo.CancelOrder(ctx, o2.ID, &reason, time.Now().UTC())
	if err != nil || canceled.Status != orderbiz.StatusCanceled || canceled.CanceledAt == nil ||
		canceled.CancelReason == nil || *canceled.CancelReason != reason {
		t.Fatalf("取消失败: canceled=%+v err=%v", canceled, err)
	}
	// 重复取消幂等
	again, err := repo.CancelOrder(ctx, o2.ID, nil, time.Now().UTC())
	if err != nil || again.Status != orderbiz.StatusCanceled || again.CancelReason == nil || *again.CancelReason != reason {
		t.Fatalf("重复取消应幂等并保留原因: again=%+v err=%v", again, err)
	}
	if _, err := repo.PayOrder(ctx, o2.ID, time.Now().UTC()); err != orderbiz.ErrInvalidOrderStatus {
		t.Fatalf("已取消订单支付应返回 ErrInvalidOrderStatus，实际=%v", err)
	}
	if _, err := repo.PayOrder(ctx, uuid.New(), time.Now().UTC()); err != orderbiz.ErrOrderNotFound {
		t.Fatalf("支付不存在订单应返回 ErrOrderNotFound，实际=%v", err)
	}
	if _, err := repo.CancelOrder(ctx, uuid.New(), nil, time.Now().UTC()); err != orderbiz.ErrOrderNotFound {
		t.Fatalf("取消不存在订单应返回 ErrOrderNotFound，实际=%v", err)
	}
}

func TestOrderRepo_ListPagination(t *testing.T) {
	d := newTestData(t)
	repo := NewOrderRepo(d)
	ctx := context.Background()
	for _, no := range []string{"20270101093000000031", "20270101093000000032", "20270101093000000033"} {
		if _, err := repo.CreateOrder(ctx, baseOrder(no)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := repo.ListOrders(ctx, biz.ListLimit(2))
	if err != nil || len(list) != 2 {
		t.Fatalf("分页异常: len=%d err=%v", len(list), err)
	}
	for _, o := range list {
		if len(o.Items) != 1 {
			t.Fatalf("列表应带明细: %+v", o)
		}
	}
	all, err := repo.ListOrders(ctx, biz.ListLimit(10))
	if err != nil || len(all) != 3 {
		t.Fatalf("列表异常: len=%d err=%v", len(all), err)
	}
}

func TestOrderRepo_CancelOrderWithRegistrationsReleasesQuota(t *testing.T) {
	d := newTestData(t)
	repo := NewOrderRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, "registering")
	groupID := newTestRegistrationGroup(t, d, eventID, "U11", "classical", 5)
	playerID := newTestPlayer(t, d, "no70001")
	regID := newTestRegistrationRow(t, d, eventID, groupID, playerID)
	if _, err := d.db.EventGroup.UpdateOneID(groupID).SetTaken(1).Save(ctx); err != nil {
		t.Fatal(err)
	}
	order, err := repo.CreateOrder(ctx, baseOrder("20270101093000000091",
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regID, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeAddOn, NameSnapshot: "摄影", UnitPrice: 1000, Quantity: 1, Amount: 1000},
	))
	if err != nil {
		t.Fatal(err)
	}
	reason := orderbiz.CancelReasonSystem
	now := time.Now().UTC()
	canceled, regs, err := repo.CancelOrderWithRegistrations(ctx, order.ID, &reason, now)
	if err != nil {
		t.Fatalf("取消订单失败: %v", err)
	}
	if canceled.Status != orderbiz.StatusCanceled || canceled.CanceledAt == nil ||
		canceled.CancelReason == nil || *canceled.CancelReason != orderbiz.CancelReasonSystem {
		t.Fatalf("订单取消结果异常: %+v", canceled)
	}
	if len(regs) != 1 || regs[0] != regID {
		t.Fatalf("应返回被取消的报名单 ID: %v", regs)
	}
	regPO, err := d.db.Registration.Get(ctx, regID)
	if err != nil || regPO.Status != "canceled" || regPO.CanceledAt == nil {
		t.Fatalf("报名单应同步取消: %+v err=%v", regPO, err)
	}
	group, err := d.db.EventGroup.Get(ctx, groupID)
	if err != nil || group.Taken != 0 {
		t.Fatalf("名额应释放为 0: %+v err=%v", group, err)
	}
	// 幂等重放：不重复释放名额，返回空报名列表
	again, regs2, err := repo.CancelOrderWithRegistrations(ctx, order.ID, nil, time.Now().UTC())
	if err != nil || again.Status != orderbiz.StatusCanceled || len(regs2) != 0 {
		t.Fatalf("重复取消应幂等: order=%+v regs=%v err=%v", again, regs2, err)
	}
	group, _ = d.db.EventGroup.Get(ctx, groupID)
	if group.Taken != 0 {
		t.Fatalf("重复取消不得重复释放名额: taken=%d", group.Taken)
	}
	// 已支付订单不可取消
	paidOrder, err := repo.CreateOrder(ctx, baseOrder("20270101093000000092"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PayOrder(ctx, paidOrder.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.CancelOrderWithRegistrations(ctx, paidOrder.ID, &reason, now); err != orderbiz.ErrInvalidOrderStatus {
		t.Fatalf("已支付订单取消应返回 ErrInvalidOrderStatus，实际=%v", err)
	}
	if _, _, err := repo.CancelOrderWithRegistrations(ctx, uuid.New(), &reason, now); err != orderbiz.ErrOrderNotFound {
		t.Fatalf("不存在订单应返回 ErrOrderNotFound，实际=%v", err)
	}
}

func TestOrderRepo_RefreshPrepayID(t *testing.T) {
	d := newTestData(t)
	repo := NewOrderRepo(d)
	ctx := context.Background()
	order, err := repo.CreateOrder(ctx, baseOrder("20270101093000000093"))
	if err != nil {
		t.Fatal(err)
	}
	if _, saved, err := repo.SetPrepayID(ctx, order.ID, "wx-old"); err != nil || !saved {
		t.Fatalf("写入旧 prepay_id 失败: saved=%v err=%v", saved, err)
	}
	stored, saved, err := repo.RefreshPrepayID(ctx, order.ID, "wx-old", "wx-new")
	if err != nil || !saved || stored != "wx-new" {
		t.Fatalf("刷新 prepay_id 失败: stored=%s saved=%v err=%v", stored, saved, err)
	}
	loaded, _ := repo.FindByID(ctx, order.ID)
	if loaded.PrepayID == nil || *loaded.PrepayID != "wx-new" {
		t.Fatalf("新 prepay_id 未落库: %+v", loaded.PrepayID)
	}
	// expectedOld 不匹配：返回当前值且 saved=false
	stored, saved, err = repo.RefreshPrepayID(ctx, order.ID, "wx-old", "wx-newer")
	if err != nil || saved || stored != "wx-new" {
		t.Fatalf("并发替换应以已有值为准: stored=%s saved=%v err=%v", stored, saved, err)
	}
	if _, _, err := repo.RefreshPrepayID(ctx, order.ID, "", "x"); err != orderbiz.ErrInvalidOrderStatus {
		t.Fatalf("空 expectedOld 应返回 ErrInvalidOrderStatus，实际=%v", err)
	}
	if _, _, err := repo.RefreshPrepayID(ctx, order.ID, "wx-new", ""); err != orderbiz.ErrInvalidOrderStatus {
		t.Fatalf("空 prepayID 应返回 ErrInvalidOrderStatus，实际=%v", err)
	}
	if _, _, err := repo.RefreshPrepayID(ctx, uuid.New(), "wx-new", "x"); err != orderbiz.ErrOrderNotFound {
		t.Fatalf("不存在订单应返回 ErrOrderNotFound，实际=%v", err)
	}
	if _, err := repo.PayOrder(ctx, order.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.RefreshPrepayID(ctx, order.ID, "wx-new", "wx-x"); err != orderbiz.ErrInvalidOrderStatus {
		t.Fatalf("已支付订单不可刷新 prepay_id，实际=%v", err)
	}
}

func TestOrderRepo_ListExpiredPendingOrders(t *testing.T) {
	d := newTestData(t)
	repo := NewOrderRepo(d)
	ctx := context.Background()
	now := time.Now().UTC()
	past := now.Add(-time.Minute)
	future := now.Add(15 * time.Minute)

	// 1. expire_at 已过期 -> 命中
	expired := baseOrder("20270101093000002001")
	expired.ExpireAt = &past
	oExpired, err := repo.CreateOrder(ctx, expired)
	if err != nil {
		t.Fatal(err)
	}
	// 2. expire_at 未过期 -> 不命中
	unexpired := baseOrder("20270101093000002002")
	unexpired.ExpireAt = &future
	if _, err := repo.CreateOrder(ctx, unexpired); err != nil {
		t.Fatal(err)
	}
	// 3. expire_at 为空且 created_at 超过默认有效期 -> 命中
	fallback := baseOrder("20270101093000002003")
	fallback.ExpireAt = nil
	oFallback, err := repo.CreateOrder(ctx, fallback)
	if err != nil {
		t.Fatal(err)
	}
	oldCreated := now.Add(-time.Duration(orderbiz.DefaultOrderExpireMinutes+1) * time.Minute)
	if _, err := d.db.ExecContext(ctx, `update orders set expire_at = NULL, created_at = ? where id = ?`, oldCreated, oFallback.ID); err != nil {
		t.Fatal(err)
	}
	// 4. expire_at 为空且 created_at 较新 -> 不命中
	recent := baseOrder("20270101093000002004")
	recent.ExpireAt = nil
	oRecent, err := repo.CreateOrder(ctx, recent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.ExecContext(ctx, `update orders set expire_at = NULL, created_at = ? where id = ?`, now, oRecent.ID); err != nil {
		t.Fatal(err)
	}
	// 5. 已取消/已支付的过期订单 -> 不命中
	canceled := baseOrder("20270101093000002005")
	canceled.ExpireAt = &past
	oCanceled, err := repo.CreateOrder(ctx, canceled)
	if err != nil {
		t.Fatal(err)
	}
	reason := orderbiz.CancelReasonSystem
	if _, _, err := repo.CancelOrderWithRegistrations(ctx, oCanceled.ID, &reason, now); err != nil {
		t.Fatal(err)
	}
	paid := baseOrder("20270101093000002006")
	paid.ExpireAt = &past
	oPaid, err := repo.CreateOrder(ctx, paid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PayOrder(ctx, oPaid.ID, now); err != nil {
		t.Fatal(err)
	}

	list, err := repo.ListExpiredPendingOrders(ctx, now, 10)
	if err != nil {
		t.Fatalf("查询过期订单失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应返回 2 条过期待支付订单，实际=%d: %+v", len(list), list)
	}
	got := map[uuid.UUID]bool{}
	for _, o := range list {
		got[o.ID] = true
		if len(o.Items) != 1 {
			t.Fatalf("过期订单应加载明细: %+v", o)
		}
	}
	if !got[oExpired.ID] || !got[oFallback.ID] {
		t.Fatalf("过期订单集合异常: %v", got)
	}
	// limit 生效
	limited, err := repo.ListExpiredPendingOrders(ctx, now, 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("limit 应生效: len=%d err=%v", len(limited), err)
	}
	// 时间早于过期时间时不返回
	before, err := repo.ListExpiredPendingOrders(ctx, now.Add(-2*time.Hour), 10)
	if err != nil || len(before) != 0 {
		t.Fatalf("未到期不应返回: len=%d err=%v", len(before), err)
	}
}
