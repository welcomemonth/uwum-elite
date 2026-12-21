package refund

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	refundv1 "github.com/welcomemonth/uwum-elite/api/refund/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

type fakeOrderRepo struct {
	items map[uuid.UUID]*orderbiz.Order
}

func (r *fakeOrderRepo) FindByID(_ context.Context, id uuid.UUID) (*orderbiz.Order, error) {
	o, ok := r.items[id]
	if !ok {
		return nil, orderbiz.ErrOrderNotFound
	}
	cp := *o
	return &cp, nil
}
func (r *fakeOrderRepo) FindByOrderNo(context.Context, string) (*orderbiz.Order, error) {
	return nil, orderbiz.ErrOrderNotFound
}
func (r *fakeOrderRepo) FindByUserAndRequest(context.Context, uuid.UUID, string) (*orderbiz.Order, error) {
	return nil, orderbiz.ErrOrderNotFound
}
func (r *fakeOrderRepo) ListOrders(context.Context, ...biz.ListOption) ([]*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeOrderRepo) ListExpiredPendingOrders(context.Context, time.Time, int) ([]*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeOrderRepo) CreateOrder(context.Context, *orderbiz.Order) (*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeOrderRepo) SetPrepayID(context.Context, uuid.UUID, string) (string, bool, error) {
	return "", false, nil
}
func (r *fakeOrderRepo) PayOrder(context.Context, uuid.UUID, time.Time) (*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeOrderRepo) CancelOrder(context.Context, uuid.UUID, *string, time.Time) (*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeOrderRepo) CancelOrderWithRegistrations(context.Context, uuid.UUID, *string, time.Time) (*orderbiz.Order, []uuid.UUID, error) {
	return nil, nil, nil
}
func (r *fakeOrderRepo) RefreshPrepayID(context.Context, uuid.UUID, string, string) (string, bool, error) {
	return "", false, nil
}

type fakeRefundRepo struct {
	items           map[uuid.UUID]*RefundTicket
	orders          *fakeOrderRepo
	createCalls     int
	approveCalls    int
	rejectCalls     int
	failCalls       int
	completeCalls   int
	failNotifyCalls int
	lastRawCallback *string
	lastCompleteID  string
	completeErr     error
	failNotifyErr   error
}

func newFakeRefundRepo(orders *fakeOrderRepo) *fakeRefundRepo {
	return &fakeRefundRepo{items: make(map[uuid.UUID]*RefundTicket), orders: orders}
}

func (r *fakeRefundRepo) ListRefundCandidates(context.Context, uuid.UUID) ([]*RefundCandidate, error) {
	return nil, nil
}

func (r *fakeRefundRepo) FindByID(_ context.Context, id uuid.UUID) (*RefundTicket, error) {
	t, ok := r.items[id]
	if !ok {
		return nil, ErrRefundTicketNotFound
	}
	cp := *t
	return &cp, nil
}

func (r *fakeRefundRepo) FindByTicketNo(_ context.Context, ticketNo string) (*RefundTicket, error) {
	for _, t := range r.items {
		if t.TicketNo == ticketNo {
			cp := *t
			return &cp, nil
		}
	}
	return nil, ErrRefundTicketNotFound
}

func (r *fakeRefundRepo) FindOpenByOrder(_ context.Context, orderID uuid.UUID) (*RefundTicket, error) {
	for _, t := range r.items {
		if t.OrderID == orderID && t.Status.open() {
			cp := *t
			return &cp, nil
		}
	}
	return nil, ErrRefundTicketNotFound
}

func (r *fakeRefundRepo) ListRefundTickets(context.Context, ...biz.ListOption) ([]*RefundTicket, error) {
	out := make([]*RefundTicket, 0, len(r.items))
	for _, t := range r.items {
		cp := *t
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeRefundRepo) CreateRefundTicket(_ context.Context, t *RefundTicket) (*RefundTicket, error) {
	r.createCalls++
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	cp := *t
	now := time.Now()
	cp.CreatedAt = now
	cp.UpdatedAt = now
	r.items[cp.ID] = &cp
	return &cp, nil
}

func (r *fakeRefundRepo) ApproveRefund(_ context.Context, id uuid.UUID, amount int64, adminID uuid.UUID, now time.Time) (*RefundTicket, error) {
	r.approveCalls++
	t, ok := r.items[id]
	if !ok {
		return nil, ErrRefundTicketNotFound
	}
	t.Status = StatusApproved
	t.Amount = amount
	t.HandlerID = &adminID
	t.HandledAt = &now
	if o, ok := r.orders.items[t.OrderID]; ok {
		o.Status = orderbiz.StatusRefunding
	}
	cp := *t
	return &cp, nil
}

func (r *fakeRefundRepo) RejectRefund(_ context.Context, id uuid.UUID, reason string, adminID uuid.UUID, now time.Time) (*RefundTicket, error) {
	r.rejectCalls++
	t, ok := r.items[id]
	if !ok {
		return nil, ErrRefundTicketNotFound
	}
	t.Status = StatusRejected
	t.RejectReason = &reason
	t.HandlerID = &adminID
	t.HandledAt = &now
	if o, ok := r.orders.items[t.OrderID]; ok && o.Status == orderbiz.StatusRefunding {
		o.Status = orderbiz.StatusPaid
	}
	cp := *t
	return &cp, nil
}

func (r *fakeRefundRepo) FailRefund(_ context.Context, id uuid.UUID, failReason *string, _ time.Time) (*RefundTicket, error) {
	r.failCalls++
	t, ok := r.items[id]
	if !ok {
		return nil, ErrRefundTicketNotFound
	}
	t.Status = StatusRefundFailed
	_ = failReason
	if o, ok := r.orders.items[t.OrderID]; ok && o.Status == orderbiz.StatusRefunding {
		o.Status = orderbiz.StatusPaid
	}
	cp := *t
	return &cp, nil
}

func (r *fakeRefundRepo) ListRefundWatchdogCandidates(_ context.Context, cutoff time.Time, limit int) ([]*RefundTicket, error) {
	out := make([]*RefundTicket, 0)
	for _, t := range r.items {
		if t.Status != StatusProcessing && t.Status != StatusApproved {
			continue
		}
		ref := t.UpdatedAt
		if t.HandledAt != nil {
			ref = *t.HandledAt
		}
		if ref.After(cutoff) {
			continue
		}
		cp := *t
		out = append(out, &cp)
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *fakeRefundRepo) AttachRefundID(_ context.Context, id uuid.UUID, refundID string, _ time.Time) (*RefundTicket, error) {
	t, ok := r.items[id]
	if !ok {
		return nil, ErrRefundTicketNotFound
	}
	if t.RefundID != nil && strings.TrimSpace(*t.RefundID) != "" && *t.RefundID != refundID {
		return nil, ErrRefundIDConflict
	}
	v := refundID
	t.RefundID = &v
	cp := *t
	return &cp, nil
}

func (r *fakeRefundRepo) CompleteRefund(_ context.Context, id uuid.UUID, refundID string, rawCallback *string, _ time.Time) (*RefundTicket, bool, error) {
	if r.completeErr != nil {
		return nil, false, r.completeErr
	}
	t, ok := r.items[id]
	if !ok {
		return nil, false, ErrRefundTicketNotFound
	}
	r.completeCalls++
	r.lastCompleteID = refundID
	r.lastRawCallback = rawCallback
	if t.Status == StatusRefunded {
		cp := *t
		return &cp, false, nil
	}
	t.Status = StatusRefunded
	v := refundID
	t.RefundID = &v
	if o, ok := r.orders.items[t.OrderID]; ok {
		o.Status = orderbiz.StatusRefunded
	}
	cp := *t
	return &cp, true, nil
}

func (r *fakeRefundRepo) FailRefundFromNotify(_ context.Context, id uuid.UUID, refundID string, rawCallback *string, _ time.Time) (*RefundTicket, bool, error) {
	if r.failNotifyErr != nil {
		return nil, false, r.failNotifyErr
	}
	t, ok := r.items[id]
	if !ok {
		return nil, false, ErrRefundTicketNotFound
	}
	r.failNotifyCalls++
	r.lastRawCallback = rawCallback
	if t.RefundID != nil && strings.TrimSpace(*t.RefundID) != "" && *t.RefundID != refundID {
		return nil, false, ErrRefundIDConflict
	}
	if t.Status == StatusRefunded || t.Status == StatusRefundFailed {
		cp := *t
		return &cp, false, nil
	}
	t.Status = StatusRefundFailed
	v := refundID
	t.RefundID = &v
	if o, ok := r.orders.items[t.OrderID]; ok && o.Status == orderbiz.StatusRefunding {
		o.Status = orderbiz.StatusPaid
	}
	cp := *t
	return &cp, true, nil
}

func requireRefundReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }

type fakeRefundGateway struct {
	refundCalls        []*wechatpay.RefundRequest
	refundErr          error
	refundID           string
	refundOutRefundNo  string
	verifyEnvelope     *wechatpay.NotifyEnvelope
	verifyErr          error
	queryRefundCalls   []string
	queryRefundResults map[string]*wechatpay.RefundResult
	queryRefundErrors  map[string]error
}

func (g *fakeRefundGateway) Refund(_ context.Context, req *wechatpay.RefundRequest) (*wechatpay.RefundResult, error) {
	g.refundCalls = append(g.refundCalls, req)
	if g.refundErr != nil {
		return nil, g.refundErr
	}
	id := g.refundID
	if id == "" {
		id = "mock-refund-" + req.OutRefundNo
	}
	outNo := g.refundOutRefundNo
	if outNo == "" {
		outNo = req.OutRefundNo
	}
	return &wechatpay.RefundResult{
		RefundID: id, OutRefundNo: outNo, OutTradeNo: req.OutTradeNo,
		Status: wechatpay.RefundStatusProcessing, AmountTotal: req.Amount, AmountRefund: req.Refund,
	}, nil
}

func (g *fakeRefundGateway) QueryRefund(_ context.Context, outRefundNo string) (*wechatpay.RefundResult, error) {
	g.queryRefundCalls = append(g.queryRefundCalls, outRefundNo)
	if err, ok := g.queryRefundErrors[outRefundNo]; ok {
		return nil, err
	}
	if res, ok := g.queryRefundResults[outRefundNo]; ok {
		cp := *res
		return &cp, nil
	}
	return &wechatpay.RefundResult{OutRefundNo: outRefundNo, Status: wechatpay.RefundStatusProcessing}, nil
}

func (g *fakeRefundGateway) VerifyAndDecryptNotify(http.Header, []byte) (*wechatpay.NotifyEnvelope, error) {
	if g.verifyErr != nil {
		return nil, g.verifyErr
	}
	return g.verifyEnvelope, nil
}

type refundFixture struct {
	uc      *RefundTicketUsecase
	repo    *fakeRefundRepo
	orders  *fakeOrderRepo
	orderID uuid.UUID
	gateway *fakeRefundGateway
}

func newFixtureAll(orderStatus orderbiz.OrderStatus, orderAmount int64) *refundFixture {
	orders := &fakeOrderRepo{items: make(map[uuid.UUID]*orderbiz.Order)}
	orderID := uuid.New()
	orders.items[orderID] = &orderbiz.Order{
		ID: orderID, OrderNo: "20270101093000000001", Status: orderStatus, Amount: orderAmount,
	}
	repo := newFakeRefundRepo(orders)
	gw := &fakeRefundGateway{}
	uc := NewRefundTicketUsecase(repo, orders, gw, RefundOptions{AllowMockComplete: true}, nil, nil)
	return &refundFixture{uc: uc, repo: repo, orders: orders, orderID: orderID, gateway: gw}
}

func newFixture(orderStatus orderbiz.OrderStatus, orderAmount int64) (*RefundTicketUsecase, *fakeRefundRepo, *fakeOrderRepo, uuid.UUID) {
	f := newFixtureAll(orderStatus, orderAmount)
	return f.uc, f.repo, f.orders, f.orderID
}

func TestCreateRefundTicket_Success(t *testing.T) {
	uc, repo, _, orderID := newFixture(orderbiz.StatusPaid, 98000)
	adminID := uuid.New()
	got, err := uc.CreateRefundTicket(context.Background(), &RefundTicket{
		OrderID:          orderID,
		Reason:           " 孩子伤病需退赛 ",
		Applicant:        strPtr("客服代录"),
		CreatedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("创建退款工单失败: %v", err)
	}
	if got.Status != StatusPending {
		t.Fatalf("初始状态应为 pending，实际=%s", got.Status)
	}
	if !strings.HasPrefix(got.TicketNo, "TK") || len(got.TicketNo) != 22 {
		t.Fatalf("ticket_no 应为 TK+20 位数字，实际=%q", got.TicketNo)
	}
	if got.Amount != 98000 {
		t.Fatalf("未传金额时应默认订单实付金额 98000，实际=%d", got.Amount)
	}
	if got.Reason != "孩子伤病需退赛" {
		t.Fatalf("原因应去除首尾空白，实际=%q", got.Reason)
	}
	if repo.createCalls != 1 {
		t.Fatalf("应调用一次仓储创建，实际=%d", repo.createCalls)
	}
}

func TestCreateRefundTicket_Validation(t *testing.T) {
	uc, _, _, orderID := newFixture(orderbiz.StatusPaid, 98000)
	cases := []struct {
		name string
		in   *RefundTicket
	}{
		{name: "空请求", in: nil},
		{name: "缺订单", in: &RefundTicket{Reason: "退赛"}},
		{name: "空原因", in: &RefundTicket{OrderID: orderID, Reason: "  "}},
		{name: "原因超长", in: &RefundTicket{OrderID: orderID, Reason: strings.Repeat("长", 501)}},
		{name: "负金额", in: &RefundTicket{OrderID: orderID, Reason: "退赛", Amount: -1}},
		{name: "超过实付金额", in: &RefundTicket{OrderID: orderID, Reason: "退赛", Amount: 98001}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.CreateRefundTicket(context.Background(), tc.in)
			requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String())
		})
	}

	// 订单不存在
	_, err := uc.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: uuid.New(), Reason: "退赛"})
	requireRefundReason(t, err, orderbiz.ErrOrderNotFound.Reason)

	// 订单非已支付
	for _, status := range []orderbiz.OrderStatus{orderbiz.StatusPendingPayment, orderbiz.StatusCanceled, orderbiz.StatusRefunding, orderbiz.StatusRefunded} {
		uc, _, _, oid := newFixture(status, 98000)
		_, err := uc.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: oid, Reason: "退赛"})
		requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_STATUS.String())
	}
}

func TestCreateRefundTicket_DuplicateOpen(t *testing.T) {
	uc, repo, orders, orderID := newFixture(orderbiz.StatusPaid, 98000)
	first, err := uc.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: orderID, Reason: "退赛"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = uc.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: orderID, Reason: "重复"})
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_TICKET_ALREADY_EXISTS.String())

	// 驳回后允许重新登记
	adminID := uuid.New()
	if _, err := uc.RejectRefund(context.Background(), first.ID, "已过退费期", adminID); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: orderID, Reason: "再次申请"}); err != nil {
		t.Fatalf("驳回后应允许重新登记: %v", err)
	}
	_ = repo
	_ = orders
}

func TestApproveRefund(t *testing.T) {
	f := newFixtureAll(orderbiz.StatusPaid, 98000)
	f.uc.options.NotifyURL = "https://example.com/refund-notify"
	uc, repo, orders, orderID := f.uc, f.repo, f.orders, f.orderID
	ticket, err := uc.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: orderID, Reason: "退赛"})
	if err != nil {
		t.Fatal(err)
	}
	adminID := uuid.New()

	// 非法金额
	_, err = uc.ApproveRefund(context.Background(), ticket.ID, 0, "", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String())
	_, err = uc.ApproveRefund(context.Background(), ticket.ID, 98001, "", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String())
	// 调整金额但未填调整原因
	_, err = uc.ApproveRefund(context.Background(), ticket.ID, 49000, "  ", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String())

	got, err := uc.ApproveRefund(context.Background(), ticket.ID, 49000, "伤病凭诊断证明退款", adminID)
	if err != nil {
		t.Fatalf("同意退款失败: %v", err)
	}
	if got.Status != StatusApproved || got.Amount != 49000 || got.HandlerID == nil || *got.HandlerID != adminID || got.HandledAt == nil {
		t.Fatalf("同意退款结果异常: %+v", got)
	}
	if got.RefundID == nil || *got.RefundID != "mock-refund-"+ticket.TicketNo {
		t.Fatalf("同意退款后应持久化 refund_id: %+v", got.RefundID)
	}
	if orders.items[orderID].Status != orderbiz.StatusRefunding {
		t.Fatalf("同意退款后订单应进入 refunding，实际=%s", orders.items[orderID].Status)
	}
	if repo.approveCalls != 1 {
		t.Fatalf("应调用一次同意退款，实际=%d", repo.approveCalls)
	}
	if len(f.gateway.refundCalls) != 1 {
		t.Fatalf("应调用一次退款网关，实际=%d", len(f.gateway.refundCalls))
	}
	req := f.gateway.refundCalls[0]
	if req.OutTradeNo != "20270101093000000001" || req.OutRefundNo != ticket.TicketNo ||
		req.Amount != 98000 || req.Refund != 49000 || req.Reason != "退赛" ||
		req.NotifyURL != "https://example.com/refund-notify" {
		t.Fatalf("退款网关入参异常: %+v", req)
	}
	// 已同意状态不可再次同意
	_, err = uc.ApproveRefund(context.Background(), ticket.ID, 49000, "再次", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_STATUS.String())
	// 订单状态不允许（并非已支付）
	orders.items[orderID].Status = orderbiz.StatusCanceled
	uc2, _, orders2, orderID2 := newFixture(orderbiz.StatusPaid, 100)
	t2, _ := uc2.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: orderID2, Reason: "退"})
	orders2.items[orderID2].Status = orderbiz.StatusCanceled
	_, err = uc2.ApproveRefund(context.Background(), t2.ID, 100, "", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_STATUS.String())
}

func TestRejectFailCompleteRefund(t *testing.T) {
	adminID := uuid.New()
	// reject
	uc, _, orders, orderID := newFixture(orderbiz.StatusPaid, 98000)
	ticket, _ := uc.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: orderID, Reason: "退赛"})
	_, err := uc.RejectRefund(context.Background(), ticket.ID, "  ", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String())
	_, err = uc.RejectRefund(context.Background(), ticket.ID, strings.Repeat("长", 201), adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String())
	rejected, err := uc.RejectRefund(context.Background(), ticket.ID, "已过退费期", adminID)
	if err != nil || rejected.Status != StatusRejected || rejected.RejectReason == nil || *rejected.RejectReason != "已过退费期" || rejected.HandlerID == nil || rejected.HandledAt == nil {
		t.Fatalf("驳回结果异常: %+v err=%v", rejected, err)
	}
	if orders.items[orderID].Status != orderbiz.StatusPaid {
		t.Fatalf("驳回后订单应保持 paid，实际=%s", orders.items[orderID].Status)
	}
	_, err = uc.RejectRefund(context.Background(), ticket.ID, "再次驳回", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_STATUS.String())

	// approve -> fail -> approve retry（复用同一 out_refund_no）-> complete
	f2 := newFixtureAll(orderbiz.StatusPaid, 98000)
	uc2, orders2, orderID2 := f2.uc, f2.orders, f2.orderID
	t2, _ := uc2.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: orderID2, Reason: "退赛"})
	approved2, err := uc2.ApproveRefund(context.Background(), t2.ID, 98000, "", adminID)
	if err != nil {
		t.Fatal(err)
	}
	if approved2.RefundID == nil || *approved2.RefundID == "" {
		t.Fatal("同意退款应持久化 refund_id")
	}
	firstRefundID := *approved2.RefundID
	failed, err := uc2.FailRefund(context.Background(), t2.ID, "微信退款失败")
	if err != nil || failed.Status != StatusRefundFailed {
		t.Fatalf("退款失败结果异常: %+v err=%v", failed, err)
	}
	if orders2.items[orderID2].Status != orderbiz.StatusPaid {
		t.Fatalf("退款失败后订单应回退 paid，实际=%s", orders2.items[orderID2].Status)
	}
	// refund_failed 可重试同意，复用同一 out_refund_no
	approvedAgain, err := uc2.ApproveRefund(context.Background(), t2.ID, 98000, "", adminID)
	if err != nil {
		t.Fatalf("refund_failed 应可重试同意: %v", err)
	}
	if approvedAgain.RefundID == nil || *approvedAgain.RefundID != firstRefundID {
		t.Fatalf("重试应复用同一 refund_id: %+v", approvedAgain.RefundID)
	}
	if len(f2.gateway.refundCalls) != 2 ||
		f2.gateway.refundCalls[0].OutRefundNo != f2.gateway.refundCalls[1].OutRefundNo ||
		f2.gateway.refundCalls[0].OutRefundNo != t2.TicketNo {
		t.Fatalf("重试必须复用同一 out_refund_no: %+v", f2.gateway.refundCalls)
	}
	// 完成退款需要 refund_id，且必须与已受理的微信退款单号一致
	_, err = uc2.CompleteRefund(context.Background(), t2.ID, "  ")
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String())
	_, err = uc2.CompleteRefund(context.Background(), t2.ID, "other-refund-id")
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String())
	done, err := uc2.CompleteRefund(context.Background(), t2.ID, firstRefundID)
	if err != nil || done.Status != StatusRefunded {
		t.Fatalf("完成退款结果异常: %+v err=%v", done, err)
	}
	if orders2.items[orderID2].Status != orderbiz.StatusRefunded {
		t.Fatalf("完成退款后订单应为 refunded，实际=%s", orders2.items[orderID2].Status)
	}
	// refunded 不可再同意/驳回/完成
	_, err = uc2.ApproveRefund(context.Background(), t2.ID, 98000, "", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_STATUS.String())
	_, err = uc2.RejectRefund(context.Background(), t2.ID, "驳回", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_STATUS.String())
	_, err = uc2.CompleteRefund(context.Background(), t2.ID, firstRefundID)
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_STATUS.String())
}

func TestGetListNotFound(t *testing.T) {
	uc, _, _, _ := newFixture(orderbiz.StatusPaid, 98000)
	_, err := uc.GetRefundTicket(context.Background(), uuid.New())
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_TICKET_NOT_FOUND.String())
	_, err = uc.ApproveRefund(context.Background(), uuid.New(), 100, "", uuid.New())
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_TICKET_NOT_FOUND.String())
	_, err = uc.RejectRefund(context.Background(), uuid.New(), "x", uuid.New())
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_TICKET_NOT_FOUND.String())
}

func TestApproveRefund_GatewayFailureRollbackAndRetry(t *testing.T) {
	f := newFixtureAll(orderbiz.StatusPaid, 98000)
	ctx := context.Background()
	ticket, err := f.uc.CreateRefundTicket(ctx, &RefundTicket{OrderID: f.orderID, Reason: "退赛"})
	if err != nil {
		t.Fatal(err)
	}
	adminID := uuid.New()

	f.gateway.refundErr = fmt.Errorf("模拟微信退款接口失败")
	_, err = f.uc.ApproveRefund(ctx, ticket.ID, 98000, "", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_GATEWAY_FAILED.String())
	got, _ := f.repo.FindByID(ctx, ticket.ID)
	if got.Status != StatusRefundFailed || got.RefundID != nil {
		t.Fatalf("网关失败后工单应回退 refund_failed 且未持久化 refund_id: %+v", got)
	}
	if f.orders.items[f.orderID].Status != orderbiz.StatusPaid {
		t.Fatalf("网关失败后订单应回退 paid，实际=%s", f.orders.items[f.orderID].Status)
	}
	if len(f.gateway.refundCalls) != 1 || f.gateway.refundCalls[0].OutRefundNo != ticket.TicketNo {
		t.Fatalf("首次申请退款单号异常: %+v", f.gateway.refundCalls)
	}

	// 响应 out_refund_no 不匹配也按网关失败回退
	f.gateway.refundErr = nil
	f.gateway.refundOutRefundNo = "OTHER-NO"
	_, err = f.uc.ApproveRefund(ctx, ticket.ID, 98000, "", adminID)
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_GATEWAY_FAILED.String())
	got, _ = f.repo.FindByID(ctx, ticket.ID)
	if got.Status != StatusRefundFailed || got.RefundID != nil {
		t.Fatalf("响应不匹配后工单应回退 refund_failed: %+v", got)
	}

	// 重试成功：复用同一 out_refund_no，并持久化 refund_id
	f.gateway.refundOutRefundNo = ""
	approved, err := f.uc.ApproveRefund(ctx, ticket.ID, 98000, "", adminID)
	if err != nil {
		t.Fatalf("失败后重试同意退款应成功: %v", err)
	}
	if approved.Status != StatusApproved || approved.RefundID == nil ||
		*approved.RefundID != "mock-refund-"+ticket.TicketNo {
		t.Fatalf("重试结果异常: %+v", approved)
	}
	if len(f.gateway.refundCalls) != 3 {
		t.Fatalf("应调用 3 次网关，实际=%d", len(f.gateway.refundCalls))
	}
	for _, call := range f.gateway.refundCalls {
		if call.OutRefundNo != ticket.TicketNo {
			t.Fatalf("重试必须复用同一 out_refund_no: %+v", call)
		}
	}
	if f.orders.items[f.orderID].Status != orderbiz.StatusRefunding {
		t.Fatalf("重试同意后订单应 refunding，实际=%s", f.orders.items[f.orderID].Status)
	}
}

func TestCompleteRefund_DisabledOutsideMock(t *testing.T) {
	f := newFixtureAll(orderbiz.StatusPaid, 98000)
	f.uc.options.AllowMockComplete = false
	ctx := context.Background()
	ticket, _ := f.uc.CreateRefundTicket(ctx, &RefundTicket{OrderID: f.orderID, Reason: "退赛"})
	approved, err := f.uc.ApproveRefund(ctx, ticket.ID, 98000, "", uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.uc.CompleteRefund(ctx, ticket.ID, *approved.RefundID)
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_MOCK_COMPLETE_DISABLED.String())
}

func newCallbackFixture(t *testing.T, amount int64) (*refundFixture, *wechatpay.MockGateway, *RefundTicket) {
	t.Helper()
	gw := wechatpay.NewMockGateway(&wechatpay.Config{Mock: true})
	f := newFixtureAll(orderbiz.StatusPaid, amount)
	f.uc.gateway = gw
	ctx := context.Background()
	ticket, err := f.uc.CreateRefundTicket(ctx, &RefundTicket{OrderID: f.orderID, Reason: "退赛"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.uc.ApproveRefund(ctx, ticket.ID, amount, "", uuid.New()); err != nil {
		t.Fatalf("同意退款准备失败: %v", err)
	}
	got, err := f.repo.FindByID(ctx, ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	return f, gw, got
}

func TestHandleWechatRefundNotify_SignedSuccessAndIdempotent(t *testing.T) {
	ctx := context.Background()
	f, gw, ticket := newCallbackFixture(t, 98000)
	if ticket.RefundID == nil || *ticket.RefundID == "" {
		t.Fatal("同意退款后应持久化 refund_id")
	}
	signed, err := gw.BuildRefundNotify(&wechatpay.RefundNotifyData{
		OutTradeNo:   f.orders.items[f.orderID].OrderNo,
		OutRefundNo:  ticket.TicketNo,
		RefundID:     *ticket.RefundID,
		RefundStatus: wechatpay.RefundStatusSuccess,
		Amount:       &wechatpay.RefundNotifyAmount{Total: 98000, Refund: 98000},
	})
	if err != nil {
		t.Fatalf("构造签名加密退款回调失败: %v", err)
	}
	res, err := f.uc.HandleWechatRefundNotify(ctx, signed.Headers, signed.Body)
	if err != nil {
		t.Fatalf("退款成功回调处理失败: %v", err)
	}
	if !res.Settled || res.Duplicate || res.RefundID != *ticket.RefundID || res.TicketNo != ticket.TicketNo {
		t.Fatalf("回调结果异常: %+v", res)
	}
	got, _ := f.repo.FindByID(ctx, ticket.ID)
	if got.Status != StatusRefunded {
		t.Fatalf("回调成功后工单应 refunded，实际=%s", got.Status)
	}
	if f.orders.items[f.orderID].Status != orderbiz.StatusRefunded {
		t.Fatalf("回调成功后订单应 refunded，实际=%s", f.orders.items[f.orderID].Status)
	}
	if f.repo.lastCompleteID != *ticket.RefundID || f.repo.lastRawCallback == nil ||
		!strings.Contains(*f.repo.lastRawCallback, "encrypt-resource") {
		t.Fatalf("应落库退款回调原文与 refund_id: id=%q raw=%v", f.repo.lastCompleteID, f.repo.lastRawCallback)
	}
	// 重复回调：幂等返回成功，不重复结账
	res2, err := f.uc.HandleWechatRefundNotify(ctx, signed.Headers, signed.Body)
	if err != nil {
		t.Fatalf("重复退款回调应成功: %v", err)
	}
	if !res2.Duplicate || res2.Settled {
		t.Fatalf("重复回调应标记 Duplicate=true Settled=false: %+v", res2)
	}
	if f.repo.completeCalls != 2 {
		// fake repo 会记录调用次数；第二次幂等返回 created=false
		t.Fatalf("重复回调应走幂等分支，completeCalls=%d", f.repo.completeCalls)
	}

	// 篡改签名头：验签失败返回 REFUND_NOTIFY_REJECTED
	badHeaders := signed.Headers.Clone()
	badHeaders.Set(wechatpay.HeaderSignature, "invalid-signature")
	_, err = f.uc.HandleWechatRefundNotify(ctx, badHeaders, signed.Body)
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_NOTIFY_REJECTED.String())
}

func TestHandleWechatRefundNotify_Validation(t *testing.T) {
	ctx := context.Background()
	// 金额不一致拒绝，且不改状态
	f, gw, ticket := newCallbackFixture(t, 98000)
	signed, err := gw.BuildRefundNotify(&wechatpay.RefundNotifyData{
		OutTradeNo:   f.orders.items[f.orderID].OrderNo,
		OutRefundNo:  ticket.TicketNo,
		RefundID:     *ticket.RefundID,
		RefundStatus: wechatpay.RefundStatusSuccess,
		Amount:       &wechatpay.RefundNotifyAmount{Total: 98000, Refund: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.uc.HandleWechatRefundNotify(ctx, signed.Headers, signed.Body)
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_AMOUNT_MISMATCH.String())
	got, _ := f.repo.FindByID(ctx, ticket.ID)
	if got.Status != StatusApproved {
		t.Fatalf("金额不一致后工单应保持 approved，实际=%s", got.Status)
	}

	// 不存在的工单
	missing, err := gw.BuildRefundNotify(&wechatpay.RefundNotifyData{
		OutTradeNo: "X", OutRefundNo: "TK-NOT-EXISTS", RefundID: "R-X",
		RefundStatus: wechatpay.RefundStatusSuccess,
		Amount:       &wechatpay.RefundNotifyAmount{Total: 98000, Refund: 98000},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.uc.HandleWechatRefundNotify(ctx, missing.Headers, missing.Body)
	requireRefundReason(t, err, refundv1.ErrorReason_REFUND_TICKET_NOT_FOUND.String())

	// PROCESSING：不改状态
	processing, err := gw.BuildRefundNotify(&wechatpay.RefundNotifyData{
		OutTradeNo:   f.orders.items[f.orderID].OrderNo,
		OutRefundNo:  ticket.TicketNo,
		RefundID:     *ticket.RefundID,
		RefundStatus: wechatpay.RefundStatusProcessing,
		Amount:       &wechatpay.RefundNotifyAmount{Total: 98000, Refund: 98000},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.uc.HandleWechatRefundNotify(ctx, processing.Headers, processing.Body)
	if err != nil || res.Settled || res.Failed || res.Duplicate {
		t.Fatalf("PROCESSING 回调结果异常: res=%+v err=%v", res, err)
	}
	got, _ = f.repo.FindByID(ctx, ticket.ID)
	if got.Status != StatusApproved || f.orders.items[f.orderID].Status != orderbiz.StatusRefunding {
		t.Fatalf("PROCESSING 不应改状态: ticket=%s order=%s", got.Status, f.orders.items[f.orderID].Status)
	}
}

func TestHandleWechatRefundNotify_ClosedThenLateSuccess(t *testing.T) {
	ctx := context.Background()
	f, gw, ticket := newCallbackFixture(t, 98000)
	closed, err := gw.BuildRefundNotify(&wechatpay.RefundNotifyData{
		OutTradeNo:   f.orders.items[f.orderID].OrderNo,
		OutRefundNo:  ticket.TicketNo,
		RefundID:     *ticket.RefundID,
		RefundStatus: wechatpay.RefundStatusClosed,
		Amount:       &wechatpay.RefundNotifyAmount{Total: 98000, Refund: 98000},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.uc.HandleWechatRefundNotify(ctx, closed.Headers, closed.Body)
	if err != nil || !res.Failed || res.Duplicate {
		t.Fatalf("CLOSED 回调结果异常: res=%+v err=%v", res, err)
	}
	got, _ := f.repo.FindByID(ctx, ticket.ID)
	if got.Status != StatusRefundFailed {
		t.Fatalf("CLOSED 后工单应 refund_failed，实际=%s", got.Status)
	}
	if f.orders.items[f.orderID].Status != orderbiz.StatusPaid {
		t.Fatalf("CLOSED 后订单应回退 paid，实际=%s", f.orders.items[f.orderID].Status)
	}
	// 重复 CLOSED 幂等
	res2, err := f.uc.HandleWechatRefundNotify(ctx, closed.Headers, closed.Body)
	if err != nil || !res2.Duplicate {
		t.Fatalf("重复 CLOSED 应幂等: res=%+v err=%v", res2, err)
	}
	// 迟到的成功回调仍应完成退款（以微信成功为准）
	success, err := gw.BuildRefundNotify(&wechatpay.RefundNotifyData{
		OutTradeNo:   f.orders.items[f.orderID].OrderNo,
		OutRefundNo:  ticket.TicketNo,
		RefundID:     *ticket.RefundID,
		RefundStatus: wechatpay.RefundStatusSuccess,
		Amount:       &wechatpay.RefundNotifyAmount{Total: 98000, Refund: 98000},
	})
	if err != nil {
		t.Fatal(err)
	}
	res3, err := f.uc.HandleWechatRefundNotify(ctx, success.Headers, success.Body)
	if err != nil || !res3.Settled || res3.Duplicate {
		t.Fatalf("迟到成功回调应完成退款: res=%+v err=%v", res3, err)
	}
	got, _ = f.repo.FindByID(ctx, ticket.ID)
	if got.Status != StatusRefunded || f.orders.items[f.orderID].Status != orderbiz.StatusRefunded {
		t.Fatalf("迟到成功回调后状态异常: ticket=%s order=%s", got.Status, f.orders.items[f.orderID].Status)
	}
}

var _ RefundTicketRepo = (*fakeRefundRepo)(nil)
