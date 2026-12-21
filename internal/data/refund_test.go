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
	done, _, err := refundRepo.CompleteRefund(ctx, created.ID, "5000000001", nil, now)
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
	if _, _, err := refundRepo.CompleteRefund(ctx, t3.ID, "5000000003", nil, now); err != nil {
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
	if _, _, err := refundRepo.CompleteRefund(ctx, t4.ID, "5000000003", nil, now); err != refundbiz.ErrRefundIDConflict {
		t.Fatalf("重复 refund_id 应返回 ErrRefundIDConflict，实际=%v", err)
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

// 设置报名单联系电话（退款结果通知入队使用）。
func setRegistrationContactPhone(t *testing.T, d *Data, regID uuid.UUID, phone string) {
	t.Helper()
	if _, err := d.db.Registration.UpdateOneID(regID).SetContactPhone(phone).Save(context.Background()); err != nil {
		t.Fatalf("设置报名单联系电话失败: %v", err)
	}
}

func listRefundPaymentsByRefundID(t *testing.T, d *Data, refundID string) []*paybiz.Payment {
	t.Helper()
	list, err := NewPaymentRepo(d).ListPayments(context.Background(), biz.ListLimit(100))
	if err != nil {
		t.Fatalf("查询支付流水失败: %v", err)
	}
	out := make([]*paybiz.Payment, 0)
	for _, p := range list {
		if p.RefundID != nil && *p.RefundID == refundID {
			out = append(out, p)
		}
	}
	return out
}

func TestRefundTicketRepo_AttachRefundIDCompleteWithCallbackAndNotify(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	orderRepo := NewOrderRepo(d)
	refundRepo := NewRefundTicketRepo(d)
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	orderID, regID := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70101", "202701010930000070101", "42000070101")
	setRegistrationContactPhone(t, d, regID, "13800138000")

	created, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderID, "TK20270101093000000101", 49000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.FindByTicketNo(ctx, "TK20270101093000000101"); err != nil {
		t.Fatalf("FindByTicketNo 失败: %v", err)
	}
	if _, err := refundRepo.FindByTicketNo(ctx, "TK-NOT-EXIST"); err != refundbiz.ErrRefundTicketNotFound {
		t.Fatalf("不存在工单应返回 ErrRefundTicketNotFound，实际=%v", err)
	}

	// 持久化 refund_id：重复相同单号幂等，不同单号冲突
	attached, err := refundRepo.AttachRefundID(ctx, created.ID, "WX-REFUND-70101", time.Now().UTC())
	if err != nil || attached.RefundID == nil || *attached.RefundID != "WX-REFUND-70101" {
		t.Fatalf("AttachRefundID 失败: %+v err=%v", attached, err)
	}
	if again, err := refundRepo.AttachRefundID(ctx, created.ID, "WX-REFUND-70101", time.Now().UTC()); err != nil || again.RefundID == nil || *again.RefundID != "WX-REFUND-70101" {
		t.Fatalf("相同 refund_id 应幂等: %+v err=%v", again, err)
	}
	if _, err := refundRepo.AttachRefundID(ctx, created.ID, "WX-REFUND-OTHER", time.Now().UTC()); err != refundbiz.ErrRefundIDConflict {
		t.Fatalf("不同 refund_id 应返回 ErrRefundIDConflict，实际=%v", err)
	}

	now := time.Now().UTC()
	if _, err := refundRepo.ApproveRefund(ctx, created.ID, 49000, uuid.New(), now); err != nil {
		t.Fatal(err)
	}
	raw := `{"id":"EV-REFUND-70101","event_type":"REFUND.SUCCESS"}`
	done, settled, err := refundRepo.CompleteRefund(ctx, created.ID, "WX-REFUND-70101", &raw, now)
	if err != nil || !settled {
		t.Fatalf("回调完成退款失败: settled=%v err=%v", settled, err)
	}
	if done.Status != refundbiz.StatusRefunded || done.RefundID == nil || *done.RefundID != "WX-REFUND-70101" {
		t.Fatalf("退款完成后工单异常: %+v", done)
	}
	order, _ := orderRepo.FindByID(ctx, orderID)
	if order.Status != orderbiz.StatusRefunded {
		t.Fatalf("订单应为 refunded，实际=%s", order.Status)
	}
	regPO, _ := d.db.Registration.Get(ctx, regID)
	if regPO.Status != "withdrawn" {
		t.Fatalf("报名单应为 withdrawn，实际=%s", regPO.Status)
	}
	group, _ := d.db.EventGroup.Get(ctx, groupID)
	if group.Taken != 0 {
		t.Fatalf("名额应释放为 0，实际=%d", group.Taken)
	}
	pays := listRefundPaymentsByRefundID(t, d, "WX-REFUND-70101")
	if len(pays) != 1 || pays[0].Status != paybiz.StatusSuccess || pays[0].Amount != 49000 ||
		pays[0].RawCallback == nil || *pays[0].RawCallback != raw || pays[0].NotifiedAt == nil {
		t.Fatalf("退款流水异常: %+v", pays)
	}
	// 退款结果通知入队
	logs, err := d.db.MessageLog.Query().All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 {
		t.Fatalf("应入队 1 条退款结果通知，实际=%d", len(logs))
	}
	msg := logs[0]
	if msg.Scene != "refund_result" || msg.TargetType != "refund_ticket" || msg.TargetID != created.ID ||
		msg.Phone != "13800138000" || msg.Status != "pending" || msg.DedupeKey == nil ||
		*msg.DedupeKey != "refund_result:TK20270101093000000101:refunded" {
		t.Fatalf("退款结果通知字段异常: %+v", msg)
	}

	// 重复完成幂等：不重复写流水与通知
	dup, createdAgain, err := refundRepo.CompleteRefund(ctx, created.ID, "WX-REFUND-70101", &raw, now)
	if err != nil || createdAgain || dup.Status != refundbiz.StatusRefunded {
		t.Fatalf("重复完成应幂等: dup=%+v created=%v err=%v", dup, createdAgain, err)
	}
	if logs, _ := d.db.MessageLog.Query().All(ctx); len(logs) != 1 {
		t.Fatalf("重复完成不应新增通知，实际=%d", len(logs))
	}
	if pays := listRefundPaymentsByRefundID(t, d, "WX-REFUND-70101"); len(pays) != 1 {
		t.Fatalf("重复完成不应新增流水，实际=%d", len(pays))
	}
}

func TestRefundTicketRepo_FailFromNotifyThenLateSuccess(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	orderRepo := NewOrderRepo(d)
	refundRepo := NewRefundTicketRepo(d)
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU13, eventbiz.DanceTypeClassical, 5)
	orderID, regID := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70111", "202701010930000070111", "42000070111")
	setRegistrationContactPhone(t, d, regID, "13900139000")

	created, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderID, "TK20270101093000000111", 98000))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := refundRepo.ApproveRefund(ctx, created.ID, 98000, uuid.New(), now); err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.AttachRefundID(ctx, created.ID, "WX-REFUND-70111", now); err != nil {
		t.Fatal(err)
	}

	// CLOSED/ABNORMAL 回调：工单 refund_failed、订单回退 paid、流水 failed、通知入队
	rawClosed := `{"event_type":"REFUND.CLOSED"}`
	failed, changed, err := refundRepo.FailRefundFromNotify(ctx, created.ID, "WX-REFUND-70111", &rawClosed, now)
	if err != nil || !changed || failed.Status != refundbiz.StatusRefundFailed {
		t.Fatalf("FailRefundFromNotify 异常: failed=%+v changed=%v err=%v", failed, changed, err)
	}
	order, _ := orderRepo.FindByID(ctx, orderID)
	if order.Status != orderbiz.StatusPaid {
		t.Fatalf("退款失败后订单应回退 paid，实际=%s", order.Status)
	}
	pays := listRefundPaymentsByRefundID(t, d, "WX-REFUND-70111")
	if len(pays) != 1 || pays[0].Status != paybiz.StatusFailed || pays[0].RawCallback == nil || *pays[0].RawCallback != rawClosed {
		t.Fatalf("失败退款流水异常: %+v", pays)
	}
	logs, _ := d.db.MessageLog.Query().All(ctx)
	if len(logs) != 1 || logs[0].DedupeKey == nil || *logs[0].DedupeKey != "refund_result:TK20270101093000000111:refund_failed" {
		t.Fatalf("失败退款通知异常: %+v", logs)
	}
	// 重复失败回调幂等
	_, changedAgain, err := refundRepo.FailRefundFromNotify(ctx, created.ID, "WX-REFUND-70111", &rawClosed, now)
	if err != nil || changedAgain {
		t.Fatalf("重复失败回调应幂等: changed=%v err=%v", changedAgain, err)
	}
	if logs, _ := d.db.MessageLog.Query().All(ctx); len(logs) != 1 {
		t.Fatalf("重复失败回调不应新增通知，实际=%d", len(logs))
	}

	// 迟到的成功回调：以微信成功为准，升级失败流水为 success 并完成退款
	rawSuccess := `{"event_type":"REFUND.SUCCESS"}`
	done, settled, err := refundRepo.CompleteRefund(ctx, created.ID, "WX-REFUND-70111", &rawSuccess, now)
	if err != nil || !settled || done.Status != refundbiz.StatusRefunded {
		t.Fatalf("迟到成功回调完成退款失败: done=%+v settled=%v err=%v", done, settled, err)
	}
	order, _ = orderRepo.FindByID(ctx, orderID)
	if order.Status != orderbiz.StatusRefunded {
		t.Fatalf("迟到成功回调后订单应 refunded，实际=%s", order.Status)
	}
	regPO, _ := d.db.Registration.Get(ctx, regID)
	if regPO.Status != "withdrawn" {
		t.Fatalf("迟到成功回调后报名单应 withdrawn，实际=%s", regPO.Status)
	}
	pays = listRefundPaymentsByRefundID(t, d, "WX-REFUND-70111")
	if len(pays) != 1 || pays[0].Status != paybiz.StatusSuccess || pays[0].RawCallback == nil || *pays[0].RawCallback != rawSuccess {
		t.Fatalf("失败流水应升级为 success: %+v", pays)
	}
	logs, _ = d.db.MessageLog.Query().All(ctx)
	if len(logs) != 2 {
		t.Fatalf("应新增成功退款通知（共 2 条），实际=%d", len(logs))
	}
	// 成功后再收到失败回调：忽略，不回退
	_, changedAgain, err = refundRepo.FailRefundFromNotify(ctx, created.ID, "WX-REFUND-70111", &rawClosed, now)
	if err != nil || changedAgain {
		t.Fatalf("成功后退款失败通知应忽略: changed=%v err=%v", changedAgain, err)
	}
	order, _ = orderRepo.FindByID(ctx, orderID)
	if order.Status != orderbiz.StatusRefunded {
		t.Fatalf("成功后退款失败通知不应回退订单，实际=%s", order.Status)
	}
}

func TestRefundTicketRepo_RefundIDUniqueAcrossTickets(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	refundRepo := NewRefundTicketRepo(d)
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU15, eventbiz.DanceTypeClassical, 5)
	orderA, _ := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70121", "202701010930000070121", "42000070121")
	orderB, _ := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70122", "202701010930000070122", "42000070122")
	tA, _ := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderA, "TK20270101093000000121", 98000))
	tB, _ := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderB, "TK20270101093000000122", 98000))
	if _, err := refundRepo.AttachRefundID(ctx, tA.ID, "WX-REFUND-DUP", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.AttachRefundID(ctx, tB.ID, "WX-REFUND-DUP", time.Now().UTC()); err != refundbiz.ErrRefundIDConflict {
		t.Fatalf("跨工单重复 refund_id 应返回 ErrRefundIDConflict，实际=%v", err)
	}
}

func TestRefundTicketRepo_ListRefundWatchdogCandidates(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	refundRepo := NewRefundTicketRepo(d)
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	orderID, _ := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70201", "202701010930000070201", "42000070201")
	now := time.Now().UTC()
	old := now.Add(-30 * time.Minute)
	recent := now.Add(-5 * time.Minute)
	cutoff := now.Add(-10 * time.Minute)

	mk := func(no string, status refundbiz.RefundTicketStatus) *refundbiz.RefundTicket {
		t.Helper()
		tk, err := refundRepo.CreateRefundTicket(ctx, &refundbiz.RefundTicket{
			TicketNo: no, OrderID: orderID, Reason: "看门狗测试", Amount: 1000, Status: status,
		})
		if err != nil {
			t.Fatal(err)
		}
		return tk
	}
	// 1. approved 且 handled_at 早于 cutoff -> 命中
	approvedOld := mk("TK20270101093000000201", refundbiz.StatusApproved)
	if _, err := d.db.RefundTicket.UpdateOneID(approvedOld.ID).SetHandledAt(old).Save(ctx); err != nil {
		t.Fatal(err)
	}
	// 2. approved 且 handled_at 晚于 cutoff -> 不命中
	approvedRecent := mk("TK20270101093000000202", refundbiz.StatusApproved)
	if _, err := d.db.RefundTicket.UpdateOneID(approvedRecent.ID).SetHandledAt(recent).Save(ctx); err != nil {
		t.Fatal(err)
	}
	// 3. processing 且 handled_at 为空、updated_at 早于 cutoff -> 命中（兜底）
	processingOld := mk("TK20270101093000000203", refundbiz.StatusProcessing)
	if _, err := d.db.ExecContext(ctx, `update refund_tickets set handled_at = NULL, updated_at = ? where id = ?`, old, processingOld.ID); err != nil {
		t.Fatal(err)
	}
	// 4. refunded / refund_failed 即使很早也不命中
	refundedOld := mk("TK20270101093000000204", refundbiz.StatusRefunded)
	if _, err := d.db.RefundTicket.UpdateOneID(refundedOld.ID).SetHandledAt(old).Save(ctx); err != nil {
		t.Fatal(err)
	}
	failedOld := mk("TK20270101093000000205", refundbiz.StatusRefundFailed)
	if _, err := d.db.RefundTicket.UpdateOneID(failedOld.ID).SetHandledAt(old).Save(ctx); err != nil {
		t.Fatal(err)
	}

	list, err := refundRepo.ListRefundWatchdogCandidates(ctx, cutoff, 10)
	if err != nil {
		t.Fatalf("查询看门狗候选失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应返回 2 条候选工单，实际=%d: %+v", len(list), list)
	}
	got := map[uuid.UUID]bool{}
	for _, tk := range list {
		got[tk.ID] = true
	}
	if !got[approvedOld.ID] || !got[processingOld.ID] {
		t.Fatalf("候选工单集合异常: %v", got)
	}
	limited, err := refundRepo.ListRefundWatchdogCandidates(ctx, cutoff, 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("limit 应生效: len=%d err=%v", len(limited), err)
	}
}

func TestRefundTicketRepo_ListRefundCandidates(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	orderID, regID := setupPaidRegistrationOrder(t, d, eventID, groupID, "no70301", "202701010930000007301", "42000070301")

	repo := NewRefundTicketRepo(d)
	list, err := repo.ListRefundCandidates(ctx, eventID)
	if err != nil {
		t.Fatalf("查询退款候选失败: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("应返回 1 个候选，实际=%d", len(list))
	}
	c := list[0]
	if c.OrderID != orderID || c.RegistrationID != regID || c.PaidAmount != 98000 ||
		c.PlayerNo != "no70301" || c.OrderNo != "202701010930000007301" {
		t.Fatalf("候选字段异常: %+v", c)
	}

	// 存在未完结工单后不再出现在候选中
	if _, err := repo.CreateRefundTicket(ctx, baseRefundTicket(orderID, "TK20270101093000000301", 98000)); err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListRefundCandidates(ctx, eventID)
	if err != nil || len(list) != 0 {
		t.Fatalf("已有工单的订单不应再出现在候选中: len=%d err=%v", len(list), err)
	}
}
