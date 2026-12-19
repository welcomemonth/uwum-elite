package payment

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	paymentv1 "github.com/welcomemonth/uwum-elite/api/payment/v1"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// fakeGateway 是可编程的 PaymentGateway 测试替身。
type fakeGateway struct {
	mu              sync.Mutex
	prepayCalls     int
	prepayRequests  []*wechatpay.PrepayRequest
	prepayResp      *wechatpay.PrepayResponse
	prepayErr       error
	payParamsCalls  int
	payParamsIDs    []string
	payParamsResp   *wechatpay.PayParams
	payParamsErr    error
	queryCalls      int
	queryOutTradeNo []string
	queryResult     *wechatpay.OrderQueryResult
	queryErr        error
	queryResults    map[string]*wechatpay.OrderQueryResult
	queryErrors     map[string]error
	notifyEnvelope  *wechatpay.NotifyEnvelope
	notifyErr       error
	notifyCalls     int
}

func (g *fakeGateway) Prepay(_ context.Context, req *wechatpay.PrepayRequest) (*wechatpay.PrepayResponse, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.prepayCalls++
	cp := *req
	g.prepayRequests = append(g.prepayRequests, &cp)
	if g.prepayErr != nil {
		return nil, g.prepayErr
	}
	if g.prepayResp != nil {
		return g.prepayResp, nil
	}
	prepayID := "wx-prepay-" + req.OutTradeNo
	return &wechatpay.PrepayResponse{
		PrepayID: prepayID,
		PayParams: &wechatpay.PayParams{
			AppID: "app-1", TimeStamp: "1767221400", NonceStr: "nonce-1",
			Package: "prepay_id=" + prepayID, SignType: "RSA", PaySign: "SIGN",
		},
	}, nil
}

func (g *fakeGateway) PayParams(_ context.Context, prepayID string) (*wechatpay.PayParams, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.payParamsCalls++
	g.payParamsIDs = append(g.payParamsIDs, prepayID)
	if g.payParamsErr != nil {
		return nil, g.payParamsErr
	}
	if g.payParamsResp != nil {
		cp := *g.payParamsResp
		return &cp, nil
	}
	return &wechatpay.PayParams{
		AppID: "app-1", TimeStamp: "1767221400", NonceStr: "nonce-" + prepayID,
		Package: "prepay_id=" + prepayID, SignType: "RSA", PaySign: "SIGN",
	}, nil
}

func (g *fakeGateway) QueryOrder(_ context.Context, outTradeNo string) (*wechatpay.OrderQueryResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.queryCalls++
	g.queryOutTradeNo = append(g.queryOutTradeNo, outTradeNo)
	if g.queryErrors != nil {
		if err, ok := g.queryErrors[outTradeNo]; ok {
			return nil, err
		}
	}
	if g.queryErr != nil {
		return nil, g.queryErr
	}
	if g.queryResults != nil {
		if res, ok := g.queryResults[outTradeNo]; ok {
			cp := *res
			return &cp, nil
		}
	}
	if g.queryResult != nil {
		cp := *g.queryResult
		return &cp, nil
	}
	return &wechatpay.OrderQueryResult{OutTradeNo: outTradeNo, TradeState: wechatpay.TradeStateNotPay}, nil
}

func (g *fakeGateway) CloseOrder(context.Context, string) error { return nil }

func (g *fakeGateway) VerifyAndDecryptNotify(_ http.Header, _ []byte) (*wechatpay.NotifyEnvelope, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.notifyCalls++
	if g.notifyErr != nil {
		return nil, g.notifyErr
	}
	if g.notifyEnvelope != nil {
		cp := *g.notifyEnvelope
		return &cp, nil
	}
	return nil, nil
}

// fakePayerResolver 返回固定 openid 或错误。
type fakePayerResolver struct {
	mu      sync.Mutex
	openID  string
	err     error
	calls   int
	lastErr error
}

func (r *fakePayerResolver) ResolveOrderOpenID(_ context.Context, o *orderbiz.Order) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.err != nil {
		return "", r.err
	}
	if o != nil {
		r.lastErr = nil
	}
	return r.openID, nil
}

// fakeAuditRecorder 记录审计条目。
type fakeAuditRecorder struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (r *fakeAuditRecorder) Record(_ context.Context, e audit.Entry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
	return nil
}

func (r *fakeAuditRecorder) actions() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.entries))
	for _, e := range r.entries {
		out = append(out, e.Action)
	}
	return out
}

type prepayFixture struct {
	uc       *PaymentUsecase
	orders   *fakeOrderRepo
	gateway  *fakeGateway
	payer    *fakePayerResolver
	recorder *fakeAuditRecorder
	orderID  uuid.UUID
	orderNo  string
}

func newPrepayFixture(status orderbiz.OrderStatus) *prepayFixture {
	orders := &fakeOrderRepo{items: make(map[uuid.UUID]*orderbiz.Order)}
	orderID := uuid.New()
	userID := uuid.New()
	orderNo := "20270101093000990001"
	expireAt := time.Now().UTC().Add(15 * time.Minute)
	orders.items[orderID] = &orderbiz.Order{
		ID:       orderID,
		OrderNo:  orderNo,
		UserID:   &userID,
		Source:   orderbiz.SourceMiniapp,
		Status:   status,
		Amount:   98000,
		ExpireAt: &expireAt,
		Items: []*orderbiz.OrderItem{
			{ItemType: orderbiz.ItemTypeRegistrationFee, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
		},
	}
	gw := &fakeGateway{}
	payer := &fakePayerResolver{openID: "openid-1"}
	rec := &fakeAuditRecorder{}
	paymentRepo := newFakePaymentRepo()
	paymentRepo.orders = orders
	uc := NewPaymentUsecase(paymentRepo, orders, gw, payer, PrepayOptions{NotifyURL: "https://api.test/pay/notify", AllowMockNotify: true}, rec, nil)
	return &prepayFixture{uc: uc, orders: orders, gateway: gw, payer: payer, recorder: rec, orderID: orderID, orderNo: orderNo}
}

func TestPrepayOrder_FirstCallPersistsPrepayID(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	expire := *f.orders.items[f.orderID].ExpireAt

	got, err := f.uc.PrepayOrder(context.Background(), f.orderID, "req-1")
	if err != nil {
		t.Fatalf("预下单失败: %v", err)
	}
	if got.OrderID != f.orderID || got.OrderNo != f.orderNo {
		t.Fatalf("返回值订单信息异常: %+v", got)
	}
	if got.Reused {
		t.Fatal("首次预下单不应标记为复用")
	}
	if got.PrepayID == "" || !strings.HasPrefix(got.PrepayID, "wx-prepay-") {
		t.Fatalf("prepay_id 异常: %q", got.PrepayID)
	}
	if got.PayParams == nil || got.PayParams.Package != "prepay_id="+got.PrepayID {
		t.Fatalf("调起支付参数异常: %+v", got.PayParams)
	}
	if f.gateway.prepayCalls != 1 {
		t.Fatalf("网关预下单应调用 1 次，实际=%d", f.gateway.prepayCalls)
	}
	req := f.gateway.prepayRequests[0]
	if req.OutTradeNo != f.orderNo {
		t.Fatalf("out_trade_no 应使用订单号 %s，实际=%s", f.orderNo, req.OutTradeNo)
	}
	if req.Amount != 98000 || req.OpenID != "openid-1" {
		t.Fatalf("金额/openid 异常: %+v", req)
	}
	if !strings.Contains(req.Description, "报名费") {
		t.Fatalf("description 应包含订单名称: %q", req.Description)
	}
	if req.NotifyURL != "https://api.test/pay/notify" {
		t.Fatalf("notify_url 异常: %q", req.NotifyURL)
	}
	if !req.TimeExpire.Equal(expire) {
		t.Fatalf("time_expire 应取订单 expire_at=%v，实际=%v", expire, req.TimeExpire)
	}
	// 持久化到订单
	stored := f.orders.items[f.orderID]
	if stored.PrepayID == nil || *stored.PrepayID != got.PrepayID {
		t.Fatalf("prepay_id 未持久化到订单: %+v", stored.PrepayID)
	}
	// 审计
	actions := f.recorder.actions()
	if len(actions) != 1 || actions[0] != audit.ActionPaymentPrepay {
		t.Fatalf("应写入一次预下单审计，实际=%v", actions)
	}
}

func TestPrepayOrder_ReusesPersistedPrepayID(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	existing := "wx-prepay-existing"
	f.orders.items[f.orderID].PrepayID = &existing

	first, err := f.uc.PrepayOrder(context.Background(), f.orderID, "req-1")
	if err != nil {
		t.Fatalf("复用预下单失败: %v", err)
	}
	second, err := f.uc.PrepayOrder(context.Background(), f.orderID, "req-1")
	if err != nil {
		t.Fatalf("重复预下单失败: %v", err)
	}
	if first.PrepayID != existing || second.PrepayID != existing {
		t.Fatalf("应复用已有 prepay_id=%s，实际=%s/%s", existing, first.PrepayID, second.PrepayID)
	}
	if !first.Reused || !second.Reused {
		t.Fatalf("复用场景应返回 reused=true: %v/%v", first.Reused, second.Reused)
	}
	if f.gateway.prepayCalls != 0 {
		t.Fatalf("复用场景不应再次向微信下单，实际=%d", f.gateway.prepayCalls)
	}
	if f.gateway.payParamsCalls != 2 {
		t.Fatalf("每次复用都应重新生成支付参数，实际=%d", f.gateway.payParamsCalls)
	}
	for _, id := range f.gateway.payParamsIDs {
		if id != existing {
			t.Fatalf("PayParams 应使用已有 prepay_id，实际=%s", id)
		}
	}
	if len(f.recorder.actions()) != 0 {
		t.Fatalf("复用不应产生写审计: %v", f.recorder.actions())
	}
}

func TestPrepayOrder_RequestIDIdempotent(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)

	first, err := f.uc.PrepayOrder(context.Background(), f.orderID, "same-request")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f.uc.PrepayOrder(context.Background(), f.orderID, "same-request")
	if err != nil {
		t.Fatal(err)
	}
	if first.PrepayID != second.PrepayID || first.OrderNo != second.OrderNo {
		t.Fatalf("相同请求 ID 应返回一致结果: %+v vs %+v", first, second)
	}
	if f.gateway.prepayCalls != 1 {
		t.Fatalf("幂等请求不应重复下单，实际=%d", f.gateway.prepayCalls)
	}
	if second.Reused != true {
		t.Fatal("幂等重放应标记 reused=true")
	}
}

func TestPrepayOrder_ExpiredCancelsWhenWechatNotPaid(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	regID := uuid.New()
	f.orders.items[f.orderID].Items = []*orderbiz.OrderItem{
		{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regID, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
	}
	past := time.Now().UTC().Add(-time.Minute)
	f.orders.items[f.orderID].ExpireAt = &past
	f.gateway.queryResult = &wechatpay.OrderQueryResult{OutTradeNo: f.orderNo, TradeState: wechatpay.TradeStateNotPay}

	_, err := f.uc.PrepayOrder(context.Background(), f.orderID, "req-expired")
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_ORDER_EXPIRED.String())
	if f.gateway.prepayCalls != 0 {
		t.Fatalf("过期订单不应向微信下单，实际=%d", f.gateway.prepayCalls)
	}
	if f.gateway.queryCalls != 1 {
		t.Fatalf("过期订单应先向微信查单，实际=%d", f.gateway.queryCalls)
	}
	stored := f.orders.items[f.orderID]
	if stored.Status != orderbiz.StatusCanceled {
		t.Fatalf("未支付过期订单应取消，实际状态=%s", stored.Status)
	}
	if stored.CancelReason == nil || *stored.CancelReason != orderbiz.CancelReasonSystem {
		t.Fatalf("过期取消失败原因应为 system，实际=%v", stored.CancelReason)
	}
	if stored.CanceledAt == nil {
		t.Fatal("过期取消应记录 canceled_at")
	}
	if regs := f.orders.canceledRegs[f.orderID]; len(regs) != 1 || regs[0] != regID {
		t.Fatalf("过期取消应同步取消关联报名单: %v", regs)
	}
	entries := f.recorder.entries
	if len(entries) != 1 || entries[0].Action != audit.ActionOrderCancel || entries[0].TargetID != f.orderID.String() {
		t.Fatalf("过期取消应写订单取消审计: %+v", entries)
	}
	detail, ok := entries[0].Detail.(map[string]any)
	if !ok {
		t.Fatalf("审计详情结构异常: %+v", entries[0].Detail)
	}
	after, ok := detail["after"].(map[string]any)
	if !ok || after["cancel_reason"] != orderbiz.CancelReasonSystem {
		t.Fatalf("审计详情应包含取消原因: %+v", detail)
	}
	if ids, ok := after["canceled_registration_ids"].([]string); !ok || len(ids) != 1 || ids[0] != regID.String() {
		t.Fatalf("审计详情应包含被取消报名单 ID: %+v", after)
	}

	// 重复调用（订单已取消）由 PrepayOrder 状态校验直接拒绝，不重复取消/释放
	_, err = f.uc.PrepayOrder(context.Background(), f.orderID, "req-expired-again")
	requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_STATUS.String())
}

func TestPrepayOrder_ExpiredButWechatPaidDoesNotCancel(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	past := time.Now().UTC().Add(-time.Minute)
	f.orders.items[f.orderID].ExpireAt = &past
	f.gateway.queryResult = &wechatpay.OrderQueryResult{
		OutTradeNo: f.orderNo, TradeState: wechatpay.TradeStateSuccess,
		TransactionID: "4200000001", AmountTotal: 98000,
	}

	_, err := f.uc.PrepayOrder(context.Background(), f.orderID, "req-expired-paid")
	requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_STATUS.String())
	stored := f.orders.items[f.orderID]
	if stored.Status != orderbiz.StatusPendingPayment {
		t.Fatalf("微信已支付的过期订单不应被直接取消，实际状态=%s", stored.Status)
	}
	if f.gateway.prepayCalls != 0 {
		t.Fatalf("不应重新下单，实际=%d", f.gateway.prepayCalls)
	}
}

func TestPrepayOrder_RejectsInvalidStatusAndMissingOrder(t *testing.T) {
	for _, status := range []orderbiz.OrderStatus{orderbiz.StatusPaid, orderbiz.StatusCanceled, orderbiz.StatusRefunded} {
		f := newPrepayFixture(status)
		_, err := f.uc.PrepayOrder(context.Background(), f.orderID, "req")
		requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_STATUS.String())
		if f.gateway.prepayCalls != 0 {
			t.Fatalf("状态 %s 不应调用网关", status)
		}
	}
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	_, err := f.uc.PrepayOrder(context.Background(), uuid.New(), "req")
	requirePaymentReason(t, err, orderbiz.ErrOrderNotFound.Reason)

	_, err = f.uc.PrepayOrder(context.Background(), uuid.Nil, "req")
	requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_PARAMETER.String())
}

func TestPrepayOrder_ValidationAndGatewayErrors(t *testing.T) {
	// openid 缺失
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	f.payer.err = ErrPaymentOpenIDMissing
	_, err := f.uc.PrepayOrder(context.Background(), f.orderID, "")
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_OPENID_MISSING.String())

	// 金额为 0
	f = newPrepayFixture(orderbiz.StatusPendingPayment)
	f.orders.items[f.orderID].Amount = 0
	_, err = f.uc.PrepayOrder(context.Background(), f.orderID, "")
	requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_PARAMETER.String())

	// 网关预下单失败
	f = newPrepayFixture(orderbiz.StatusPendingPayment)
	f.gateway.prepayErr = &wechatpay.APIError{Code: wechatpay.APIErrorCodeParamError, Message: "金额校验失败"}
	_, err = f.uc.PrepayOrder(context.Background(), f.orderID, "")
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String())
	if f.orders.items[f.orderID].PrepayID != nil {
		t.Fatal("网关失败不应持久化 prepay_id")
	}

	// 网关 PayParams 失败（复用路径）
	f = newPrepayFixture(orderbiz.StatusPendingPayment)
	existing := "wx-prepay-existing"
	f.orders.items[f.orderID].PrepayID = &existing
	f.gateway.payParamsErr = fmt.Errorf("sign error")
	_, err = f.uc.PrepayOrder(context.Background(), f.orderID, "")
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String())
}

func TestPrepayOrder_ConcurrentPersistUsesWinnerPrepayID(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	// 模拟跨实例并发：网关返回的 prepay_id 未写入，订单已有其他 prepay_id
	winner := "wx-prepay-winner"
	f.orders.setPrepayHook = func(string) (string, bool, error) { return winner, false, nil }

	got, err := f.uc.PrepayOrder(context.Background(), f.orderID, "req-race")
	if err != nil {
		t.Fatalf("并发预下单失败: %v", err)
	}
	if got.PrepayID != winner {
		t.Fatalf("应采用已持久化的 prepay_id=%s，实际=%s", winner, got.PrepayID)
	}
	if !got.Reused {
		t.Fatal("并发被抢先时应标记 reused=true")
	}
	if f.gateway.payParamsCalls != 1 || f.gateway.payParamsIDs[0] != winner {
		t.Fatalf("应按获胜 prepay_id 重新生成参数: %v", f.gateway.payParamsIDs)
	}
}

func TestPrepayOrder_ConcurrentCallsPrepayOnce(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	const n = 5
	var wg sync.WaitGroup
	results := make([]*PrepayResult, n)
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = f.uc.PrepayOrder(context.Background(), f.orderID, "concurrent")
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("并发预下单[%d]失败: %v", i, errs[i])
		}
		if results[i].PrepayID != results[0].PrepayID {
			t.Fatalf("并发预下单 prepay_id 不一致: %+v", results)
		}
	}
	if f.gateway.prepayCalls != 1 {
		t.Fatalf("并发预下单网关只应调用一次，实际=%d", f.gateway.prepayCalls)
	}
}

func TestPrepayOrder_RefreshesStalePrepayID(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	oldID := "wx-prepay-old"
	oldTime := time.Now().UTC().Add(-3 * time.Hour)
	f.orders.items[f.orderID].PrepayID = &oldID
	f.orders.items[f.orderID].UpdatedAt = oldTime

	got, err := f.uc.PrepayOrder(context.Background(), f.orderID, "req-refresh")
	if err != nil {
		t.Fatalf("过期 prepay_id 刷新失败: %v", err)
	}
	if f.gateway.prepayCalls != 1 {
		t.Fatalf("过期 prepay_id 应重新向微信下单，实际=%d", f.gateway.prepayCalls)
	}
	if got.Reused {
		t.Fatal("刷新后应返回 reused=false")
	}
	if got.PrepayID == oldID || !strings.HasPrefix(got.PrepayID, "wx-prepay-") {
		t.Fatalf("应返回新的 prepay_id，实际=%s", got.PrepayID)
	}
	if f.orders.refreshCalls != 1 {
		t.Fatalf("应调用 RefreshPrepayID 替换旧值，实际=%d", f.orders.refreshCalls)
	}
	stored := f.orders.items[f.orderID]
	if stored.PrepayID == nil || *stored.PrepayID != got.PrepayID {
		t.Fatalf("新 prepay_id 未替换旧值: %v", stored.PrepayID)
	}
	for _, id := range f.gateway.payParamsIDs {
		if id == oldID {
			t.Fatalf("不应按旧 prepay_id 生成支付参数: %v", f.gateway.payParamsIDs)
		}
	}
	if got.PayParams == nil || got.PayParams.Package != "prepay_id="+got.PrepayID {
		t.Fatalf("应返回新 prepay_id 对应的支付参数: %+v", got.PayParams)
	}
	entries := f.recorder.entries
	if len(entries) != 1 || entries[0].Action != audit.ActionPaymentPrepay {
		t.Fatalf("刷新应写预下单审计: %+v", entries)
	}
	if detail, ok := entries[0].Detail.(map[string]any); !ok {
		t.Fatalf("刷新审计详情结构异常: %+v", entries[0].Detail)
	} else if after, ok := detail["after"].(map[string]any); !ok || after["refreshed"] != true {
		t.Fatalf("刷新审计应标记 refreshed=true: %+v", detail)
	}
}

func TestQueryPaymentOrder(t *testing.T) {
	f := newPrepayFixture(orderbiz.StatusPendingPayment)
	f.gateway.queryResult = &wechatpay.OrderQueryResult{
		OutTradeNo: f.orderNo, TransactionID: "4200000001",
		TradeState: wechatpay.TradeStateSuccess, TradeStateDesc: "支付成功",
		TradeType: "JSAPI", AmountTotal: 98000, PayerOpenID: "openid-1",
	}
	got, err := f.uc.QueryPaymentOrder(context.Background(), f.orderID)
	if err != nil {
		t.Fatalf("按订单查单失败: %v", err)
	}
	if got.OrderID != f.orderID || got.OrderNo != f.orderNo {
		t.Fatalf("本地订单信息异常: %+v", got)
	}
	if got.TradeState != wechatpay.TradeStateSuccess || !got.WechatPaid || !got.LocalPaid {
		t.Fatalf("微信支付状态映射异常: %+v", got)
	}
	if got.TransactionID != "4200000001" || got.AmountTotal != 98000 || got.PayerOpenID != "openid-1" {
		t.Fatalf("查单明细异常: %+v", got)
	}
	if !got.Settled {
		t.Fatal("查单命中 SUCCESS 应执行幂等结账并标记 settled=true")
	}
	if got.OrderStatus != orderbiz.StatusPaid {
		t.Fatalf("结账后本地订单状态应为 paid，实际=%s", got.OrderStatus)
	}
	if f.gateway.queryOutTradeNo[0] != f.orderNo {
		t.Fatalf("应按订单号查单，实际=%s", f.gateway.queryOutTradeNo[0])
	}

	// 本地已支付
	f2 := newPrepayFixture(orderbiz.StatusPaid)
	got2, err := f2.uc.QueryPaymentOrder(context.Background(), f2.orderID)
	if err != nil {
		t.Fatal(err)
	}
	if !got2.LocalPaid || got2.OrderStatus != orderbiz.StatusPaid {
		t.Fatalf("本地已支付状态异常: %+v", got2)
	}

	// 微信侧不存在（ORDER_NOT_EXIST）按未支付处理
	f3 := newPrepayFixture(orderbiz.StatusPendingPayment)
	f3.gateway.queryErr = &wechatpay.APIError{Code: wechatpay.APIErrorCodeOrderNotFound, Message: "订单不存在"}
	got3, err := f3.uc.QueryPaymentOrder(context.Background(), f3.orderID)
	if err != nil {
		t.Fatalf("ORDER_NOT_EXIST 不应报错: %v", err)
	}
	if got3.TradeState != wechatpay.TradeStateNotPay || got3.WechatPaid {
		t.Fatalf("ORDER_NOT_EXIST 应映射为 NOTPAY: %+v", got3)
	}

	// 网关其他错误
	f4 := newPrepayFixture(orderbiz.StatusPendingPayment)
	f4.gateway.queryErr = &wechatpay.APIError{Code: "SYSTEM_ERROR", Message: "系统异常"}
	_, err = f4.uc.QueryPaymentOrder(context.Background(), f4.orderID)
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String())

	// 订单不存在
	_, err = f4.uc.QueryPaymentOrder(context.Background(), uuid.New())
	requirePaymentReason(t, err, orderbiz.ErrOrderNotFound.Reason)
}

var _ wechatpay.PaymentGateway = (*fakeGateway)(nil)
