package refund

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

type captureRefundAudit struct {
	entries []audit.Entry
}

func (r *captureRefundAudit) Record(_ context.Context, e audit.Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

type watchdogFixture struct {
	f        *refundFixture
	ticket   *RefundTicket
	recorder *captureRefundAudit
	logs     *bytes.Buffer
	oldTime  time.Time
}

func newWatchdogFixture(t *testing.T) *watchdogFixture {
	t.Helper()
	f := newFixtureAll(orderbiz.StatusPaid, 98000)
	ctx := context.Background()
	ticket, err := f.uc.CreateRefundTicket(ctx, &RefundTicket{OrderID: f.orderID, Reason: "退赛"})
	if err != nil {
		t.Fatal(err)
	}
	approved, err := f.uc.ApproveRefund(ctx, ticket.ID, 98000, "", uuid.New())
	if err != nil {
		t.Fatalf("准备已同意退款工单失败: %v", err)
	}
	old := time.Now().UTC().Add(-30 * time.Minute)
	po := f.repo.items[approved.ID]
	po.HandledAt = &old
	po.UpdatedAt = old
	recorder := &captureRefundAudit{}
	var buf bytes.Buffer
	f.uc.recorder = recorder
	f.uc.logger = slog.New(slog.NewTextHandler(&buf, nil))
	f.gateway.queryRefundResults = make(map[string]*wechatpay.RefundResult)
	f.gateway.queryRefundErrors = make(map[string]error)
	return &watchdogFixture{f: f, ticket: approved, recorder: recorder, logs: &buf, oldTime: old}
}

func (w *watchdogFixture) queryResult(status string, refundID string) {
	if refundID == "" && w.ticket.RefundID != nil {
		refundID = *w.ticket.RefundID
	}
	w.f.gateway.queryRefundResults[w.ticket.TicketNo] = &wechatpay.RefundResult{
		OutRefundNo: w.ticket.TicketNo, RefundID: refundID, Status: status,
		AmountTotal: 98000, AmountRefund: 98000,
	}
}

func TestRunRefundWatchdog_SuccessAndIdempotent(t *testing.T) {
	ctx := context.Background()
	w := newWatchdogFixture(t)
	w.queryResult(wechatpay.RefundStatusSuccess, "")
	refundID := *w.ticket.RefundID
	now := time.Now().UTC()

	res, err := w.f.uc.RunRefundWatchdog(ctx, now, 10*time.Minute, 100)
	if err != nil {
		t.Fatalf("看门狗执行失败: %v", err)
	}
	if res.Checked != 1 || res.Refunded != 1 || res.Failed != 0 || res.QueryFailed != 0 {
		t.Fatalf("看门狗统计异常: %+v", res)
	}
	got, _ := w.f.repo.FindByID(ctx, w.ticket.ID)
	if got.Status != StatusRefunded || got.RefundID == nil || *got.RefundID != refundID {
		t.Fatalf("工单应补结账为 refunded: %+v", got)
	}
	if o := w.f.orders.items[w.f.orderID]; o.Status != orderbiz.StatusRefunded {
		t.Fatalf("订单应 refunded: %s", o.Status)
	}
	if len(w.f.gateway.queryRefundCalls) != 1 || w.f.gateway.queryRefundCalls[0] != w.ticket.TicketNo {
		t.Fatalf("应按工单号查询退款: %+v", w.f.gateway.queryRefundCalls)
	}
	out := w.logs.String()
	if !strings.Contains(out, "event=refund.settled") || !strings.Contains(out, "source=watchdog") ||
		!strings.Contains(out, "ticket_no="+w.ticket.TicketNo) || !strings.Contains(out, "refund_id="+refundID) {
		t.Fatalf("补结账日志异常: %s", out)
	}
	if len(w.recorder.entries) != 1 || w.recorder.entries[0].Action != audit.ActionRefundNotify {
		t.Fatalf("应写入退款回调审计: %+v", w.recorder.entries)
	}
	change := w.recorder.entries[0].Detail.(map[string]any)
	after := change["after"].(map[string]any)
	if after["source"] != "watchdog" || after["status"] != string(StatusRefunded) {
		t.Fatalf("审计 detail 异常: %+v", after)
	}

	// 幂等：已 refunded 的工单不再进入候选，不重复查询/结账/记日志/审计
	res2, err := w.f.uc.RunRefundWatchdog(ctx, now.Add(time.Second), 10*time.Minute, 100)
	if err != nil || res2.Checked != 0 || res2.Refunded != 0 {
		t.Fatalf("重复执行应幂等: res=%+v err=%v", res2, err)
	}
	if len(w.f.gateway.queryRefundCalls) != 1 || len(w.recorder.entries) != 1 {
		t.Fatalf("重复执行不应重复查询/审计: calls=%d audit=%d", len(w.f.gateway.queryRefundCalls), len(w.recorder.entries))
	}
	if strings.Count(w.logs.String(), "event=refund.settled") != 1 {
		t.Fatalf("重复执行不应重复输出 refund.settled: %s", w.logs.String())
	}
}

func TestRunRefundWatchdog_ClosedRollbackAndRetry(t *testing.T) {
	ctx := context.Background()
	w := newWatchdogFixture(t)
	w.queryResult(wechatpay.RefundStatusClosed, "")
	now := time.Now().UTC()

	res, err := w.f.uc.RunRefundWatchdog(ctx, now, 10*time.Minute, 100)
	if err != nil || res.Checked != 1 || res.Failed != 1 || res.Refunded != 0 {
		t.Fatalf("看门狗失败态处理异常: res=%+v err=%v", res, err)
	}
	got, _ := w.f.repo.FindByID(ctx, w.ticket.ID)
	if got.Status != StatusRefundFailed {
		t.Fatalf("工单应回退 refund_failed: %+v", got)
	}
	if o := w.f.orders.items[w.f.orderID]; o.Status != orderbiz.StatusPaid {
		t.Fatalf("订单应回退 paid: %s", o.Status)
	}
	out := w.logs.String()
	if !strings.Contains(out, "event=refund.failed") || !strings.Contains(out, "status=CLOSED") {
		t.Fatalf("失败回退日志异常: %s", out)
	}
	if len(w.recorder.entries) != 1 {
		t.Fatalf("应写入失败审计: %+v", w.recorder.entries)
	}
	after := w.recorder.entries[0].Detail.(map[string]any)["after"].(map[string]any)
	if after["source"] != "watchdog" || after["wechat_status"] != "CLOSED" || after["status"] != string(StatusRefundFailed) {
		t.Fatalf("失败审计 detail 异常: %+v", after)
	}

	// 失败后可重试同意：复用同一 out_refund_no，状态回到 approved/order refunding
	approvedAgain, err := w.f.uc.ApproveRefund(ctx, w.ticket.ID, 98000, "", uuid.New())
	if err != nil {
		t.Fatalf("退款失败后应可重试同意: %v", err)
	}
	if approvedAgain.Status != StatusApproved || approvedAgain.RefundID == nil ||
		*approvedAgain.RefundID != *w.ticket.RefundID {
		t.Fatalf("重试同意结果异常: %+v", approvedAgain)
	}
	if len(w.f.gateway.refundCalls) != 2 ||
		w.f.gateway.refundCalls[0].OutRefundNo != w.f.gateway.refundCalls[1].OutRefundNo {
		t.Fatalf("重试必须复用同一 out_refund_no: %+v", w.f.gateway.refundCalls)
	}
	if o := w.f.orders.items[w.f.orderID]; o.Status != orderbiz.StatusRefunding {
		t.Fatalf("重试同意后订单应 refunding: %s", o.Status)
	}
}

func TestRunRefundWatchdog_ProcessingAndUnknown(t *testing.T) {
	ctx := context.Background()
	// PROCESSING：保持 approved，不写日志/审计
	w := newWatchdogFixture(t)
	w.queryResult(wechatpay.RefundStatusProcessing, "")
	res, err := w.f.uc.RunRefundWatchdog(ctx, time.Now().UTC(), 10*time.Minute, 100)
	if err != nil || res.Checked != 1 || res.Processing != 1 || res.Refunded != 0 || res.Failed != 0 {
		t.Fatalf("PROCESSING 处理异常: res=%+v err=%v", res, err)
	}
	got, _ := w.f.repo.FindByID(ctx, w.ticket.ID)
	if got.Status != StatusApproved || w.f.orders.items[w.f.orderID].Status != orderbiz.StatusRefunding {
		t.Fatalf("PROCESSING 不应改状态: ticket=%s order=%s", got.Status, w.f.orders.items[w.f.orderID].Status)
	}
	if strings.Contains(w.logs.String(), "event=") || len(w.recorder.entries) != 0 {
		t.Fatalf("PROCESSING 不应输出事件/审计: logs=%s audit=%d", w.logs.String(), len(w.recorder.entries))
	}

	// 未知状态：告警并计数，不改状态
	w2 := newWatchdogFixture(t)
	w2.queryResult("WEIRD", "")
	res2, err := w2.f.uc.RunRefundWatchdog(ctx, time.Now().UTC(), 10*time.Minute, 100)
	if err != nil || res2.Checked != 1 || res2.Unknown != 1 {
		t.Fatalf("未知状态处理异常: res=%+v err=%v", res2, err)
	}
	if !strings.Contains(w2.logs.String(), "event=refund.status_unknown") || !strings.Contains(w2.logs.String(), "status=WEIRD") {
		t.Fatalf("未知状态日志异常: %s", w2.logs.String())
	}
	got2, _ := w2.f.repo.FindByID(ctx, w2.ticket.ID)
	if got2.Status != StatusApproved {
		t.Fatalf("未知状态不应改工单: %+v", got2)
	}
}

func TestRunRefundWatchdog_QueryFailureContinuesAndLogs(t *testing.T) {
	ctx := context.Background()
	w := newWatchdogFixture(t)
	now := time.Now().UTC()
	w.queryResult(wechatpay.RefundStatusSuccess, "")
	// 追加第二条工单：查询失败，不应阻断第一条补结账
	order2 := uuid.New()
	w.f.orders.items[order2] = &orderbiz.Order{ID: order2, OrderNo: "ORD-QFAIL", Status: orderbiz.StatusRefunding, Amount: 5000}
	ticket2 := &RefundTicket{
		ID: uuid.New(), TicketNo: "TK-QUERY-FAIL", OrderID: order2, Reason: "退赛",
		Amount: 5000, Status: StatusApproved, HandledAt: &w.oldTime, UpdatedAt: w.oldTime,
	}
	rid2 := "mock-refund-TK-QUERY-FAIL"
	ticket2.RefundID = &rid2
	w.f.repo.items[ticket2.ID] = ticket2
	w.f.gateway.queryRefundErrors[ticket2.TicketNo] = fmt.Errorf("查询退款失败")

	res, err := w.f.uc.RunRefundWatchdog(ctx, now, 10*time.Minute, 100)
	if err != nil {
		t.Fatalf("查询失败不应返回致命错误: %v", err)
	}
	if res.Checked != 2 || res.QueryFailed != 1 || res.Refunded != 1 {
		t.Fatalf("查询失败统计异常: %+v", res)
	}
	got2, _ := w.f.repo.FindByID(ctx, ticket2.ID)
	if got2.Status != StatusApproved {
		t.Fatalf("查询失败工单应保持 approved: %+v", got2)
	}
	if o := w.f.orders.items[order2]; o.Status != orderbiz.StatusRefunding {
		t.Fatalf("查询失败不应回退订单: %s", o.Status)
	}
	out := w.logs.String()
	if !strings.Contains(out, "event=refund.query_failed") || !strings.Contains(out, "ticket_no="+ticket2.TicketNo) ||
		!strings.Contains(out, "查询退款失败") {
		t.Fatalf("查询失败告警日志异常: %s", out)
	}
	if !strings.Contains(out, "event=refund.settled") {
		t.Fatalf("查询失败的工单不应阻断其他工单补结账: %s", out)
	}
}

func TestRunRefundWatchdog_PersistFailuresOnlyWarn(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	// 补结账落库失败
	w := newWatchdogFixture(t)
	w.queryResult(wechatpay.RefundStatusSuccess, "")
	w.f.repo.completeErr = fmt.Errorf("db down")
	res, err := w.f.uc.RunRefundWatchdog(ctx, now, 10*time.Minute, 100)
	if err != nil || res.SettleFailed != 1 || res.Refunded != 0 {
		t.Fatalf("补结账失败处理异常: res=%+v err=%v", res, err)
	}
	if !strings.Contains(w.logs.String(), "event=refund.settle_failed") || !strings.Contains(w.logs.String(), "db down") {
		t.Fatalf("补结账失败日志异常: %s", w.logs.String())
	}
	if got, _ := w.f.repo.FindByID(ctx, w.ticket.ID); got.Status != StatusApproved {
		t.Fatalf("落库失败后工单应保持 approved: %+v", got)
	}

	// 失败态落库失败
	w2 := newWatchdogFixture(t)
	w2.queryResult(wechatpay.RefundStatusAbnormal, "")
	w2.f.repo.failNotifyErr = fmt.Errorf("write failed")
	res2, err := w2.f.uc.RunRefundWatchdog(ctx, now, 10*time.Minute, 100)
	if err != nil || res2.RecordFailed != 1 || res2.Failed != 0 {
		t.Fatalf("失败态落库处理异常: res=%+v err=%v", res2, err)
	}
	if !strings.Contains(w2.logs.String(), "event=refund.record_failed") || !strings.Contains(w2.logs.String(), "write failed") {
		t.Fatalf("失败态落库日志异常: %s", w2.logs.String())
	}
}

func TestRunRefundWatchdog_SkipMockAndNilGateway(t *testing.T) {
	ctx := context.Background()
	w := newWatchdogFixture(t)
	w.f.uc.options.SkipMockWatchdog = true
	res, err := w.f.uc.RunRefundWatchdog(ctx, time.Now().UTC(), 10*time.Minute, 100)
	if err != nil || res.Checked != 0 {
		t.Fatalf("mock 跳过应直接返回空结果: res=%+v err=%v", res, err)
	}
	if len(w.f.gateway.queryRefundCalls) != 0 {
		t.Fatalf("mock 跳过不应调用查退款: %+v", w.f.gateway.queryRefundCalls)
	}

	w2 := newWatchdogFixture(t)
	w2.f.uc.gateway = nil
	_, err = w2.f.uc.RunRefundWatchdog(ctx, time.Now().UTC(), 10*time.Minute, 100)
	requireRefundReason(t, err, "REFUND_GATEWAY_FAILED")
}
