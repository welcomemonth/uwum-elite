package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
)

// newTestRegistrationRow 直接写入一条待支付报名单，返回其 ID。
func newTestRegistrationRow(t *testing.T, d *Data, eventID, groupID, playerID uuid.UUID) uuid.UUID {
	t.Helper()
	po, err := d.db.Registration.Create().
		SetEventID(eventID).
		SetGroupID(groupID).
		SetPlayerID(playerID).
		SetLevel(eventbiz.LevelU11).
		SetDanceType(eventbiz.DanceTypeClassical).
		SetStatus("pending_payment").
		SetSource("manual").
		SetSubmittedAt(time.Now().UTC()).
		Save(context.Background())
	if err != nil {
		t.Fatalf("创建测试报名单失败: %v", err)
	}
	return po.ID
}

func TestPaymentRepo_RecordSuccessSettlesOrderAndRegistration(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	orderRepo := NewOrderRepo(d)
	payRepo := NewPaymentRepo(d)

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)
	playerID := newTestPlayer(t, d, "no60001")
	regID := newTestRegistrationRow(t, d, eventID, groupID, playerID)

	order, err := orderRepo.CreateOrder(ctx, baseOrder("20270101093000000601",
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regID, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
	))
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	txID := "4200000001"
	raw := `{"trade_state":"SUCCESS"}`
	settled, created, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID:       order.ID,
		Type:          paybiz.TypePay,
		TransactionID: &txID,
		Amount:        98000,
		Status:        paybiz.StatusSuccess,
		RawCallback:   &raw,
		NotifiedAt:    &now,
	}, now)
	if err != nil {
		t.Fatalf("支付入账失败: %v", err)
	}
	if !created || settled.ID == uuid.Nil || settled.Status != paybiz.StatusSuccess {
		t.Fatalf("入账结果异常: created=%v payment=%+v", created, settled)
	}
	if settled.RawCallback == nil || *settled.RawCallback != raw || settled.NotifiedAt == nil {
		t.Fatalf("回调信息未落库: %+v", settled)
	}

	// 订单置为已支付
	paidOrder, err := orderRepo.FindByID(ctx, order.ID)
	if err != nil || paidOrder.Status != orderbiz.StatusPaid || paidOrder.PaidAt == nil {
		t.Fatalf("订单应置为已支付: %+v err=%v", paidOrder, err)
	}
	// 关联报名单由待支付置为已报名
	regPO, err := d.db.Registration.Get(ctx, regID)
	if err != nil || regPO.Status != "active" || regPO.ConfirmedAt == nil {
		t.Fatalf("报名单应置为 active: %+v err=%v", regPO, err)
	}

	// 同一交易号重复入账幂等：返回已有流水、不重复写
	again, created, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: order.ID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusSuccess,
	}, now)
	if err != nil || created || again.ID != settled.ID {
		t.Fatalf("重复交易号应幂等: again=%+v created=%v err=%v", again, created, err)
	}
	count, err := d.db.Payment.Query().Count(ctx)
	if err != nil || count != 1 {
		t.Fatalf("流水数量应为 1，实际=%d err=%v", count, err)
	}
}

func TestPaymentRepo_FailedThenSuccess(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	orderRepo := NewOrderRepo(d)
	payRepo := NewPaymentRepo(d)
	ref := uuid.New()
	order, err := orderRepo.CreateOrder(ctx, baseOrder("20270101093000000602",
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeAddOn, RefID: &ref, NameSnapshot: "赛事摄影", UnitPrice: 500, Quantity: 1, Amount: 500},
	))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	txFail := "4200000002"
	failed, created, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: order.ID, Type: paybiz.TypePay, TransactionID: &txFail,
		Amount: 500, Status: paybiz.StatusFailed, NotifiedAt: &now,
	}, now)
	if err != nil || !created || failed.Status != paybiz.StatusFailed {
		t.Fatalf("失败流水入账异常: %+v created=%v err=%v", failed, created, err)
	}
	// 失败支付不改变订单状态
	stillPending, err := orderRepo.FindByID(ctx, order.ID)
	if err != nil || stillPending.Status != orderbiz.StatusPendingPayment {
		t.Fatalf("失败支付后订单应保持 pending_payment: %+v err=%v", stillPending, err)
	}

	// 后续成功支付可正常结算
	txOK := "4200000003"
	ok, created, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: order.ID, Type: paybiz.TypePay, TransactionID: &txOK,
		Amount: 500, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now)
	if err != nil || !created || ok.Status != paybiz.StatusSuccess {
		t.Fatalf("后续成功支付异常: %+v created=%v err=%v", ok, created, err)
	}
	paid, err := orderRepo.FindByID(ctx, order.ID)
	if err != nil || paid.Status != orderbiz.StatusPaid {
		t.Fatalf("订单应置为已支付: %+v err=%v", paid, err)
	}

	// 已支付订单的新交易号回调应被拒绝
	txLate := "4200000004"
	_, _, err = payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: order.ID, Type: paybiz.TypePay, TransactionID: &txLate,
		Amount: 500, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now)
	if err != paybiz.ErrInvalidPaymentStatus {
		t.Fatalf("已支付订单新交易号应返回 ErrInvalidPaymentStatus，实际=%v", err)
	}
}

func TestPaymentRepo_QueryAndErrors(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	orderRepo := NewOrderRepo(d)
	payRepo := NewPaymentRepo(d)
	now := time.Now().UTC()

	for i, no := range []string{"20270101093000000611", "20270101093000000612", "20270101093000000613"} {
		ref := uuid.New()
		order, err := orderRepo.CreateOrder(ctx, baseOrder(no,
			&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeAddOn, RefID: &ref, NameSnapshot: "增值", UnitPrice: 100, Quantity: 1, Amount: 100},
		))
		if err != nil {
			t.Fatal(err)
		}
		txID := "42000000" + string(rune('1'+i))
		if _, _, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
			OrderID: order.ID, Type: paybiz.TypePay, TransactionID: &txID,
			Amount: 100, Status: paybiz.StatusFailed, NotifiedAt: &now,
		}, now); err != nil {
			t.Fatal(err)
		}
	}

	list, err := payRepo.ListPayments(ctx, biz.ListLimit(2))
	if err != nil || len(list) != 2 {
		t.Fatalf("分页异常: len=%d err=%v", len(list), err)
	}
	all, err := payRepo.ListPayments(ctx, biz.ListLimit(10))
	if err != nil || len(all) != 3 {
		t.Fatalf("列表异常: len=%d err=%v", len(all), err)
	}
	if _, err := payRepo.FindByID(ctx, uuid.New()); err != paybiz.ErrPaymentNotFound {
		t.Fatalf("不存在应返回 ErrPaymentNotFound，实际=%v", err)
	}
	if _, err := payRepo.FindByTransactionID(ctx, "missing"); err != paybiz.ErrPaymentNotFound {
		t.Fatalf("交易号不存在应返回 ErrPaymentNotFound，实际=%v", err)
	}

	// 不存在的订单
	if _, _, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: uuid.New(), Type: paybiz.TypePay, TransactionID: strPtrData("tx-missing"),
		Amount: 100, Status: paybiz.StatusFailed,
	}, now); err != orderbiz.ErrOrderNotFound {
		t.Fatalf("订单不存在应返回 ErrOrderNotFound，实际=%v", err)
	}
}

func strPtrData(s string) *string { return &s }

func TestPaymentRepo_RecordClosedPaymentCancelsOrderAndReleasesQuota(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	orderRepo := NewOrderRepo(d)
	payRepo := NewPaymentRepo(d)

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	playerID := newTestPlayer(t, d, "no60010")
	regID := newTestRegistrationRow(t, d, eventID, groupID, playerID)
	if _, err := d.db.EventGroup.UpdateOneID(groupID).SetTaken(1).Save(ctx); err != nil {
		t.Fatal(err)
	}
	order, err := orderRepo.CreateOrder(ctx, baseOrder("20270101093000000620",
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regID, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
	))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	txID := "4200000620"
	raw := `{"trade_state":"CLOSED"}`
	payment, created, err := payRepo.RecordClosedPayment(ctx, &paybiz.Payment{
		OrderID: order.ID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusClosed, RawCallback: &raw, NotifiedAt: &now,
	}, now)
	if err != nil || !created {
		t.Fatalf("关闭回调流水入账失败: created=%v err=%v", created, err)
	}
	if payment.Status != paybiz.StatusClosed || payment.RawCallback == nil || *payment.RawCallback != raw ||
		payment.NotifiedAt == nil {
		t.Fatalf("关闭流水字段异常: %+v", payment)
	}
	canceled, err := orderRepo.FindByID(ctx, order.ID)
	if err != nil || canceled.Status != orderbiz.StatusCanceled || canceled.CanceledAt == nil ||
		canceled.CancelReason == nil || *canceled.CancelReason != orderbiz.CancelReasonPayFailed {
		t.Fatalf("订单应取消并记录 pay_failed: %+v err=%v", canceled, err)
	}
	regPO, err := d.db.Registration.Get(ctx, regID)
	if err != nil || regPO.Status != "canceled" || regPO.CanceledAt == nil {
		t.Fatalf("报名单应同步取消并留痕: %+v err=%v", regPO, err)
	}
	group, err := d.db.EventGroup.Get(ctx, groupID)
	if err != nil || group.Taken != 0 {
		t.Fatalf("名额应释放为 0: %+v err=%v", group, err)
	}
	// 同一交易号重复回调幂等：不重复写流水/不重复释放名额
	again, created, err := payRepo.RecordClosedPayment(ctx, &paybiz.Payment{
		OrderID: order.ID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusClosed,
	}, now)
	if err != nil || created || again.ID != payment.ID {
		t.Fatalf("重复关闭回调应幂等: again=%+v created=%v err=%v", again, created, err)
	}
	group, _ = d.db.EventGroup.Get(ctx, groupID)
	if group.Taken != 0 {
		t.Fatalf("重复关闭回调不得重复释放名额: taken=%d", group.Taken)
	}
	// 已支付订单不接受关闭回调
	paidOrder, err := orderRepo.CreateOrder(ctx, baseOrder("20270101093000000621"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orderRepo.PayOrder(ctx, paidOrder.ID, now); err != nil {
		t.Fatal(err)
	}
	lateTx := "4200000621"
	if _, _, err := payRepo.RecordClosedPayment(ctx, &paybiz.Payment{
		OrderID: paidOrder.ID, Type: paybiz.TypePay, TransactionID: &lateTx,
		Amount: 98000, Status: paybiz.StatusClosed,
	}, now); err != paybiz.ErrInvalidPaymentStatus {
		t.Fatalf("已支付订单关闭回调应返回 ErrInvalidPaymentStatus，实际=%v", err)
	}
	// 已取消订单（先前由其他流程取消）可留档关闭流水，但不再改变状态
	canceledOrder, err := orderRepo.CreateOrder(ctx, baseOrder("20270101093000000622"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := orderRepo.CancelOrderWithRegistrations(ctx, canceledOrder.ID, nil, now); err != nil {
		t.Fatal(err)
	}
	archiveTx := "4200000622"
	archived, created, err := payRepo.RecordClosedPayment(ctx, &paybiz.Payment{
		OrderID: canceledOrder.ID, Type: paybiz.TypePay, TransactionID: &archiveTx,
		Amount: 98000, Status: paybiz.StatusClosed,
	}, now)
	if err != nil || !created || archived.Status != paybiz.StatusClosed {
		t.Fatalf("已取消订单关闭流水留档异常: archived=%+v created=%v err=%v", archived, created, err)
	}
}
