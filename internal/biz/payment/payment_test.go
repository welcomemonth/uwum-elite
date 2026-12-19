package payment

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	paymentv1 "github.com/welcomemonth/uwum-elite/api/payment/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
)

type fakeOrderRepo struct {
	mu            sync.Mutex
	items         map[uuid.UUID]*orderbiz.Order
	findCalls     int
	setPrepayHook func(string) (string, bool, error)
	canceledRegs  map[uuid.UUID][]uuid.UUID
	refreshCalls  int
}

func (r *fakeOrderRepo) FindByID(_ context.Context, id uuid.UUID) (*orderbiz.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.findCalls++
	o, ok := r.items[id]
	if !ok {
		return nil, orderbiz.ErrOrderNotFound
	}
	cp := *o
	return &cp, nil
}
func (r *fakeOrderRepo) FindByOrderNo(_ context.Context, orderNo string) (*orderbiz.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, o := range r.items {
		if o.OrderNo == orderNo {
			cp := *o
			return &cp, nil
		}
	}
	return nil, orderbiz.ErrOrderNotFound
}
func (r *fakeOrderRepo) FindByUserAndRequest(context.Context, uuid.UUID, string) (*orderbiz.Order, error) {
	return nil, orderbiz.ErrOrderNotFound
}
func (r *fakeOrderRepo) ListOrders(context.Context, ...biz.ListOption) ([]*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeOrderRepo) ListExpiredPendingOrders(_ context.Context, now time.Time, limit int) ([]*orderbiz.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*orderbiz.Order, 0)
	for _, o := range r.items {
		if o.Status != orderbiz.StatusPendingPayment {
			continue
		}
		expired := false
		if o.ExpireAt != nil {
			expired = !o.ExpireAt.After(now)
		} else if !o.CreatedAt.IsZero() {
			expired = !o.CreatedAt.Add(orderbiz.DefaultOrderExpireMinutes * time.Minute).After(now)
		}
		if expired {
			cp := *o
			out = append(out, &cp)
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (r *fakeOrderRepo) CreateOrder(context.Context, *orderbiz.Order) (*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeOrderRepo) SetPrepayID(_ context.Context, id uuid.UUID, prepayID string) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.setPrepayHook != nil {
		return r.setPrepayHook(prepayID)
	}
	o, ok := r.items[id]
	if !ok {
		return "", false, orderbiz.ErrOrderNotFound
	}
	if o.Status != orderbiz.StatusPendingPayment {
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	if o.PrepayID != nil && strings.TrimSpace(*o.PrepayID) != "" {
		return *o.PrepayID, false, nil
	}
	v := prepayID
	o.PrepayID = &v
	return prepayID, true, nil
}
func (r *fakeOrderRepo) PayOrder(context.Context, uuid.UUID, time.Time) (*orderbiz.Order, error) {
	return nil, nil
}

func (r *fakeOrderRepo) CancelOrderWithRegistrations(_ context.Context, id uuid.UUID, reason *string, now time.Time) (*orderbiz.Order, []uuid.UUID, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.items[id]
	if !ok {
		return nil, nil, orderbiz.ErrOrderNotFound
	}
	if o.Status == orderbiz.StatusCanceled {
		cp := *o
		return &cp, []uuid.UUID{}, nil
	}
	if o.Status != orderbiz.StatusPendingPayment {
		return nil, nil, orderbiz.ErrInvalidOrderStatus
	}
	o.Status = orderbiz.StatusCanceled
	o.CanceledAt = &now
	if reason != nil {
		v := *reason
		o.CancelReason = &v
	}
	regs := make([]uuid.UUID, 0)
	for _, it := range o.Items {
		if it != nil && it.ItemType == orderbiz.ItemTypeRegistrationFee && it.RefID != nil {
			regs = append(regs, *it.RefID)
		}
	}
	if r.canceledRegs == nil {
		r.canceledRegs = make(map[uuid.UUID][]uuid.UUID)
	}
	r.canceledRegs[id] = regs
	cp := *o
	return &cp, regs, nil
}

func (r *fakeOrderRepo) RefreshPrepayID(_ context.Context, id uuid.UUID, expectedOld, prepayID string) (string, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refreshCalls++
	o, ok := r.items[id]
	if !ok {
		return "", false, orderbiz.ErrOrderNotFound
	}
	if o.Status != orderbiz.StatusPendingPayment {
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	cur := ""
	if o.PrepayID != nil {
		cur = strings.TrimSpace(*o.PrepayID)
	}
	if cur != expectedOld {
		if cur != "" {
			return cur, false, nil
		}
		return "", false, orderbiz.ErrInvalidOrderStatus
	}
	v := prepayID
	o.PrepayID = &v
	o.UpdatedAt = time.Now().UTC()
	return prepayID, true, nil
}
func (r *fakeOrderRepo) CancelOrder(_ context.Context, id uuid.UUID, reason *string, now time.Time) (*orderbiz.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.items[id]
	if !ok {
		return nil, orderbiz.ErrOrderNotFound
	}
	if o.Status == orderbiz.StatusCanceled {
		cp := *o
		return &cp, nil
	}
	if o.Status != orderbiz.StatusPendingPayment {
		return nil, orderbiz.ErrInvalidOrderStatus
	}
	o.Status = orderbiz.StatusCanceled
	o.CanceledAt = &now
	if reason != nil {
		v := *reason
		o.CancelReason = &v
	}
	cp := *o
	return &cp, nil
}

type fakePaymentRepo struct {
	items       map[uuid.UUID]*Payment
	recordCalls int
	closedCalls int
	orders      *fakeOrderRepo
}

func newFakePaymentRepo() *fakePaymentRepo {
	return &fakePaymentRepo{items: make(map[uuid.UUID]*Payment)}
}

func (r *fakePaymentRepo) FindByID(_ context.Context, id uuid.UUID) (*Payment, error) {
	p, ok := r.items[id]
	if !ok {
		return nil, ErrPaymentNotFound
	}
	cp := *p
	return &cp, nil
}

func (r *fakePaymentRepo) FindByTransactionID(_ context.Context, transactionID string) (*Payment, error) {
	for _, p := range r.items {
		if p.TransactionID != nil && *p.TransactionID == transactionID {
			cp := *p
			return &cp, nil
		}
	}
	return nil, ErrPaymentNotFound
}

func (r *fakePaymentRepo) ListPayments(context.Context, ...biz.ListOption) ([]*Payment, error) {
	out := make([]*Payment, 0, len(r.items))
	for _, p := range r.items {
		cp := *p
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakePaymentRepo) RecordPayment(_ context.Context, p *Payment, _ time.Time) (*Payment, bool, error) {
	r.recordCalls++
	if p.TransactionID != nil {
		for _, existing := range r.items {
			if existing.TransactionID != nil && *existing.TransactionID == *p.TransactionID {
				cp := *existing
				return &cp, false, nil
			}
		}
	}
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	if p.Status == StatusSuccess && r.orders != nil {
		if o, ok := r.orders.items[p.OrderID]; ok && o.Status == orderbiz.StatusPendingPayment {
			o.Status = orderbiz.StatusPaid
			at := _nowOrZero(p.NotifiedAt)
			o.PaidAt = &at
		}
	}
	cp := *p
	r.items[p.ID] = &cp
	return &cp, true, nil
}

func _nowOrZero(t *time.Time) time.Time {
	if t != nil {
		return *t
	}
	return time.Now().UTC()
}

func (r *fakePaymentRepo) RecordClosedPayment(_ context.Context, p *Payment, _ time.Time) (*Payment, bool, error) {
	r.closedCalls++
	if p.TransactionID != nil {
		for _, existing := range r.items {
			if existing.TransactionID != nil && *existing.TransactionID == *p.TransactionID {
				cp := *existing
				return &cp, false, nil
			}
		}
	}
	if r.orders != nil {
		if o, ok := r.orders.items[p.OrderID]; ok {
			switch o.Status {
			case orderbiz.StatusPendingPayment:
				o.Status = orderbiz.StatusCanceled
				reason := orderbiz.CancelReasonPayFailed
				o.CancelReason = &reason
			case orderbiz.StatusCanceled:
			default:
				return nil, false, ErrInvalidPaymentStatus
			}
		}
	}
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	cp := *p
	r.items[p.ID] = &cp
	return &cp, true, nil
}

func requirePaymentReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }

func newFixture(orderStatus orderbiz.OrderStatus) (*PaymentUsecase, *fakePaymentRepo, *fakeOrderRepo, uuid.UUID) {
	orders := &fakeOrderRepo{items: make(map[uuid.UUID]*orderbiz.Order)}
	orderID := uuid.New()
	orders.items[orderID] = &orderbiz.Order{ID: orderID, OrderNo: "20270101093000000001", Status: orderStatus, Amount: 98000}
	repo := newFakePaymentRepo()
	repo.orders = orders
	return NewPaymentUsecase(repo, orders, nil, nil, PrepayOptions{AllowMockNotify: true}, nil, nil), repo, orders, orderID
}

func TestNotifyPayment_Success(t *testing.T) {
	uc, repo, _, orderID := newFixture(orderbiz.StatusPendingPayment)
	txID := "4200000001"
	raw := `{"trade_state":"SUCCESS"}`
	got, err := uc.NotifyPayment(context.Background(), &Payment{
		OrderID:       orderID,
		TransactionID: &txID,
		Amount:        98000,
		Status:        StatusSuccess,
		RawCallback:   &raw,
	})
	if err != nil {
		t.Fatalf("支付回调处理失败: %v", err)
	}
	if got.Type != TypePay || got.Status != StatusSuccess {
		t.Fatalf("流水类型/状态异常: type=%s status=%s", got.Type, got.Status)
	}
	if got.TransactionID == nil || *got.TransactionID != txID {
		t.Fatalf("交易号未写入: %v", got.TransactionID)
	}
	if got.NotifiedAt == nil {
		t.Fatal("应记录 notified_at")
	}
	if repo.recordCalls != 1 {
		t.Fatalf("应调用一次入账，实际=%d", repo.recordCalls)
	}
}

func TestNotifyPayment_IdempotentByTransactionID(t *testing.T) {
	uc, repo, orders, orderID := newFixture(orderbiz.StatusPendingPayment)
	existingID := uuid.New()
	txID := "4200000009"
	repo.items[existingID] = &Payment{
		ID: existingID, OrderID: orderID, Type: TypePay, TransactionID: &txID,
		Amount: 98000, Status: StatusSuccess,
	}
	// 即使订单已支付（非 pending），同一交易号重复回调也应幂等返回原流水
	orders.items[orderID].Status = orderbiz.StatusPaid
	got, err := uc.NotifyPayment(context.Background(), &Payment{
		OrderID: orderID, TransactionID: &txID, Amount: 98000, Status: StatusSuccess,
	})
	if err != nil {
		t.Fatalf("重复回调应幂等: %v", err)
	}
	if got.ID != existingID {
		t.Fatalf("应返回已有流水 %s，实际=%s", existingID, got.ID)
	}
	if repo.recordCalls != 0 {
		t.Fatalf("幂等回调不应再次入账，实际=%d", repo.recordCalls)
	}
	if orders.findCalls != 0 {
		t.Fatalf("幂等回调不应再查订单，实际=%d", orders.findCalls)
	}
}

func TestNotifyPayment_Validation(t *testing.T) {
	uc, _, _, orderID := newFixture(orderbiz.StatusPendingPayment)
	txID := "4200000001"
	cases := []struct {
		name string
		in   *Payment
	}{
		{name: "空请求", in: nil},
		{name: "缺订单", in: &Payment{TransactionID: &txID, Amount: 100, Status: StatusSuccess}},
		{name: "缺交易号", in: &Payment{OrderID: orderID, Amount: 100, Status: StatusSuccess}},
		{name: "非法状态", in: &Payment{OrderID: orderID, TransactionID: &txID, Amount: 100, Status: "unknown"}},
		{name: "非法类型", in: &Payment{OrderID: orderID, Type: TypeRefund, TransactionID: &txID, Amount: 100, Status: StatusSuccess}},
		{name: "负金额", in: &Payment{OrderID: orderID, TransactionID: &txID, Amount: -1, Status: StatusSuccess}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.NotifyPayment(context.Background(), tc.in)
			requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_PARAMETER.String())
		})
	}
}

func TestNotifyPayment_OrderChecks(t *testing.T) {
	// 订单不存在
	uc, _, _, _ := newFixture(orderbiz.StatusPendingPayment)
	txID := "4200000002"
	_, err := uc.NotifyPayment(context.Background(), &Payment{
		OrderID: uuid.New(), TransactionID: &txID, Amount: 100, Status: StatusSuccess,
	})
	requirePaymentReason(t, err, orderbiz.ErrOrderNotFound.Reason)

	// 订单状态不允许（已支付 / 已取消）
	for _, status := range []orderbiz.OrderStatus{orderbiz.StatusPaid, orderbiz.StatusCanceled} {
		uc, _, _, orderID := newFixture(status)
		_, err := uc.NotifyPayment(context.Background(), &Payment{
			OrderID: orderID, TransactionID: &txID, Amount: 98000, Status: StatusSuccess,
		})
		requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_STATUS.String())
	}

	// 成功回调金额与订单金额不一致
	uc2, _, _, orderID := newFixture(orderbiz.StatusPendingPayment)
	_, err = uc2.NotifyPayment(context.Background(), &Payment{
		OrderID: orderID, TransactionID: &txID, Amount: 100, Status: StatusSuccess,
	})
	requirePaymentReason(t, err, paymentv1.ErrorReason_INVALID_PAYMENT_PARAMETER.String())

	// 失败回调不要求金额一致，且入账
	txFail := "4200000003"
	got, err := uc2.NotifyPayment(context.Background(), &Payment{
		OrderID: orderID, TransactionID: &txFail, Amount: 0, Status: StatusFailed,
	})
	if err != nil {
		t.Fatalf("失败回调应允许入账: %v", err)
	}
	if got.Status != StatusFailed || got.Type != TypePay {
		t.Fatalf("失败回调结果异常: %+v", got)
	}
}

func TestGetListPayment(t *testing.T) {
	uc, repo, _, orderID := newFixture(orderbiz.StatusPendingPayment)
	txID := "4200000001"
	created, err := uc.NotifyPayment(context.Background(), &Payment{
		OrderID: orderID, TransactionID: &txID, Amount: 98000, Status: StatusSuccess,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := uc.GetPayment(context.Background(), created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("查询流水失败: %+v err=%v", got, err)
	}
	list, err := uc.ListPayments(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("流水列表异常: len=%d err=%v", len(list), err)
	}
	_, err = uc.GetPayment(context.Background(), uuid.New())
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_NOT_FOUND.String())
	_ = repo
}

var _ PaymentRepo = (*fakePaymentRepo)(nil)

func TestNotifyPayment_DisabledWhenMockNotifyNotAllowed(t *testing.T) {
	orders := &fakeOrderRepo{items: make(map[uuid.UUID]*orderbiz.Order)}
	orderID := uuid.New()
	orders.items[orderID] = &orderbiz.Order{
		ID: orderID, OrderNo: "20270101093000000099", Status: orderbiz.StatusPendingPayment, Amount: 100,
	}
	repo := newFakePaymentRepo()
	uc := NewPaymentUsecase(repo, orders, nil, nil, PrepayOptions{AllowMockNotify: false}, nil, nil)
	txID := "4200009999"
	_, err := uc.NotifyPayment(context.Background(), &Payment{
		OrderID: orderID, TransactionID: &txID, Amount: 100, Status: StatusSuccess,
	})
	requirePaymentReason(t, err, paymentv1.ErrorReason_PAYMENT_MOCK_NOTIFY_DISABLED.String())
	if repo.recordCalls != 0 {
		t.Fatalf("禁用模拟回调时不应入账，实际调用 %d 次", repo.recordCalls)
	}
}
