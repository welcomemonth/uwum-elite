package refund

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	refundv1 "github.com/welcomemonth/uwum-elite/api/refund/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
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
	items         map[uuid.UUID]*RefundTicket
	orders        *fakeOrderRepo
	createCalls   int
	approveCalls  int
	rejectCalls   int
	failCalls     int
	completeCalls int
}

func newFakeRefundRepo(orders *fakeOrderRepo) *fakeRefundRepo {
	return &fakeRefundRepo{items: make(map[uuid.UUID]*RefundTicket), orders: orders}
}

func (r *fakeRefundRepo) FindByID(_ context.Context, id uuid.UUID) (*RefundTicket, error) {
	t, ok := r.items[id]
	if !ok {
		return nil, ErrRefundTicketNotFound
	}
	cp := *t
	return &cp, nil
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

func (r *fakeRefundRepo) CompleteRefund(_ context.Context, id uuid.UUID, refundID string, _ time.Time) (*RefundTicket, error) {
	r.completeCalls++
	t, ok := r.items[id]
	if !ok {
		return nil, ErrRefundTicketNotFound
	}
	t.Status = StatusRefunded
	_ = refundID
	if o, ok := r.orders.items[t.OrderID]; ok {
		o.Status = orderbiz.StatusRefunded
	}
	cp := *t
	return &cp, nil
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

func newFixture(orderStatus orderbiz.OrderStatus, orderAmount int64) (*RefundTicketUsecase, *fakeRefundRepo, *fakeOrderRepo, uuid.UUID) {
	orders := &fakeOrderRepo{items: make(map[uuid.UUID]*orderbiz.Order)}
	orderID := uuid.New()
	orders.items[orderID] = &orderbiz.Order{
		ID: orderID, OrderNo: "20270101093000000001", Status: orderStatus, Amount: orderAmount,
	}
	repo := newFakeRefundRepo(orders)
	return NewRefundTicketUsecase(repo, orders, nil), repo, orders, orderID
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
	uc, repo, orders, orderID := newFixture(orderbiz.StatusPaid, 98000)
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
	if orders.items[orderID].Status != orderbiz.StatusRefunding {
		t.Fatalf("同意退款后订单应进入 refunding，实际=%s", orders.items[orderID].Status)
	}
	if repo.approveCalls != 1 {
		t.Fatalf("应调用一次同意退款，实际=%d", repo.approveCalls)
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

	// approve -> fail -> approve retry -> complete
	uc2, _, orders2, orderID2 := newFixture(orderbiz.StatusPaid, 98000)
	t2, _ := uc2.CreateRefundTicket(context.Background(), &RefundTicket{OrderID: orderID2, Reason: "退赛"})
	if _, err := uc2.ApproveRefund(context.Background(), t2.ID, 98000, "", adminID); err != nil {
		t.Fatal(err)
	}
	failed, err := uc2.FailRefund(context.Background(), t2.ID, "微信退款失败")
	if err != nil || failed.Status != StatusRefundFailed {
		t.Fatalf("退款失败结果异常: %+v err=%v", failed, err)
	}
	if orders2.items[orderID2].Status != orderbiz.StatusPaid {
		t.Fatalf("退款失败后订单应回退 paid，实际=%s", orders2.items[orderID2].Status)
	}
	// refund_failed 可重试同意
	if _, err := uc2.ApproveRefund(context.Background(), t2.ID, 98000, "", adminID); err != nil {
		t.Fatalf("refund_failed 应可重试同意: %v", err)
	}
	// 完成退款需要 refund_id
	_, err = uc2.CompleteRefund(context.Background(), t2.ID, "  ")
	requireRefundReason(t, err, refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String())
	done, err := uc2.CompleteRefund(context.Background(), t2.ID, "5000000001")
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
	_, err = uc2.CompleteRefund(context.Background(), t2.ID, "5000000002")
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

var _ RefundTicketRepo = (*fakeRefundRepo)(nil)
