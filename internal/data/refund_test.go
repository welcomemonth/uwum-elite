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
	refundbiz "github.com/welcomemonth/uwum-elite/internal/biz/refund"
	"go.einride.tech/aip/filtering"
)

// setupPaidRegistrationOrder 创建一条已支付订单及其 active 报名单，并占用组别名额。
func setupPaidRegistrationOrder(t *testing.T, d *Data, eventID, groupID uuid.UUID, playerNo, orderNo, txID string) (uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	playerID := newTestPlayer(t, d, playerNo)
	regID := newTestRegistrationRow(t, d, eventID, groupID, playerID)
	// 占用 1 个名额，模拟报名创建时的占位
	g, err := d.db.EventGroup.Get(ctx, groupID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.EventGroup.UpdateOneID(groupID).SetTaken(g.Taken + 1).Save(ctx); err != nil {
		t.Fatal(err)
	}
	order, err := NewOrderRepo(d).CreateOrder(ctx, baseOrder(orderNo,
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regID, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
	))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, _, err := NewPaymentRepo(d).RecordPayment(ctx, &paybiz.Payment{
		OrderID: order.ID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now); err != nil {
		t.Fatal(err)
	}
	return order.ID, regID
}

func baseRefundTicket(orderID uuid.UUID, no string, amount int64) *refundbiz.RefundTicket {
	adminID := uuid.New()
	applicant := "客服代录"
	return &refundbiz.RefundTicket{
		TicketNo:         no,
		OrderID:          orderID,
		Reason:           "孩子伤病需退赛",
		Applicant:        &applicant,
		Amount:           amount,
		Status:           refundbiz.StatusPending,
		CreatedByAdminID: &adminID,
	}
}

func TestRefundTicketRepo_FullRefundFlow(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	orderRepo := NewOrderRepo(d)
	payRepo := NewPaymentRepo(d)
	refundRepo := NewRefundTicketRepo(d)

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	orderID, regID := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70001", "20270101093000000701", "42000000701")

	created, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderID, "TK20270101093000000001", 98000))
	if err != nil {
		t.Fatalf("创建退款工单失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Status != refundbiz.StatusPending {
		t.Fatalf("创建结果异常: %+v", created)
	}
	// ticket_no 唯一约束
	if _, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderID, "TK20270101093000000001", 98000)); err != refundbiz.ErrRefundTicketNoConflict {
		t.Fatalf("重复 ticket_no 应返回 ErrRefundTicketNoConflict，实际=%v", err)
	}

	// 同意退款：金额调整为 49000，工单 approved，订单 refunding
	adminID := uuid.New()
	now := time.Now().UTC()
	approved, err := refundRepo.ApproveRefund(ctx, created.ID, 49000, adminID, now)
	if err != nil {
		t.Fatalf("同意退款失败: %v", err)
	}
	if approved.Status != refundbiz.StatusApproved || approved.Amount != 49000 ||
		approved.HandlerID == nil || *approved.HandlerID != adminID || approved.HandledAt == nil {
		t.Fatalf("同意退款结果异常: %+v", approved)
	}
	order, err := orderRepo.FindByID(ctx, orderID)
	if err != nil || order.Status != orderbiz.StatusRefunding {
		t.Fatalf("订单应进入 refunding: %+v err=%v", order, err)
	}

	// 退款成功：工单 refunded、订单 refunded、报名 withdrawn、名额释放、写入退款流水
	done, err := refundRepo.CompleteRefund(ctx, created.ID, "5000000001", now)
	if err != nil {
		t.Fatalf("完成退款失败: %v", err)
	}
	if done.Status != refundbiz.StatusRefunded {
		t.Fatalf("工单应为 refunded，实际=%s", done.Status)
	}
	order, err = orderRepo.FindByID(ctx, orderID)
	if err != nil || order.Status != orderbiz.StatusRefunded {
		t.Fatalf("订单应为 refunded: %+v err=%v", order, err)
	}
	regPO, err := d.db.Registration.Get(ctx, regID)
	if err != nil || regPO.Status != "withdrawn" || regPO.WithdrawnAt == nil {
		t.Fatalf("报名单应为 withdrawn: %+v err=%v", regPO, err)
	}
	group, err := d.db.EventGroup.Get(ctx, groupID)
	if err != nil || group.Taken != 0 {
		t.Fatalf("名额应释放为 0，实际=%d err=%v", group.Taken, err)
	}
	// 退款流水
	pays, err := payRepo.ListPayments(ctx, biz.ListLimit(10))
	if err != nil {
		t.Fatal(err)
	}
	foundRefund := false
	for _, p := range pays {
		if p.Type == paybiz.TypeRefund {
			foundRefund = true
			if p.RefundID == nil || *p.RefundID != "5000000001" || p.Amount != 49000 || p.Status != paybiz.StatusSuccess {
				t.Fatalf("退款流水内容异常: %+v", p)
			}
		}
	}
	if !foundRefund {
		t.Fatal("应生成 type=refund 的支付流水")
	}
}

func TestRefundTicketRepo_RejectAndFailRetry(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	orderRepo := NewOrderRepo(d)
	refundRepo := NewRefundTicketRepo(d)
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU13, eventbiz.DanceTypeClassical, 5)

	// 驳回流程：工单 rejected，订单保持 paid，报名单保持 active
	order2, reg2 := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70011", "20270101093000000711", "42000000711")
	t2, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(order2, "TK20270101093000000011", 98000))
	if err != nil {
		t.Fatal(err)
	}
	adminID := uuid.New()
	now := time.Now().UTC()
	rejected, err := refundRepo.RejectRefund(ctx, t2.ID, "已过退费期", adminID, now)
	if err != nil || rejected.Status != refundbiz.StatusRejected || rejected.RejectReason == nil ||
		*rejected.RejectReason != "已过退费期" || rejected.HandlerID == nil || rejected.HandledAt == nil {
		t.Fatalf("驳回结果异常: %+v err=%v", rejected, err)
	}
	o2, _ := orderRepo.FindByID(ctx, order2)
	if o2.Status != orderbiz.StatusPaid {
		t.Fatalf("驳回后订单应保持 paid，实际=%s", o2.Status)
	}
	if regPO, _ := d.db.Registration.Get(ctx, reg2); regPO.Status != "active" {
		t.Fatalf("驳回后报名单应保持 active，实际=%s", regPO.Status)
	}

	// 失败重试流程：approve -> refund_failed（订单回 paid）-> approve -> complete
	order3, reg3 := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70012", "20270101093000000712", "42000000712")
	t3, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(order3, "TK20270101093000000012", 98000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.ApproveRefund(ctx, t3.ID, 98000, adminID, now); err != nil {
		t.Fatal(err)
	}
	failReason := "微信退款失败"
	failed, err := refundRepo.FailRefund(ctx, t3.ID, &failReason, now)
	if err != nil || failed.Status != refundbiz.StatusRefundFailed {
		t.Fatalf("退款失败结果异常: %+v err=%v", failed, err)
	}
	o3, _ := orderRepo.FindByID(ctx, order3)
	if o3.Status != orderbiz.StatusPaid {
		t.Fatalf("退款失败后订单应回退 paid，实际=%s", o3.Status)
	}
	if _, err := refundRepo.ApproveRefund(ctx, t3.ID, 98000, adminID, now); err != nil {
		t.Fatalf("refund_failed 重试同意失败: %v", err)
	}
	if _, err := refundRepo.CompleteRefund(ctx, t3.ID, "5000000003", now); err != nil {
		t.Fatalf("完成退款失败: %v", err)
	}
	if regPO, _ := d.db.Registration.Get(ctx, reg3); regPO.Status != "withdrawn" || regPO.WithdrawnAt == nil {
		t.Fatalf("报名单应 withdrawn: %+v", regPO)
	}
	// 组别名额：两条 active 报名（reg2/reg3），reg3 退赛后剩 1
	group, err := d.db.EventGroup.Get(ctx, groupID)
	if err != nil || group.Taken != 1 {
		t.Fatalf("名额应为 1，实际=%d err=%v", group.Taken, err)
	}

	// 重复 refund_id 冲突 → 事务整体回滚
	order4, reg4 := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70013", "20270101093000000713", "42000000713")
	t4, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(order4, "TK20270101093000000013", 98000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.ApproveRefund(ctx, t4.ID, 98000, adminID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.CompleteRefund(ctx, t4.ID, "5000000003", now); err != paybiz.ErrPaymentTransactionDuplicate {
		t.Fatalf("重复 refund_id 应返回 ErrPaymentTransactionDuplicate，实际=%v", err)
	}
	gotT4, _ := refundRepo.FindByID(ctx, t4.ID)
	if gotT4.Status != refundbiz.StatusApproved {
		t.Fatalf("冲突后工单状态应回滚为 approved，实际=%s", gotT4.Status)
	}
	o4, _ := orderRepo.FindByID(ctx, order4)
	if o4.Status != orderbiz.StatusRefunding {
		t.Fatalf("冲突后订单状态应回滚为 refunding，实际=%s", o4.Status)
	}
	if regPO, _ := d.db.Registration.Get(ctx, reg4); regPO.Status != "active" {
		t.Fatalf("冲突后报名单应保持 active，实际=%s", regPO.Status)
	}

	// 列表分页与不存在
	list, err := refundRepo.ListRefundTickets(ctx, biz.ListLimit(2))
	if err != nil || len(list) != 2 {
		t.Fatalf("分页异常: len=%d err=%v", len(list), err)
	}
	if _, err := refundRepo.FindByID(ctx, uuid.New()); err != refundbiz.ErrRefundTicketNotFound {
		t.Fatalf("不存在应返回 ErrRefundTicketNotFound，实际=%v", err)
	}
}

var _ = biz.ListLimit

// 验证按 created_by_admin_id 过滤（客服仅查看自己登记的退款工单）在 AIP filter 下工作正常。
func TestRefundTicketRepo_ListFilterByCreatedByAdminID(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	refundRepo := NewRefundTicketRepo(d)
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU15, eventbiz.DanceTypeClassical, 5)

	orderA, _ := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70021", "20270101093000000721", "42000000721")
	orderB, _ := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70022", "20270101093000000722", "42000000722")
	adminA, adminB := uuid.New(), uuid.New()

	tA := baseRefundTicket(orderA, "TK20270101093000000021", 98000)
	tA.CreatedByAdminID = &adminA
	createdA, err := refundRepo.CreateRefundTicket(ctx, tA)
	if err != nil {
		t.Fatal(err)
	}
	tB := baseRefundTicket(orderB, "TK20270101093000000022", 98000)
	tB.CreatedByAdminID = &adminB
	if _, err := refundRepo.CreateRefundTicket(ctx, tB); err != nil {
		t.Fatal(err)
	}

	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("created_by_admin_id", filtering.TypeString),
	)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := filtering.ParseFilterString(`created_by_admin_id = "`+adminA.String()+`"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	list, err := refundRepo.ListRefundTickets(ctx, biz.ListFilter(filter))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != createdA.ID {
		t.Fatalf("按登记人过滤应只返回 1 条，实际=%+v", list)
	}
}
