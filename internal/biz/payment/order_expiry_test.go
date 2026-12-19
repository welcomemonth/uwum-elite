package payment

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

type expiryFixture struct {
	uc       *PaymentUsecase
	repo     *fakePaymentRepo
	orders   *fakeOrderRepo
	gateway  *fakeGateway
	recorder *fakeAuditRecorder
	logs     *bytes.Buffer
}

func newExpiryFixture() *expiryFixture {
	orders := &fakeOrderRepo{items: make(map[uuid.UUID]*orderbiz.Order)}
	repo := newFakePaymentRepo()
	repo.orders = orders
	gw := &fakeGateway{queryResults: make(map[string]*wechatpay.OrderQueryResult), queryErrors: make(map[string]error)}
	recorder := &fakeAuditRecorder{}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	uc := NewPaymentUsecase(repo, orders, gw, nil, PrepayOptions{}, recorder, logger)
	return &expiryFixture{uc: uc, repo: repo, orders: orders, gateway: gw, recorder: recorder, logs: &logs}
}

func addPendingOrder(f *expiryFixture, orderNo string, amount int64, expireAt time.Time, regID uuid.UUID) uuid.UUID {
	id := uuid.New()
	f.orders.items[id] = &orderbiz.Order{
		ID: id, OrderNo: orderNo, Source: orderbiz.SourceManual,
		Status: orderbiz.StatusPendingPayment, Amount: amount, ExpireAt: &expireAt,
		CreatedAt: expireAt.Add(-15 * time.Minute),
		Items: []*orderbiz.OrderItem{{
			ID: uuid.New(), OrderID: id, ItemType: orderbiz.ItemTypeRegistrationFee,
			RefID: &regID, NameSnapshot: "报名费", UnitPrice: amount, Quantity: 1, Amount: amount,
		}},
	}
	return id
}

func TestSweepExpiredOrders_MixedStates(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	expired := now.Add(-time.Minute)
	f := newExpiryFixture()

	regNotPay, regSuccess, regClosed, regNotExist := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	idNotPay := addPendingOrder(f, "ORD-NOTPAY", 1000, expired, regNotPay)
	idSuccess := addPendingOrder(f, "ORD-SUCCESS", 2000, expired, regSuccess)
	idClosed := addPendingOrder(f, "ORD-CLOSED", 1000, expired, regClosed)
	idNotExist := addPendingOrder(f, "ORD-NOTEXIST", 1000, expired, regNotExist)
	idQueryErr := addPendingOrder(f, "ORD-QUERYERR", 1000, expired, uuid.New())
	idUserPaying := addPendingOrder(f, "ORD-USERPAYING", 1000, expired, uuid.New())
	idMismatch := addPendingOrder(f, "ORD-MISMATCH", 1000, expired, uuid.New())

	f.gateway.queryResults["ORD-NOTPAY"] = &wechatpay.OrderQueryResult{OutTradeNo: "ORD-NOTPAY", TradeState: wechatpay.TradeStateNotPay}
	f.gateway.queryResults["ORD-SUCCESS"] = &wechatpay.OrderQueryResult{
		OutTradeNo: "ORD-SUCCESS", TradeState: wechatpay.TradeStateSuccess, TransactionID: "4200011701",
		AmountTotal: 2000, PayerOpenID: "openid-1", TradeStateDesc: "支付成功",
	}
	f.gateway.queryResults["ORD-CLOSED"] = &wechatpay.OrderQueryResult{OutTradeNo: "ORD-CLOSED", TradeState: wechatpay.TradeStateClosed, AmountTotal: 1000}
	f.gateway.queryErrors["ORD-NOTEXIST"] = &wechatpay.APIError{Code: wechatpay.APIErrorCodeOrderNotFound, Message: "订单不存在", HTTPStatus: 404}
	f.gateway.queryErrors["ORD-QUERYERR"] = &wechatpay.APIError{Code: "SYSTEM_ERROR", Message: "系统繁忙", HTTPStatus: 500}
	f.gateway.queryResults["ORD-USERPAYING"] = &wechatpay.OrderQueryResult{OutTradeNo: "ORD-USERPAYING", TradeState: wechatpay.TradeStatePaying, AmountTotal: 1000}
	f.gateway.queryResults["ORD-MISMATCH"] = &wechatpay.OrderQueryResult{
		OutTradeNo: "ORD-MISMATCH", TradeState: wechatpay.TradeStateSuccess, TransactionID: "4200011702", AmountTotal: 999,
	}

	res, err := f.uc.SweepExpiredOrders(ctx, now, 100)
	if err != nil {
		t.Fatalf("SweepExpiredOrders 返回错误: %v", err)
	}
	if res.Checked != 7 || res.Settled != 1 || res.Canceled != 3 || res.Skipped != 3 {
		t.Fatalf("统计结果异常: %+v", res)
	}

	// 未支付/失败终态/微信侧不存在 -> 取消并释放报名单
	for _, tc := range []struct {
		id     uuid.UUID
		reason string
		reg    uuid.UUID
	}{
		{idNotPay, orderbiz.CancelReasonSystem, regNotPay},
		{idClosed, orderbiz.CancelReasonPayFailed, regClosed},
		{idNotExist, orderbiz.CancelReasonSystem, regNotExist},
	} {
		o := f.orders.items[tc.id]
		if o.Status != orderbiz.StatusCanceled || o.CancelReason == nil || *o.CancelReason != tc.reason {
			t.Fatalf("订单应取消且原因=%s: %+v", tc.reason, o)
		}
		regs := f.orders.canceledRegs[tc.id]
		if len(regs) != 1 || regs[0] != tc.reg {
			t.Fatalf("应释放关联报名单 %s: %+v", tc.reg, regs)
		}
	}
	// 成功补结账
	if o := f.orders.items[idSuccess]; o.Status != orderbiz.StatusPaid || o.PaidAt == nil {
		t.Fatalf("查单成功订单应补结账: %+v", o)
	}
	if _, err := f.repo.FindByTransactionID(ctx, "4200011701"); err != nil {
		t.Fatalf("补结账应写入支付流水: %v", err)
	}
	// 查询失败/中间态/金额不一致：保持待支付，不取消
	for _, id := range []uuid.UUID{idQueryErr, idUserPaying, idMismatch} {
		if o := f.orders.items[id]; o.Status != orderbiz.StatusPendingPayment || o.CancelReason != nil {
			t.Fatalf("跳过的订单应保持待支付: %+v", o)
		}
	}

	// 审计：3 条系统取消（admin_id 为空，含取消原因与报名单列表）
	cancelAudits := make([]audit.Entry, 0)
	for _, e := range f.recorder.entries {
		if e.Action == audit.ActionOrderCancel {
			cancelAudits = append(cancelAudits, e)
		}
	}
	if len(cancelAudits) != 3 {
		t.Fatalf("应写入 3 条取消审计，实际=%d: %+v", len(cancelAudits), cancelAudits)
	}
	for _, e := range cancelAudits {
		if e.AdminID != nil || e.TargetType != "order" {
			t.Fatalf("系统取消审计异常: %+v", e)
		}
		d, ok := e.Detail.(map[string]any)
		if !ok {
			t.Fatalf("审计 detail 类型异常: %T", e.Detail)
		}
		after := d["after"].(map[string]any)
		if after["status"] != string(orderbiz.StatusCanceled) ||
			!(after["cancel_reason"] == orderbiz.CancelReasonSystem || after["cancel_reason"] == orderbiz.CancelReasonPayFailed) {
			t.Fatalf("取消审计 detail 异常: %+v", after)
		}
	}

	// 事件日志
	out := f.logs.String()
	for _, want := range []string{
		"event=order_expiry.swept", "checked=7", "canceled=3", "settled=1", "skipped=3",
		"event=order.expire_check_failed", "order_no=ORD-QUERYERR",
		"event=payment.settled", "transaction_id=4200011701", "source=query",
		"event=order.canceled",
		"event=payment.amount_mismatch", "order_no=ORD-MISMATCH",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("事件日志缺少 %q:\n%s", want, out)
		}
	}
}

func TestSweepExpiredOrders_NoExpiredOrdersNoLog(t *testing.T) {
	f := newExpiryFixture()
	res, err := f.uc.SweepExpiredOrders(context.Background(), time.Now().UTC(), 100)
	if err != nil || res.Checked != 0 || res.Settled != 0 || res.Canceled != 0 || res.Skipped != 0 {
		t.Fatalf("无过期订单结果异常: res=%+v err=%v", res, err)
	}
	if strings.Contains(f.logs.String(), "order_expiry.swept") {
		t.Fatalf("无过期订单不应输出 order_expiry.swept: %s", f.logs.String())
	}
}

func TestSweepExpiredOrders_NilGatewaySkipsCancel(t *testing.T) {
	now := time.Now().UTC()
	f := newExpiryFixture()
	f.uc.gateway = nil
	regID := uuid.New()
	id := addPendingOrder(f, "ORD-NOGW", 1000, now.Add(-time.Minute), regID)
	res, err := f.uc.SweepExpiredOrders(context.Background(), now, 100)
	if err != nil || res.Checked != 1 || res.Skipped != 1 || res.Canceled != 0 {
		t.Fatalf("无网关结果异常: res=%+v err=%v", res, err)
	}
	if o := f.orders.items[id]; o.Status != orderbiz.StatusPendingPayment {
		t.Fatalf("无网关时不应取消订单: %+v", o)
	}
	if !strings.Contains(f.logs.String(), "order.expire_check_failed") {
		t.Fatalf("应记录查单失败日志: %s", f.logs.String())
	}
}
