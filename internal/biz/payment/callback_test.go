package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	paymentv1 "github.com/welcomemonth/uwum-elite/api/payment/v1"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

func payNotifyEnvelope(t *testing.T, data *wechatpay.PayNotifyData) *wechatpay.NotifyEnvelope {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return &wechatpay.NotifyEnvelope{
		EventType: "TRANSACTION.SUCCESS",
		Resource:  raw,
	}
}

func attachLogger(uc *PaymentUsecase) *bytes.Buffer {
	buf := &bytes.Buffer{}
	uc.logger = slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return buf
}

func TestHandleWechatPayNotify_SuccessSettlesAndLogs(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	buf := attachLogger(f.uc)
	const txID = "42000099001"
	f.gateway.notifyEnvelope = payNotifyEnvelope(t, &wechatpay.PayNotifyData{
		AppID: "app", MchID: "mch", OutTradeNo: f.orderNo, TransactionID: txID,
		TradeState: wechatpay.TradeStateSuccess,
		Amount:     &wechatpay.NotifyAmount{Total: 98000, Currency: "CNY"},
	})
	res, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{"X-Test": {"1"}}, []byte(`{"raw":"callback"}`))
	if err != nil {
		t.Fatalf("回调处理失败: %v", err)
	}
	if !res.Settled || res.Closed || res.Duplicate || res.OrderNo != f.orderNo || res.TransactionID != txID {
		t.Fatalf("回调结果异常: %+v", res)
	}
	if f.orders.items[f.orderID].Status != orderbiz.StatusPaid {
		t.Fatalf("订单应置为 paid: %+v", f.orders.items[f.orderID])
	}
	payments, _ := f.uc.ListPayments(context.Background())
	if len(payments) != 1 || payments[0].Status != StatusSuccess || payments[0].TransactionID == nil ||
		*payments[0].TransactionID != txID || payments[0].Amount != 98000 ||
		payments[0].RawCallback == nil || *payments[0].RawCallback != `{"raw":"callback"}` ||
		payments[0].NotifiedAt == nil {
		t.Fatalf("支付流水落库异常: %+v", payments)
	}
	logs := buf.String()
	if !strings.Contains(logs, "event=payment.settled") || !strings.Contains(logs, "source=callback") ||
		!strings.Contains(logs, "transaction_id="+txID) {
		t.Fatalf("缺少 payment.settled 事件日志: %s", logs)
	}
}

func TestHandleWechatPayNotify_RejectsInvalidSignature(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	buf := attachLogger(f.uc)
	f.gateway.notifyErr = wechatpay.ErrInvalidSignature
	_, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{}, []byte(`{}`))
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_NOTIFY_REJECTED.String())
	if f.gateway.notifyCalls != 1 {
		t.Fatalf("应调用网关验签 1 次，实际=%d", f.gateway.notifyCalls)
	}
	if !strings.Contains(buf.String(), "event=payment.notify_rejected") {
		t.Fatalf("应输出 payment.notify_rejected 日志: %s", buf.String())
	}
	if len(f.orders.items[f.orderID].Items) == 0 || f.orders.items[f.orderID].Status != orderbiz.StatusPendingPayment {
		t.Fatalf("验签失败不应改变订单状态: %+v", f.orders.items[f.orderID])
	}
}

func TestHandleWechatPayNotify_AmountMismatchRejected(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	buf := attachLogger(f.uc)
	const txID = "42000099002"
	f.gateway.notifyEnvelope = payNotifyEnvelope(t, &wechatpay.PayNotifyData{
		OutTradeNo: f.orderNo, TransactionID: txID, TradeState: wechatpay.TradeStateSuccess,
		Amount: &wechatpay.NotifyAmount{Total: 97000, Currency: "CNY"},
	})
	_, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{}, []byte(`{}`))
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_AMOUNT_MISMATCH.String())
	if f.orders.items[f.orderID].Status != orderbiz.StatusPendingPayment {
		t.Fatalf("金额不一致不应改变订单状态: %+v", f.orders.items[f.orderID])
	}
	if payments, _ := f.uc.ListPayments(context.Background()); len(payments) != 0 {
		t.Fatalf("金额不一致不应写入支付流水: %+v", payments)
	}
	if !strings.Contains(buf.String(), "event=payment.amount_mismatch") {
		t.Fatalf("应输出 payment.amount_mismatch 日志: %s", buf.String())
	}
}

func TestHandleWechatPayNotify_DuplicateTransactionID(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	buf := attachLogger(f.uc)
	const txID = "42000099003"
	f.gateway.notifyEnvelope = payNotifyEnvelope(t, &wechatpay.PayNotifyData{
		OutTradeNo: f.orderNo, TransactionID: txID, TradeState: wechatpay.TradeStateSuccess,
		Amount: &wechatpay.NotifyAmount{Total: 98000, Currency: "CNY"},
	})
	first, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{}, []byte(`{}`))
	if err != nil || !first.Settled || first.Duplicate {
		t.Fatalf("首次回调异常: res=%+v err=%v", first, err)
	}
	second, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{}, []byte(`{}`))
	if err != nil || !second.Duplicate || second.Settled {
		t.Fatalf("重复回调应幂等返回 duplicate: res=%+v err=%v", second, err)
	}
	payments, _ := f.uc.ListPayments(context.Background())
	if len(payments) != 1 {
		t.Fatalf("重复回调不应新增流水: %d", len(payments))
	}
	if n := strings.Count(buf.String(), "event=payment.settled"); n != 1 {
		t.Fatalf("重复回调不应重复输出 payment.settled，实际 %d 次", n)
	}
}

func TestHandleWechatPayNotify_ClosedAndFailedCancelOrder(t *testing.T) {
	for _, tc := range []struct {
		tradeState string
		wantStatus string
	}{
		{wechatpay.TradeStateClosed, StatusClosed},
		{wechatpay.TradeStateRevoked, StatusClosed},
		{wechatpay.TradeStatePayError, StatusFailed},
	} {
		t.Run(tc.tradeState, func(t *testing.T) {
			f := newPrepayFixture(orderbiz.StatusPendingPayment)
			txID := "4200009900" + tc.tradeState
			f.gateway.notifyEnvelope = payNotifyEnvelope(t, &wechatpay.PayNotifyData{
				OutTradeNo: f.orderNo, TransactionID: txID, TradeState: tc.tradeState,
				Amount: &wechatpay.NotifyAmount{Total: 98000, Currency: "CNY"},
			})
			res, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{}, []byte(`{"closed":true}`))
			if err != nil {
				t.Fatalf("关闭/失败回调处理失败: %v", err)
			}
			if !res.Closed || res.Settled || res.Duplicate {
				t.Fatalf("回调结果异常: %+v", res)
			}
			stored := f.orders.items[f.orderID]
			if stored.Status != orderbiz.StatusCanceled || stored.CancelReason == nil ||
				*stored.CancelReason != orderbiz.CancelReasonPayFailed {
				t.Fatalf("订单应取消并记录 pay_failed: %+v", stored)
			}
			payments, _ := f.uc.ListPayments(context.Background())
			if len(payments) != 1 || payments[0].Status != tc.wantStatus ||
				payments[0].RawCallback == nil || *payments[0].RawCallback != `{"closed":true}` {
				t.Fatalf("关闭/失败流水异常: %+v", payments)
			}
		})
	}
}

func TestHandleWechatPayNotify_NotPayNoChange(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	f.gateway.notifyEnvelope = payNotifyEnvelope(t, &wechatpay.PayNotifyData{
		OutTradeNo: f.orderNo, TransactionID: "42000099009", TradeState: wechatpay.TradeStateNotPay,
	})
	res, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{}, []byte(`{}`))
	if err != nil || res.Settled || res.Closed || res.Duplicate {
		t.Fatalf("NOTPAY 回调应仅确认收到: res=%+v err=%v", res, err)
	}
	if f.orders.items[f.orderID].Status != orderbiz.StatusPendingPayment {
		t.Fatalf("NOTPAY 不应改变订单状态: %+v", f.orders.items[f.orderID])
	}
	if payments, _ := f.uc.ListPayments(context.Background()); len(payments) != 0 {
		t.Fatalf("NOTPAY 不应写入流水: %+v", payments)
	}
}

func TestHandleWechatPayNotify_SignedEncryptedMockGateway(t *testing.T) {
	// 使用真实 MockGateway 构造签名加密回调，完整验证 RSA 验签 + AES-GCM 解密 + 结账链路
	mockGW := wechatpay.NewMockGateway(&wechatpay.Config{
		AppID: "wx-test-appid", MchID: "mch-test", APIv3Key: "0123456789abcdef0123456789abcdef",
	})
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	f.orders.items[f.orderID].OrderNo = "20270101093000990099"
	f.orders.items[f.orderID].Amount = 98000
	f.uc.gateway = mockGW
	f.orders.items[f.orderID].OrderNo = "20270101093000990099"
	txID := "42000099099"
	signed, err := mockGW.BuildPayNotify(&wechatpay.PayNotifyData{
		OutTradeNo: f.orders.items[f.orderID].OrderNo, TransactionID: txID,
		TradeState: wechatpay.TradeStateSuccess,
		Amount:     &wechatpay.NotifyAmount{Total: 98000, Currency: "CNY"},
	})
	if err != nil {
		t.Fatalf("构造签名回调失败: %v", err)
	}
	res, err := f.uc.HandleWechatPayNotify(context.Background(), signed.Headers, signed.Body)
	if err != nil {
		t.Fatalf("签名加密回调处理失败: %v", err)
	}
	if !res.Settled || res.TransactionID != txID {
		t.Fatalf("签名加密回调结果异常: %+v", res)
	}
	// 篡改签名请求头应验签失败
	badHeaders := signed.Headers.Clone()
	badHeaders.Set(wechatpay.HeaderSignature, "aW52YWxpZA==")
	// 使用新订单避免幂等命中
	f2 := newPrepayFixture(orderbiz.StatusPendingPayment)
	f2.orders.items[f2.orderID].OrderNo = "20270101093000990098"
	f2.uc.gateway = mockGW
	if _, err := f2.uc.HandleWechatPayNotify(context.Background(), badHeaders, signed.Body); err == nil {
		t.Fatal("篡改签名应拒绝")
	} else {
		requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_NOTIFY_REJECTED.String())
	}
}

func TestHandleWechatPayNotify_SuccessOnCanceledOrderRejected(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusCanceled)
	const txID = "42000099100"
	f.gateway.notifyEnvelope = payNotifyEnvelope(t, &wechatpay.PayNotifyData{
		OutTradeNo: f.orderNo, TransactionID: txID, TradeState: wechatpay.TradeStateSuccess,
		Amount: &wechatpay.NotifyAmount{Total: 98000, Currency: "CNY"},
	})
	_, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{}, []byte(`{}`))
	requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_STATUS.String())
	if payments, _ := f.uc.ListPayments(context.Background()); len(payments) != 0 {
		t.Fatalf("已取消订单收到支付成功不应结账: %+v", payments)
	}
}

func TestHandleWechatPayNotify_ClosedCallbackOnPaidOrderRejected(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPaid)
	f.gateway.notifyEnvelope = payNotifyEnvelope(t, &wechatpay.PayNotifyData{
		OutTradeNo: f.orderNo, TransactionID: "42000099101", TradeState: wechatpay.TradeStateClosed,
		Amount: &wechatpay.NotifyAmount{Total: 98000, Currency: "CNY"},
	})
	_, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{}, []byte(`{}`))
	requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_STATUS.String())
}

func TestHandleWechatPayNotify_RejectsMissingFields(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	f.gateway.notifyEnvelope = payNotifyEnvelope(t, &wechatpay.PayNotifyData{
		OutTradeNo: f.orderNo, TradeState: wechatpay.TradeStateSuccess,
	})
	_, err := f.uc.HandleWechatPayNotify(context.Background(), http.Header{}, []byte(`{}`))
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_NOTIFY_REJECTED.String())
}
