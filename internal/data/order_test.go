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
