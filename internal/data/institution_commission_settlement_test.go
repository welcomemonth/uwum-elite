package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	refundbiz "github.com/welcomemonth/uwum-elite/internal/biz/refund"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	entpayment "github.com/welcomemonth/uwum-elite/internal/data/ent/payment"
)

func setupCommissionCase(
	t *testing.T,
	d *Data,
	uc *institutionbiz.CommissionUsecase,
	eventStatus, playerNo, orderNo, txID string,
	amount int64,
) (*institutionbiz.InstitutionCommission, uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	eventID := newTestEvent(t, d, eventStatus)
	inst := newActiveTestInstitution(t, d, "结算测试机构-"+playerNo, 1000)
	orderID, _, playerID := seedRegistrationOrderForAccrual(t, d, eventID, playerNo, "选手"+playerNo, orderNo, amount)
	if _, err := NewAttributionRepo(d).CreateAttribution(ctx, &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: playerID, InstitutionID: inst.ID,
		Source: institutionbiz.SourceAdmin, Status: institutionbiz.StatusAttributionActive,
	}); err != nil {
		t.Fatalf("创建归属失败: %v", err)
	}
	now := time.Now().UTC()
	if _, created, err := NewPaymentRepo(d, uc).RecordPayment(ctx, &paybiz.Payment{
		OrderID: orderID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: amount, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now); err != nil || !created {
		t.Fatalf("支付入账失败: created=%v err=%v", created, err)
	}
	order, err := NewOrderRepo(d).FindByID(ctx, orderID)
	if err != nil {
		t.Fatalf("查询订单失败: %v", err)
	}
	var feeItemID uuid.UUID
	for _, it := range order.Items {
		if it.ItemType == orderbiz.ItemTypeRegistrationFee {
			feeItemID = it.ID
			break
		}
	}
	commission, err := NewCommissionRepo(d).FindByOrderItemID(ctx, feeItemID)
	if err != nil {
		t.Fatalf("查询佣金失败: %v", err)
	}
	return commission, eventID, inst.ID, orderID
}

func balanceLogsFor(t *testing.T, repo institutionbiz.BalanceRepo, instID uuid.UUID) []*institutionbiz.InstitutionBalanceLog {
	t.Helper()
	all, err := repo.ListBalanceLogs(context.Background(), biz.ListLimit(1000))
	if err != nil {
		t.Fatalf("查询流水失败: %v", err)
	}
	out := make([]*institutionbiz.InstitutionBalanceLog, 0)
	for _, l := range all {
		if l.InstitutionID == instID {
			out = append(out, l)
		}
	}
	return out
}

func TestCommissionSettlement_EligibilityWindowBalanceAndIdempotent(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	uc := newTestCommissionUsecase(d)
	commission, eventID, instID, _ := setupCommissionCase(t, d, uc,
		"registering", "no89001", "20270101093000008901", "4200008901", 98000)
	if commission.CommissionAmount != 9800 || commission.Status != institutionbiz.CommissionStatusPending {
		t.Fatalf("初始佣金异常: %+v", commission)
	}
	balanceRepo := NewBalanceRepo(d)
	bal, _ := balanceRepo.FindBalance(ctx, instID)
	if bal.PendingAmount != 9800 {
		t.Fatalf("初始 pending 应为 9800: %+v", bal)
	}

	// 赛事 finished 但刚结束（默认 168h 窗口内）：不结算
	if _, err := d.db.Event.UpdateOneID(eventID).
		SetStatus("finished").SetUpdatedAt(time.Now().UTC()).Save(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := uc.SettleEligibleCommissions(ctx, nil, nil)
	if err != nil || res.SettledCount != 0 {
		t.Fatalf("窗口内不应结算: res=%+v err=%v", res, err)
	}
	if got, _ := NewCommissionRepo(d).FindByID(ctx, commission.ID); got.Status != institutionbiz.CommissionStatusPending {
		t.Fatalf("窗口内佣金应保持 pending: %+v", got)
	}

	// 超过退款窗口：结算 pending→settled，余额 pending→available，写 settle 流水
	old := time.Now().UTC().Add(-8 * 24 * time.Hour)
	if _, err := d.db.Event.UpdateOneID(eventID).SetUpdatedAt(old).Save(ctx); err != nil {
		t.Fatal(err)
	}
	res, err = uc.SettleEligibleCommissions(ctx, nil, nil)
	if err != nil {
		t.Fatalf("结算失败: %v", err)
	}
	if res.SettledCount != 1 || res.SettledAmount != 9800 {
		t.Fatalf("结算结果异常: %+v", res)
	}
	settled, _ := NewCommissionRepo(d).FindByID(ctx, commission.ID)
	if settled.Status != institutionbiz.CommissionStatusSettled || settled.SettledAt == nil {
		t.Fatalf("佣金应为 settled: %+v", settled)
	}
	bal, _ = balanceRepo.FindBalance(ctx, instID)
	if bal.PendingAmount != 0 || bal.AvailableAmount != 9800 || bal.TotalEarned != 9800 {
		t.Fatalf("结算后余额异常: %+v", bal)
	}
	logs, _ := balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 || logs[1].Type != institutionbiz.BalanceLogTypeSettle ||
		logs[1].Amount != 9800 || logs[1].IdempotencyKey != "settle:"+commission.ID.String() {
		t.Fatalf("settle 流水异常: %+v", logs)
	}

	// 幂等重跑
	res, err = uc.SettleEligibleCommissions(ctx, nil, nil)
	if err != nil || res.SettledCount != 0 {
		t.Fatalf("重跑应幂等: res=%+v err=%v", res, err)
	}
	logs, _ = balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 {
		t.Fatalf("重跑不应新增流水: %d", len(logs))
	}

	// 设置赛事状态/窗口参数可配置：ongoing + 0 小时立即结算，且 event_id 过滤生效
	commission2, event2, inst2, _ := setupCommissionCase(t, d, uc,
		"ongoing", "no89002", "20270101093000008902", "4200008902", 50000)
	if _, err := d.db.Event.UpdateOneID(event2).SetUpdatedAt(time.Now().UTC()).Save(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := NewSettingRepo(d).SaveSetting(ctx, systembiz.SettingCommissionSettleEventStatus, "ongoing", now); err != nil {
		t.Fatal(err)
	}
	if _, err := NewSettingRepo(d).SaveSetting(ctx, systembiz.SettingCommissionRefundWindowHours, "0", now); err != nil {
		t.Fatal(err)
	}
	res, err = uc.SettleEligibleCommissions(ctx, &event2, nil)
	if err != nil || res.SettledCount != 1 || res.SettledAmount != 5000 {
		t.Fatalf("按配置结算失败: res=%+v err=%v", res, err)
	}
	settled2, _ := NewCommissionRepo(d).FindByID(ctx, commission2.ID)
	if settled2.Status != institutionbiz.CommissionStatusSettled {
		t.Fatalf("第二笔佣金应已结算: %+v", settled2)
	}
	bal2, _ := balanceRepo.FindBalance(ctx, inst2)
	if bal2.PendingAmount != 0 || bal2.AvailableAmount != 5000 || bal2.TotalEarned != 5000 {
		t.Fatalf("第二笔结算后余额异常: %+v", bal2)
	}
}

func TestRefundComplete_ReversesPendingAndSettledCommissionInSameTx(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	uc := newTestCommissionUsecase(d)
	refundRepo := NewRefundTicketRepo(d, uc)
	balanceRepo := NewBalanceRepo(d)
	adminID := uuid.New()
	now := time.Now().UTC()

	// 场景 A：pending 佣金部分退款 -> 重算 base_amount/commission_amount 并扣减 pending
	cA, _, instA, orderA := setupCommissionCase(t, d, uc,
		"registering", "no89011", "20270101093000008911", "4200008911", 98000)
	ticketA, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderA, "TK20270101093000008911", 49000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.ApproveRefund(ctx, ticketA.ID, 49000, adminID, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := refundRepo.CompleteRefund(ctx, ticketA.ID, "RX89011", nil, now); err != nil {
		t.Fatalf("部分退款完成失败: %v", err)
	}
	gotA, _ := NewCommissionRepo(d).FindByID(ctx, cA.ID)
	if gotA.Status != institutionbiz.CommissionStatusPending || gotA.BaseAmount != 49000 || gotA.CommissionAmount != 4900 {
		t.Fatalf("pending 部分退款后佣金异常: %+v", gotA)
	}
	balA, _ := balanceRepo.FindBalance(ctx, instA)
	if balA.PendingAmount != 4900 || balA.AvailableAmount != 0 {
		t.Fatalf("pending 部分退款后余额异常: %+v", balA)
	}
	logsA := balanceLogsFor(t, balanceRepo, instA)
	if len(logsA) != 2 || logsA[1].Type != institutionbiz.BalanceLogTypeCommissionCancel ||
		logsA[1].Amount != 4900 || logsA[1].PendingBefore != 9800 || logsA[1].PendingAfter != 4900 ||
		logsA[1].IdempotencyKey != "commission_cancel:"+cA.ID.String()+":refund:RX89011" {
		t.Fatalf("pending 部分退款流水异常: %+v", logsA)
	}
	order, _ := NewOrderRepo(d).FindByID(ctx, orderA)
	if order.Status != orderbiz.StatusRefunded {
		t.Fatalf("订单应 refunded: %+v", order)
	}

	// 场景 B：pending 佣金全额退款 -> 置 canceled，pending 清零
	cB, _, instB, orderB := setupCommissionCase(t, d, uc,
		"registering", "no89012", "20270101093000008912", "4200008912", 50000)
	ticketB, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderB, "TK20270101093000008912", 50000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.ApproveRefund(ctx, ticketB.ID, 50000, adminID, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := refundRepo.CompleteRefund(ctx, ticketB.ID, "RX89012", nil, now); err != nil {
		t.Fatalf("全额退款完成失败: %v", err)
	}
	gotB, _ := NewCommissionRepo(d).FindByID(ctx, cB.ID)
	if gotB.Status != institutionbiz.CommissionStatusCanceled || gotB.BaseAmount != 0 ||
		gotB.CommissionAmount != 0 || gotB.CanceledAt == nil {
		t.Fatalf("pending 全额退款后佣金应 canceled: %+v", gotB)
	}
	if gotB.CancelReason == nil || *gotB.CancelReason != "full_refund" {
		t.Fatalf("cancel_reason 应为 full_refund: %+v", gotB)
	}
	balB, _ := balanceRepo.FindBalance(ctx, instB)
	if balB.PendingAmount != 0 {
		t.Fatalf("pending 全额退款后余额应为 0: %+v", balB)
	}
	logsB := balanceLogsFor(t, balanceRepo, instB)
	if len(logsB) != 2 || logsB[1].Type != institutionbiz.BalanceLogTypeCommissionCancel ||
		logsB[1].Amount != 5000 || logsB[1].PendingAfter != 0 ||
		logsB[1].IdempotencyKey != "commission_cancel:"+cB.ID.String()+":refund:RX89012" {
		t.Fatalf("pending 全额退款流水异常: %+v", logsB)
	}

	// 场景 C：已结算佣金退款按比例冲正，available 允许为负，reversed_amount 累加
	cC, eventC, instC, orderC := setupCommissionCase(t, d, uc,
		"registering", "no89013", "20270101093000008913", "4200008913", 98000)
	if _, err := d.db.Event.UpdateOneID(eventC).
		SetStatus("finished").SetUpdatedAt(time.Now().UTC().Add(-8 * 24 * time.Hour)).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.SettleEligibleCommissions(ctx, &eventC, nil); err != nil {
		t.Fatalf("结算场景 C 失败: %v", err)
	}
	// 将 available 调减为 0，验证冲正允许 available 为负
	balanceUC := institutionbiz.NewBalanceUsecase(balanceRepo, nil)
	remark := "资金已使用"
	if _, _, _, err := balanceUC.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
		InstitutionID: instC, Type: institutionbiz.BalanceLogTypeAdjust,
		AvailableDelta: -9800, OperatorAdminID: &adminID, Remark: &remark, IdempotencyKey: "t09-adj-avail-0",
	}); err != nil {
		t.Fatalf("调整 available 失败: %v", err)
	}
	ticketC, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderC, "TK20270101093000008913", 49000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.ApproveRefund(ctx, ticketC.ID, 49000, adminID, now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := refundRepo.CompleteRefund(ctx, ticketC.ID, "RX89013", nil, now); err != nil {
		t.Fatalf("已结算部分退款完成失败: %v", err)
	}
	gotC, _ := NewCommissionRepo(d).FindByID(ctx, cC.ID)
	if gotC.Status != institutionbiz.CommissionStatusPartiallyReversed || gotC.ReversedAmount != 4900 {
		t.Fatalf("已结算部分冲正状态异常: %+v", gotC)
	}
	balC, _ := balanceRepo.FindBalance(ctx, instC)
	if balC.AvailableAmount != -4900 || balC.TotalEarned != 4900 {
		t.Fatalf("已结算部分冲正后余额异常（available 应为负）: %+v", balC)
	}
	logsC := balanceLogsFor(t, balanceRepo, instC)
	var reverseLog *institutionbiz.InstitutionBalanceLog
	for _, l := range logsC {
		if l.Type == institutionbiz.BalanceLogTypeCommissionReverse {
			reverseLog = l
		}
	}
	if reverseLog == nil || reverseLog.Amount != 4900 || reverseLog.AvailableBefore != 0 ||
		reverseLog.AvailableAfter != -4900 ||
		reverseLog.IdempotencyKey != "commission_reverse:"+cC.ID.String()+":refund:RX89013" {
		t.Fatalf("commission_reverse 流水异常: %+v", reverseLog)
	}
	// 累计退款至全额 -> 状态 reversed（模拟后续退款累计冲正）
	if err := uc.ReverseForRefund(ctx, institutionbiz.RefundReversalInput{
		OrderID: orderC, RefundID: "RX89014", RefundAmount: 49000, OrderAmount: 98000, CumulativeRefunded: 98000,
	}); err != nil {
		t.Fatalf("累计全额冲正失败: %v", err)
	}
	gotC, _ = NewCommissionRepo(d).FindByID(ctx, cC.ID)
	if gotC.Status != institutionbiz.CommissionStatusReversed || gotC.ReversedAmount != 9800 {
		t.Fatalf("累计全额冲正后佣金异常: %+v", gotC)
	}
	balC, _ = balanceRepo.FindBalance(ctx, instC)
	if balC.AvailableAmount != -9800 || balC.TotalEarned != 0 {
		t.Fatalf("累计全额冲正后余额异常: %+v", balC)
	}

	// 场景 D：佣金冲正失败时退款完成事务整体回滚（工单/订单/支付流水/佣金均保持原状）
	cD, _, instD, orderD := setupCommissionCase(t, d, uc,
		"registering", "no89014", "20270101093000008914", "4200008914", 98000)
	// 人为清空 pending 余额，使冲正扣减触发余额不足失败
	if _, err := d.db.InstitutionBalance.UpdateOneID(instD).
		SetPendingAmount(0).Save(ctx); err != nil {
		t.Fatal(err)
	}
	ticketD, err := refundRepo.CreateRefundTicket(ctx, baseRefundTicket(orderD, "TK20270101093000008914", 98000))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refundRepo.ApproveRefund(ctx, ticketD.ID, 98000, adminID, now); err != nil {
		t.Fatal(err)
	}
	_, _, err = refundRepo.CompleteRefund(ctx, ticketD.ID, "RX89015", nil, now)
	requireCommissionDataReason(t, err, institutionbiz.ErrInstitutionBalanceInsufficient)
	if got, _ := refundRepo.FindByID(ctx, ticketD.ID); got.Status != refundbiz.StatusApproved {
		t.Fatalf("回滚后工单应保持 approved: %+v", got)
	}
	if got, _ := NewOrderRepo(d).FindByID(ctx, orderD); got.Status != orderbiz.StatusRefunding {
		t.Fatalf("回滚后订单应保持 refunding: %+v", got)
	}
	refundPayCount, _ := d.db.Payment.Query().
		Where(entpayment.OrderIDEQ(orderD), entpayment.TypeEQ(paybiz.TypeRefund)).Count(ctx)
	if refundPayCount != 0 {
		t.Fatalf("回滚后不应残留退款支付流水，实际 %d 条", refundPayCount)
	}
	if got, _ := NewCommissionRepo(d).FindByID(ctx, cD.ID); got.Status != institutionbiz.CommissionStatusPending ||
		got.CommissionAmount != 9800 {
		t.Fatalf("回滚后佣金应保持 pending 原值: %+v", got)
	}
	// 恢复余额后可成功重试完成退款
	if _, err := d.db.InstitutionBalance.UpdateOneID(instD).
		SetPendingAmount(9800).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := refundRepo.CompleteRefund(ctx, ticketD.ID, "RX89015", nil, now); err != nil {
		t.Fatalf("恢复余额后重试退款完成失败: %v", err)
	}
	if got, _ := NewCommissionRepo(d).FindByID(ctx, cD.ID); got.Status != institutionbiz.CommissionStatusCanceled {
		t.Fatalf("重试后佣金应 canceled: %+v", got)
	}
}
