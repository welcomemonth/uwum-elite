package institution

import (
	"context"
	"strings"
	"testing"
	"time"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

func requireCommissionErr(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", kerrors.Reason(want))
	}
	if kerrors.Reason(err) != kerrors.Reason(want) {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", kerrors.Reason(want), kerrors.Reason(err), err)
	}
}

func seedPaidOrderForCommission(t *testing.T, f *commissionFixture, amount int64) (*InstitutionCommission, uuid.UUID) {
	t.Helper()
	orderID := uuid.New()
	itemID := uuid.New()
	f.seedOrder(orderID, string(orderbiz.StatusPaid), &CommissionOrderItem{
		OrderItemID: itemID, ItemType: orderbiz.ItemTypeRegistrationFee, Amount: amount,
	})
	if err := f.uc.AccrueForOrder(context.Background(), orderID); err != nil {
		t.Fatalf("佣金计提失败: %v", err)
	}
	c, err := f.repo.FindByOrderItemID(context.Background(), itemID)
	if err != nil {
		t.Fatalf("查询佣金失败: %v", err)
	}
	return c, orderID
}

func TestSettleEligibleCommissions_WindowConfigBalanceAndAudit(t *testing.T) {
	ctx := context.Background()
	f := newCommissionFixture(t)
	c1, _ := seedPaidOrderForCommission(t, f, 98000)
	adminID := uuid.New()

	// 赛事未 finished：即使时间久远也不结算
	f.repo.events[f.eventID] = &fakeCommissionEvent{Status: "registering", UpdatedAt: time.Now().Add(-30 * 24 * time.Hour)}
	res, err := f.uc.SettleEligibleCommissions(ctx, nil, &adminID)
	if err != nil || res.SettledCount != 0 || res.SettledAmount != 0 {
		t.Fatalf("非 finished 赛事不应结算: res=%+v err=%v", res, err)
	}
	if got, _ := f.repo.FindByID(ctx, c1.ID); got.Status != CommissionStatusPending {
		t.Fatalf("佣金应保持 pending: %+v", got)
	}

	// 显式配置退款窗口 168h 时：窗口内不结算
	f.settings.set(systembiz.SettingCommissionRefundWindowHours, "168")
	f.repo.events[f.eventID] = &fakeCommissionEvent{Status: "finished", UpdatedAt: time.Now().Add(-time.Hour)}
	res, err = f.uc.SettleEligibleCommissions(ctx, nil, &adminID)
	if err != nil || res.SettledCount != 0 {
		t.Fatalf("配置退款窗口内不应结算: res=%+v err=%v", res, err)
	}
	call := f.repo.settleCalls[len(f.repo.settleCalls)-1]
	expectedWindowCutoff := time.Now().Add(-168 * time.Hour)
	if call.FinishedBefore.Sub(expectedWindowCutoff) > time.Minute || call.FinishedBefore.Sub(expectedWindowCutoff) < -time.Minute {
		t.Fatalf("配置退款窗口应约 168h: cutoff=%v", call.FinishedBefore)
	}

	// 默认窗口为 0：finished 赛事即使刚结束也立即结算 pending→settled，
	// pending_amount→available_amount，写 settle 流水
	delete(f.settings.items, systembiz.SettingCommissionRefundWindowHours)
	res, err = f.uc.SettleEligibleCommissions(ctx, nil, &adminID)
	if err != nil {
		t.Fatalf("结算失败: %v", err)
	}
	if res.SettledCount != 1 || res.SettledAmount != 9800 {
		t.Fatalf("结算结果异常: %+v", res)
	}
	if len(f.repo.settleCalls) == 0 {
		t.Fatal("应调用结算资格查询")
	}
	call = f.repo.settleCalls[len(f.repo.settleCalls)-1]
	if call.EventStatus != "finished" {
		t.Fatalf("默认结算赛事状态应为 finished，实际=%q", call.EventStatus)
	}
	if call.FinishedBefore.Sub(time.Now()) > time.Minute {
		t.Fatalf("默认窗口应为 0 立即结算: cutoff=%v", call.FinishedBefore)
	}

	settled, _ := f.repo.FindByID(ctx, c1.ID)
	if settled.Status != CommissionStatusSettled || settled.SettledAt == nil {
		t.Fatalf("佣金应置为 settled: %+v", settled)
	}
	bal, _ := f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.PendingAmount != 0 || bal.AvailableAmount != 9800 || bal.TotalEarned != 9800 {
		t.Fatalf("结算后余额异常: %+v", bal)
	}
	logs, _ := f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 {
		t.Fatalf("期望 2 条流水，实际 %d", len(logs))
	}
	settleLog := logs[1]
	if settleLog.Type != BalanceLogTypeSettle || settleLog.Amount != 9800 ||
		settleLog.PendingBefore != 9800 || settleLog.PendingAfter != 0 ||
		settleLog.AvailableBefore != 0 || settleLog.AvailableAfter != 9800 ||
		settleLog.IdempotencyKey != "settle:"+c1.ID.String() {
		t.Fatalf("settle 流水异常: %+v", settleLog)
	}
	if len(f.recorder.entries) == 0 ||
		f.recorder.entries[len(f.recorder.entries)-1].Action != audit.ActionInstitutionCommissionSettle {
		t.Fatalf("应写结算审计: %+v", f.recorder.entries)
	}
	lastAudit := f.recorder.entries[len(f.recorder.entries)-1]
	if lastAudit.AdminID == nil || *lastAudit.AdminID != adminID {
		t.Fatalf("手动结算审计应记录操作管理员: %+v", lastAudit)
	}
	if detail, ok := lastAudit.Detail.(map[string]any); !ok || detail["settled_count"] != 1 {
		t.Fatalf("结算审计详情异常: %+v", lastAudit.Detail)
	}

	// 幂等重跑：不再结算、不新增流水与审计
	res, err = f.uc.SettleEligibleCommissions(ctx, nil, &adminID)
	if err != nil || res.SettledCount != 0 {
		t.Fatalf("重跑结算应幂等: res=%+v err=%v", res, err)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 {
		t.Fatalf("幂等重跑不应新增流水，实际 %d", len(logs))
	}
}

func TestSettleEligibleCommissions_SettingsConfigurable(t *testing.T) {
	ctx := context.Background()
	f := newCommissionFixture(t)
	c, _ := seedPaidOrderForCommission(t, f, 50000)
	f.repo.events[f.eventID] = &fakeCommissionEvent{Status: "ongoing", UpdatedAt: time.Now()}

	// 配置赛事状态为 ongoing、退款窗口 0 小时：立即结算
	f.settings.set(systembiz.SettingCommissionSettleEventStatus, `"ongoing"`)
	f.settings.set(systembiz.SettingCommissionRefundWindowHours, "0")
	adminID := uuid.New()
	res, err := f.uc.SettleEligibleCommissions(ctx, &f.eventID, &adminID)
	if err != nil {
		t.Fatalf("按配置结算失败: %v", err)
	}
	if res.SettledCount != 1 || res.SettledAmount != 5000 {
		t.Fatalf("配置结算结果异常: %+v", res)
	}
	call := f.repo.settleCalls[len(f.repo.settleCalls)-1]
	if call.EventStatus != "ongoing" || call.EventID == nil || *call.EventID != f.eventID {
		t.Fatalf("结算配置/赛事过滤未生效: %+v", call)
	}
	if call.FinishedBefore.Sub(time.Now()) > time.Minute {
		t.Fatalf("窗口 0 的截止时间应接近当前时间: %v", call.FinishedBefore)
	}
	updated, _ := f.repo.FindByID(ctx, c.ID)
	if updated.Status != CommissionStatusSettled {
		t.Fatalf("佣金应已结算: %+v", updated)
	}
	// 手工触发审计包含操作管理员
	if len(f.recorder.entries) != 1 || f.recorder.entries[0].AdminID == nil ||
		*f.recorder.entries[0].AdminID != adminID {
		t.Fatalf("手动结算审计应记录管理员: %+v", f.recorder.entries)
	}
}

func TestReverseForRefund_PendingPartialFullAndIdempotent(t *testing.T) {
	ctx := context.Background()
	f := newCommissionFixture(t)
	c, orderID := seedPaidOrderForCommission(t, f, 98000)

	// 未结算佣金部分退款 50%：重算 base_amount/commission_amount 并扣减 pending
	if err := f.uc.ReverseForRefund(ctx, RefundReversalInput{
		OrderID: orderID, RefundID: "r1", RefundAmount: 49000, OrderAmount: 98000, CumulativeRefunded: 49000,
	}); err != nil {
		t.Fatalf("未结算佣金部分退款冲正失败: %v", err)
	}
	updated, _ := f.repo.FindByID(ctx, c.ID)
	if updated.Status != CommissionStatusPending || updated.BaseAmount != 49000 || updated.CommissionAmount != 4900 {
		t.Fatalf("部分退款后佣金重算异常: %+v", updated)
	}
	bal, _ := f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.PendingAmount != 4900 {
		t.Fatalf("部分退款后 pending 余额应为 4900: %+v", bal)
	}
	logs, _ := f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 {
		t.Fatalf("期望 2 条流水，实际 %d", len(logs))
	}
	l := logs[1]
	if l.Type != BalanceLogTypeCommissionCancel || l.Amount != 4900 ||
		l.PendingBefore != 9800 || l.PendingAfter != 4900 ||
		l.IdempotencyKey != "commission_cancel:"+c.ID.String()+":refund:r1" {
		t.Fatalf("pending 退款冲正流水异常: %+v", l)
	}

	// 同一退款单幂等重放：不重复扣减
	if err := f.uc.ReverseForRefund(ctx, RefundReversalInput{
		OrderID: orderID, RefundID: "r1", RefundAmount: 49000, OrderAmount: 98000, CumulativeRefunded: 49000,
	}); err != nil {
		t.Fatalf("幂等重放失败: %v", err)
	}
	again, _ := f.repo.FindByID(ctx, c.ID)
	if again.CommissionAmount != 4900 {
		t.Fatalf("幂等重放不应改变佣金: %+v", again)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 {
		t.Fatalf("幂等重放不应新增流水，实际 %d", len(logs))
	}

	// 累计退款等于订单金额（全额退款）：剩余 pending 置 canceled 并扣减完毕
	if err := f.uc.ReverseForRefund(ctx, RefundReversalInput{
		OrderID: orderID, RefundID: "r2", RefundAmount: 49000, OrderAmount: 98000, CumulativeRefunded: 98000,
	}); err != nil {
		t.Fatalf("未结算佣金全额退款冲正失败: %v", err)
	}
	canceled, _ := f.repo.FindByID(ctx, c.ID)
	if canceled.Status != CommissionStatusCanceled || canceled.CommissionAmount != 0 || canceled.BaseAmount != 0 ||
		canceled.CanceledAt == nil || canceled.CancelReason == nil || *canceled.CancelReason != "full_refund" {
		t.Fatalf("全额退款后佣金应 canceled: %+v", canceled)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.PendingAmount != 0 || bal.AvailableAmount != 0 {
		t.Fatalf("全额退款后余额异常: %+v", bal)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 3 {
		t.Fatalf("期望 3 条流水，实际 %d", len(logs))
	}
	last := logs[2]
	if last.Type != BalanceLogTypeCommissionCancel || last.Amount != 4900 ||
		last.PendingBefore != 4900 || last.PendingAfter != 0 ||
		last.IdempotencyKey != "commission_cancel:"+c.ID.String()+":refund:r2" {
		t.Fatalf("全额退款流水异常: %+v", last)
	}
}

func TestReverseForRefund_SettledAccumulationAndNegativeAvailable(t *testing.T) {
	ctx := context.Background()
	f := newCommissionFixture(t)
	c, orderID := seedPaidOrderForCommission(t, f, 98000)
	f.repo.events[f.eventID] = &fakeCommissionEvent{Status: "finished", UpdatedAt: time.Now().Add(-8 * 24 * time.Hour)}
	if _, err := f.uc.SettleEligibleCommissions(ctx, nil, nil); err != nil {
		t.Fatalf("结算失败: %v", err)
	}
	// 将 available 调减为 0，验证已结算退款冲正扣减 available 允许为负
	adminID := uuid.New()
	remark := "资金已提现"
	if _, _, _, err := f.uc.balances.ApplyBalanceChange(ctx, &BalanceRequest{
		InstitutionID: f.institution.ID, Type: BalanceLogTypeAdjust,
		AvailableDelta: -9800, OperatorAdminID: &adminID, Remark: &remark, IdempotencyKey: "adj-avail-0",
	}); err != nil {
		t.Fatalf("调整 available 失败: %v", err)
	}

	// 已结算佣金部分退款：累加 reversed_amount，available 扣减为负
	if err := f.uc.ReverseForRefund(ctx, RefundReversalInput{
		OrderID: orderID, RefundID: "r1", RefundAmount: 49000, OrderAmount: 98000, CumulativeRefunded: 49000,
	}); err != nil {
		t.Fatalf("已结算部分退款冲正失败: %v", err)
	}
	updated, _ := f.repo.FindByID(ctx, c.ID)
	if updated.Status != CommissionStatusPartiallyReversed || updated.ReversedAmount != 4900 {
		t.Fatalf("部分冲正状态/金额异常: %+v", updated)
	}
	bal, _ := f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.AvailableAmount != -4900 || bal.TotalEarned != 4900 {
		t.Fatalf("已结算冲正后余额异常（available 应为负）: %+v", bal)
	}
	logs, _ := f.balanceRepo.ListBalanceLogs(ctx)
	var reverseLogs []*InstitutionBalanceLog
	for _, l := range logs {
		if l.Type == BalanceLogTypeCommissionReverse {
			reverseLogs = append(reverseLogs, l)
		}
	}
	if len(reverseLogs) != 1 {
		t.Fatalf("期望 1 条 commission_reverse 流水，实际 %d", len(reverseLogs))
	}
	rl := reverseLogs[0]
	if rl.Amount != 4900 || rl.AvailableBefore != 0 || rl.AvailableAfter != -4900 ||
		rl.IdempotencyKey != "commission_reverse:"+c.ID.String()+":refund:r1" {
		t.Fatalf("commission_reverse 流水异常: %+v", rl)
	}

	// 幂等重放同一退款单
	if err := f.uc.ReverseForRefund(ctx, RefundReversalInput{
		OrderID: orderID, RefundID: "r1", RefundAmount: 49000, OrderAmount: 98000, CumulativeRefunded: 49000,
	}); err != nil {
		t.Fatalf("已结算冲正幂等重放失败: %v", err)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	reverseCount := 0
	for _, l := range logs {
		if l.Type == BalanceLogTypeCommissionReverse {
			reverseCount++
		}
	}
	if reverseCount != 1 {
		t.Fatalf("幂等重放不应新增冲正流水，实际 %d 条", reverseCount)
	}

	// 累计退款至全额：reversed_amount 累加至 commission_amount，状态置 reversed
	if err := f.uc.ReverseForRefund(ctx, RefundReversalInput{
		OrderID: orderID, RefundID: "r2", RefundAmount: 49000, OrderAmount: 98000, CumulativeRefunded: 98000,
	}); err != nil {
		t.Fatalf("已结算全额退款冲正失败: %v", err)
	}
	full, _ := f.repo.FindByID(ctx, c.ID)
	if full.Status != CommissionStatusReversed || full.ReversedAmount != 9800 {
		t.Fatalf("全额冲正状态异常: %+v", full)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.AvailableAmount != -9800 || bal.TotalEarned != 0 {
		t.Fatalf("全额冲正后余额异常: %+v", bal)
	}
}

func TestManualReverseAndAdjustCommission(t *testing.T) {
	ctx := context.Background()
	f := newCommissionFixture(t)
	adminID := uuid.New()
	c, _ := seedPaidOrderForCommission(t, f, 98000)

	// 后台调整 pending 佣金金额：9800 -> 12000，pending 增加 2200 并写 commission 流水/审计
	adjusted, err := f.uc.AdjustCommissionAmount(ctx, &AdjustCommissionAmountInput{
		CommissionID: c.ID, CommissionAmount: 12000, Reason: "人工补差", IdempotencyKey: "adj-1", OperatorAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("调整佣金失败: %v", err)
	}
	if adjusted.CommissionAmount != 12000 || adjusted.Status != CommissionStatusPending {
		t.Fatalf("调整结果异常: %+v", adjusted)
	}
	bal, _ := f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.PendingAmount != 12000 {
		t.Fatalf("调整后 pending 应为 12000: %+v", bal)
	}
	logs, _ := f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 || logs[1].Type != BalanceLogTypeCommission || logs[1].Amount != 2200 ||
		logs[1].IdempotencyKey != "commission_adjust:"+c.ID.String()+":manual:adj-1" ||
		logs[1].OperatorAdminID == nil || *logs[1].OperatorAdminID != adminID {
		t.Fatalf("调整佣金余额流水异常: %+v", logs)
	}
	if len(f.recorder.entries) != 1 || f.recorder.entries[0].Action != audit.ActionInstitutionCommissionAdjust {
		t.Fatalf("应写调整审计: %+v", f.recorder.entries)
	}

	// 幂等重放调整（同 idempotency_key）
	replay, err := f.uc.AdjustCommissionAmount(ctx, &AdjustCommissionAmountInput{
		CommissionID: c.ID, CommissionAmount: 12000, Reason: "人工补差", IdempotencyKey: "adj-1", OperatorAdminID: &adminID,
	})
	if err != nil || replay.CommissionAmount != 12000 {
		t.Fatalf("调整幂等重放异常: %+v err=%v", replay, err)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 || len(f.recorder.entries) != 1 {
		t.Fatalf("幂等重放不应新增流水/审计: logs=%d audits=%d", len(logs), len(f.recorder.entries))
	}

	// 下调佣金：12000 -> 7000，扣减 pending 5000
	if _, err := f.uc.AdjustCommissionAmount(ctx, &AdjustCommissionAmountInput{
		CommissionID: c.ID, CommissionAmount: 7000, Reason: "人工下调", IdempotencyKey: "adj-2", OperatorAdminID: &adminID,
	}); err != nil {
		t.Fatalf("下调佣金失败: %v", err)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.PendingAmount != 7000 {
		t.Fatalf("下调后 pending 应为 7000: %+v", bal)
	}

	// 手工部分冲正 pending：2000 -> 佣金 5000、基数按比例重算，pending 扣减 2000
	reversed, err := f.uc.ReverseCommission(ctx, &ReverseCommissionInput{
		CommissionID: c.ID, Amount: 2000, Reason: "人工冲正", IdempotencyKey: "rev-1", OperatorAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("手工冲正失败: %v", err)
	}
	if reversed.Status != CommissionStatusPending || reversed.CommissionAmount != 5000 ||
		reversed.BaseAmount != 70000 {
		t.Fatalf("部分冲正结果异常: %+v", reversed)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.PendingAmount != 5000 {
		t.Fatalf("部分冲正后 pending 应为 5000: %+v", bal)
	}
	// 幂等重放
	if _, err := f.uc.ReverseCommission(ctx, &ReverseCommissionInput{
		CommissionID: c.ID, Amount: 2000, Reason: "人工冲正", IdempotencyKey: "rev-1", OperatorAdminID: &adminID,
	}); err != nil {
		t.Fatalf("冲正幂等重放失败: %v", err)
	}
	cur, _ := f.repo.FindByID(ctx, c.ID)
	if cur.CommissionAmount != 5000 {
		t.Fatalf("冲正幂等重放不应重复扣减: %+v", cur)
	}

	// 手工全额冲正剩余 pending：置 canceled，pending 清零
	full, err := f.uc.ReverseCommission(ctx, &ReverseCommissionInput{
		CommissionID: c.ID, Amount: 5000, Reason: "人工全额冲正", IdempotencyKey: "rev-2", OperatorAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("手工全额冲正失败: %v", err)
	}
	if full.Status != CommissionStatusCanceled || full.CommissionAmount != 0 || full.BaseAmount != 0 ||
		full.CancelReason == nil || *full.CancelReason != "人工全额冲正" {
		t.Fatalf("全额冲正结果异常: %+v", full)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.PendingAmount != 0 {
		t.Fatalf("全额冲正后 pending 应为 0: %+v", bal)
	}
	// 已取消不可再冲正/调整
	_, err = f.uc.ReverseCommission(ctx, &ReverseCommissionInput{
		CommissionID: c.ID, Amount: 1, Reason: "再次冲正", IdempotencyKey: "rev-3", OperatorAdminID: &adminID,
	})
	requireCommissionErr(t, err, ErrInstitutionCommissionNotReversible)
	_, err = f.uc.AdjustCommissionAmount(ctx, &AdjustCommissionAmountInput{
		CommissionID: c.ID, CommissionAmount: 100, Reason: "调整", OperatorAdminID: &adminID,
	})
	requireCommissionErr(t, err, ErrInstitutionCommissionNotAdjustable)

	// 参数校验
	_, err = f.uc.ReverseCommission(ctx, &ReverseCommissionInput{
		CommissionID: c.ID, Amount: 0, Reason: "x", OperatorAdminID: &adminID,
	})
	requireCommissionReason(t, err, string(kerrors.Reason(ErrInvalidInstitutionCommissionParameter)))
	_, err = f.uc.ReverseCommission(ctx, &ReverseCommissionInput{
		CommissionID: c.ID, Amount: 1, Reason: "  ", OperatorAdminID: &adminID,
	})
	requireCommissionErr(t, err, ErrInvalidInstitutionCommissionParameter)

	// 已结算佣金：不可调整金额；支持部分/全额冲正并扣减 available/total_earned
	f2 := newCommissionFixture(t)
	c2, _ := seedPaidOrderForCommission(t, f2, 50000)
	f2.repo.events[f2.eventID] = &fakeCommissionEvent{Status: "finished", UpdatedAt: time.Now().Add(-8 * 24 * time.Hour)}
	if _, err := f2.uc.SettleEligibleCommissions(ctx, nil, nil); err != nil {
		t.Fatalf("结算失败: %v", err)
	}
	_, err = f2.uc.AdjustCommissionAmount(ctx, &AdjustCommissionAmountInput{
		CommissionID: c2.ID, CommissionAmount: 6000, Reason: "调整", OperatorAdminID: &adminID,
	})
	requireCommissionErr(t, err, ErrInstitutionCommissionNotAdjustable)

	partial, err := f2.uc.ReverseCommission(ctx, &ReverseCommissionInput{
		CommissionID: c2.ID, Amount: 1000, Reason: "已结算部分冲正", IdempotencyKey: "srev-1", OperatorAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("已结算部分冲正失败: %v", err)
	}
	if partial.Status != CommissionStatusPartiallyReversed || partial.ReversedAmount != 1000 {
		t.Fatalf("已结算部分冲正结果异常: %+v", partial)
	}
	bal2, _ := f2.balanceRepo.FindBalance(ctx, f2.institution.ID)
	if bal2.AvailableAmount != 4000 || bal2.TotalEarned != 4000 {
		t.Fatalf("已结算部分冲正后余额异常: %+v", bal2)
	}
	// 超额冲正校验
	_, err = f2.uc.ReverseCommission(ctx, &ReverseCommissionInput{
		CommissionID: c2.ID, Amount: 4001, Reason: "超额", OperatorAdminID: &adminID,
	})
	requireCommissionErr(t, err, ErrInvalidInstitutionCommissionParameter)

	full2, err := f2.uc.ReverseCommission(ctx, &ReverseCommissionInput{
		CommissionID: c2.ID, Amount: 4000, Reason: "已结算全额冲正", IdempotencyKey: "srev-2", OperatorAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("已结算全额冲正失败: %v", err)
	}
	if full2.Status != CommissionStatusReversed || full2.ReversedAmount != 5000 {
		t.Fatalf("已结算全额冲正结果异常: %+v", full2)
	}
	bal2, _ = f2.balanceRepo.FindBalance(ctx, f2.institution.ID)
	if bal2.AvailableAmount != 0 || bal2.TotalEarned != 0 {
		t.Fatalf("已结算全额冲正后余额异常: %+v", bal2)
	}
	logs2, _ := f2.balanceRepo.ListBalanceLogs(ctx)
	var reverseCount int
	for _, l := range logs2 {
		if l.Type == BalanceLogTypeCommissionReverse {
			reverseCount++
			if l.OperatorAdminID == nil || *l.OperatorAdminID != adminID ||
				l.Remark == nil || !strings.Contains(*l.Remark, "已结算") {
				t.Fatalf("手工冲正流水应记录操作人/原因: %+v", l)
			}
		}
	}
	if reverseCount != 2 {
		t.Fatalf("期望 2 条 commission_reverse 流水，实际 %d", reverseCount)
	}
	// 审计动作齐全
	var adjustAudit, reverseAudit int
	for _, e := range append(f.recorder.entries, f2.recorder.entries...) {
		if e.Action != audit.ActionInstitutionCommissionAdjust && e.Action != audit.ActionInstitutionCommissionReverse {
			continue
		}
		switch e.Action {
		case audit.ActionInstitutionCommissionAdjust:
			adjustAudit++
		case audit.ActionInstitutionCommissionReverse:
			reverseAudit++
		}
		if e.AdminID == nil || *e.AdminID != adminID {
			t.Fatalf("审计应记录操作管理员: %+v", e)
		}
	}
	if adjustAudit != 2 || reverseAudit != 4 {
		t.Fatalf("审计数量异常: adjust=%d reverse=%d", adjustAudit, reverseAudit)
	}
	_ = biz.ListLimit
}
