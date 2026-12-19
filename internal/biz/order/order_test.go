package order

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	orderv1 "github.com/welcomemonth/uwum-elite/api/order/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

type fakeOrderRepo struct {
	items       map[uuid.UUID]*Order
	createCalls int
	payCalls    int
	cancelCalls int
}

func newFakeOrderRepo() *fakeOrderRepo {
	return &fakeOrderRepo{items: make(map[uuid.UUID]*Order)}
}

func (r *fakeOrderRepo) FindByID(_ context.Context, id uuid.UUID) (*Order, error) {
	o, ok := r.items[id]
	if !ok {
		return nil, ErrOrderNotFound
	}
	return cloneOrder(o), nil
}

func (r *fakeOrderRepo) FindByOrderNo(_ context.Context, orderNo string) (*Order, error) {
	for _, o := range r.items {
		if o.OrderNo == orderNo {
			return cloneOrder(o), nil
		}
	}
	return nil, ErrOrderNotFound
}

func (r *fakeOrderRepo) FindByUserAndRequest(_ context.Context, userID uuid.UUID, requestID string) (*Order, error) {
	for _, o := range r.items {
		if o.UserID != nil && *o.UserID == userID && o.RequestID != nil && *o.RequestID == requestID {
			return cloneOrder(o), nil
		}
	}
	return nil, ErrOrderNotFound
}

func (r *fakeOrderRepo) ListOrders(context.Context, ...biz.ListOption) ([]*Order, error) {
	out := make([]*Order, 0, len(r.items))
	for _, o := range r.items {
		out = append(out, cloneOrder(o))
	}
	return out, nil
}

func (r *fakeOrderRepo) ListExpiredPendingOrders(_ context.Context, now time.Time, limit int) ([]*Order, error) {
	out := make([]*Order, 0)
	for _, o := range r.items {
		if o.Status != StatusPendingPayment {
			continue
		}
		expired := false
		if o.ExpireAt != nil {
			expired = !o.ExpireAt.After(now)
		} else if !o.CreatedAt.IsZero() {
			expired = !o.CreatedAt.Add(DefaultOrderExpireMinutes * time.Minute).After(now)
		}
		if expired {
			out = append(out, cloneOrder(o))
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *fakeOrderRepo) CreateOrder(_ context.Context, o *Order) (*Order, error) {
	r.createCalls++
	if o.ID == uuid.Nil {
		o.ID = uuid.New()
	}
	now := time.Now()
	for i := range o.Items {
		o.Items[i].ID = uuid.New()
		o.Items[i].OrderID = o.ID
		o.Items[i].CreatedAt = now
	}
	cp := cloneOrder(o)
	cp.CreatedAt = now
	cp.UpdatedAt = now
	r.items[cp.ID] = cp
	return cloneOrder(cp), nil
}

func (r *fakeOrderRepo) SetPrepayID(_ context.Context, id uuid.UUID, prepayID string) (string, bool, error) {
	o, ok := r.items[id]
	if !ok {
		return "", false, ErrOrderNotFound
	}
	if o.Status != StatusPendingPayment {
		return "", false, ErrInvalidOrderStatus
	}
	if o.PrepayID != nil && *o.PrepayID != "" {
		return *o.PrepayID, false, nil
	}
	v := prepayID
	o.PrepayID = &v
	return prepayID, true, nil
}

func (r *fakeOrderRepo) CancelOrderWithRegistrations(_ context.Context, id uuid.UUID, reason *string, now time.Time) (*Order, []uuid.UUID, error) {
	r.cancelCalls++
	o, ok := r.items[id]
	if !ok {
		return nil, nil, ErrOrderNotFound
	}
	if o.Status == StatusCanceled {
		return cloneOrder(o), []uuid.UUID{}, nil
	}
	if o.Status != StatusPendingPayment {
		return nil, nil, ErrInvalidOrderStatus
	}
	o.Status = StatusCanceled
	o.CanceledAt = &now
	if reason != nil {
		v := *reason
		o.CancelReason = &v
	}
	regs := make([]uuid.UUID, 0)
	for _, it := range o.Items {
		if it != nil && it.ItemType == ItemTypeRegistrationFee && it.RefID != nil {
			regs = append(regs, *it.RefID)
		}
	}
	return cloneOrder(o), regs, nil
}

func (r *fakeOrderRepo) RefreshPrepayID(_ context.Context, id uuid.UUID, expectedOld, prepayID string) (string, bool, error) {
	o, ok := r.items[id]
	if !ok {
		return "", false, ErrOrderNotFound
	}
	if o.Status != StatusPendingPayment {
		return "", false, ErrInvalidOrderStatus
	}
	cur := ""
	if o.PrepayID != nil {
		cur = *o.PrepayID
	}
	if cur != expectedOld {
		if cur != "" {
			return cur, false, nil
		}
		return "", false, ErrInvalidOrderStatus
	}
	v := prepayID
	o.PrepayID = &v
	o.UpdatedAt = time.Now()
	return prepayID, true, nil
}

func (r *fakeOrderRepo) PayOrder(_ context.Context, id uuid.UUID, now time.Time) (*Order, error) {
	r.payCalls++
	o, ok := r.items[id]
	if !ok {
		return nil, ErrOrderNotFound
	}
	o.Status = StatusPaid
	o.PaidAt = &now
	o.UpdatedAt = now
	return cloneOrder(o), nil
}

func (r *fakeOrderRepo) CancelOrder(_ context.Context, id uuid.UUID, reason *string, now time.Time) (*Order, error) {
	r.cancelCalls++
	o, ok := r.items[id]
	if !ok {
		return nil, ErrOrderNotFound
	}
	if reason != nil {
		v := *reason
		o.CancelReason = &v
	}
	o.Status = StatusCanceled
	o.CanceledAt = &now
	o.UpdatedAt = now
	return cloneOrder(o), nil
}

func cloneOrder(o *Order) *Order {
	cp := *o
	cp.Items = make([]*OrderItem, 0, len(o.Items))
	for _, it := range o.Items {
		icp := *it
		cp.Items = append(cp.Items, &icp)
	}
	return &cp
}

func requireOrderReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestCreateOrder_ComputesAmountsAndSnapshots(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrderUsecase(repo, nil)
	addonRef := uuid.New()
	regRef := uuid.New()

	got, err := uc.CreateOrder(context.Background(), &Order{
		Items: []*OrderItem{
			{ItemType: ItemTypeAddOn, RefID: &addonRef, NameSnapshot: " 赛事摄影 ", UnitPrice: 29900, Quantity: 2},
			{ItemType: ItemTypeRegistrationFee, RefID: &regRef, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1},
		},
	})
	if err != nil {
		t.Fatalf("创建订单失败: %v", err)
	}
	if got.Amount != 157800 {
		t.Fatalf("订单总额应为 157800，实际=%d", got.Amount)
	}
	if len(got.Items) != 2 {
		t.Fatalf("应保留 2 条明细，实际=%d", len(got.Items))
	}
	if got.Items[0].Amount != 59800 || got.Items[1].Amount != 98000 {
		t.Fatalf("明细金额计算异常: %d / %d", got.Items[0].Amount, got.Items[1].Amount)
	}
	if got.Items[0].NameSnapshot != "赛事摄影" {
		t.Fatalf("明细名称应去除首尾空白，实际=%q", got.Items[0].NameSnapshot)
	}
	if got.Status != StatusPendingPayment || got.Source != SourceMiniapp {
		t.Fatalf("初始状态/来源异常: status=%s source=%s", got.Status, got.Source)
	}
	if got.ExpireAt == nil {
		t.Fatal("未显式传 expire_at 时应写入默认有效期")
	}
	if remaining := time.Until(*got.ExpireAt); remaining < 14*time.Minute || remaining > 16*time.Minute {
		t.Fatalf("默认有效期应约为 %d 分钟，实际剩余 %v", DefaultOrderExpireMinutes, remaining)
	}
	if len(got.OrderNo) != 22 || strings.Trim(got.OrderNo, "0123456789") != "" {
		t.Fatalf("order_no 应为 22 位数字，实际=%q", got.OrderNo)
	}
	for _, it := range got.Items {
		if it.OrderID != got.ID || it.ID == uuid.Nil {
			t.Fatalf("明细归属/主键未写入: %+v", it)
		}
	}
}

func TestCreateOrder_Validation(t *testing.T) {
	uc := NewOrderUsecase(newFakeOrderRepo(), nil)
	ref := uuid.New()
	cases := []struct {
		name string
		in   *Order
	}{
		{name: "空订单", in: nil},
		{name: "无明细", in: &Order{}},
		{name: "非法来源", in: &Order{Source: "web", Items: []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x"}}}},
		{name: "非法明细类型", in: &Order{Items: []*OrderItem{{ItemType: "other", NameSnapshot: "x"}}}},
		{name: "空明细名称", in: &Order{Items: []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "  "}}}},
		{name: "负单价", in: &Order{Items: []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x", UnitPrice: -1, Quantity: 1}}}},
		{name: "数量为 0", in: &Order{Items: []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x", Quantity: 0}}}},
		{name: "有幂等键无用户", in: &Order{RequestID: strPtr("req-1"), Items: []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x", Quantity: 1}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.CreateOrder(context.Background(), tc.in)
			requireOrderReason(t, err, orderv1.ErrorReason_INVALID_ORDER_PARAMETER.String())
		})
	}

	// 同订单同类型同 ref 重复：冲突
	_, err := uc.CreateOrder(context.Background(), &Order{Items: []*OrderItem{
		{ItemType: ItemTypeAddOn, RefID: &ref, NameSnapshot: "x", Quantity: 1},
		{ItemType: ItemTypeAddOn, RefID: &ref, NameSnapshot: "y", Quantity: 1},
	}})
	requireOrderReason(t, err, orderv1.ErrorReason_ORDER_ITEM_DUPLICATE.String())

	// 同 ref 不同明细类型允许；ref 为空允许重复
	if _, err := uc.CreateOrder(context.Background(), &Order{Items: []*OrderItem{
		{ItemType: ItemTypeAddOn, RefID: &ref, NameSnapshot: "x", Quantity: 1},
		{ItemType: ItemTypeRegistrationFee, RefID: &ref, NameSnapshot: "y", Quantity: 1},
		{ItemType: ItemTypeAddOn, NameSnapshot: "z", Quantity: 1},
		{ItemType: ItemTypeAddOn, NameSnapshot: "w", Quantity: 1},
	}}); err != nil {
		t.Fatalf("合法明细组合应允许: %v", err)
	}
}

func TestCreateOrder_IdempotentRequest(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrderUsecase(repo, nil)
	userID := uuid.New()
	existing := &Order{
		ID: uuid.New(), OrderNo: "2027010109300012345678", UserID: &userID,
		Status: StatusPendingPayment, Source: SourceMiniapp, Amount: 100,
		RequestID: strPtr("req-1"),
		Items:     []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x", UnitPrice: 100, Quantity: 1, Amount: 100}},
	}
	repo.items[existing.ID] = existing

	got, err := uc.CreateOrder(context.Background(), &Order{
		UserID:    &userID,
		RequestID: strPtr("req-1"),
		Items:     []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x", UnitPrice: 100, Quantity: 1}},
	})
	if err != nil {
		t.Fatalf("幂等提交失败: %v", err)
	}
	if got.ID != existing.ID {
		t.Fatalf("幂等提交应返回已有订单 %s，实际=%s", existing.ID, got.ID)
	}
	if repo.createCalls != 0 {
		t.Fatalf("命中幂等键不应创建新订单，实际创建 %d 次", repo.createCalls)
	}

	// 不同用户可使用相同 request_id
	otherUser := uuid.New()
	if _, err := uc.CreateOrder(context.Background(), &Order{
		UserID:    &otherUser,
		RequestID: strPtr("req-1"),
		Items:     []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x", UnitPrice: 100, Quantity: 1}},
	}); err != nil {
		t.Fatalf("不同用户相同幂等键应允许: %v", err)
	}
}

func TestPayOrder(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrderUsecase(repo, nil)
	created, err := uc.CreateOrder(context.Background(), &Order{
		Items: []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x", UnitPrice: 100, Quantity: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	paid, err := uc.PayOrder(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("支付确认失败: %v", err)
	}
	if paid.Status != StatusPaid || paid.PaidAt == nil {
		t.Fatalf("支付结果异常: status=%s paidAt=%v", paid.Status, paid.PaidAt)
	}
	// 重复支付被拒绝且不再调用仓储
	_, err = uc.PayOrder(context.Background(), created.ID)
	requireOrderReason(t, err, orderv1.ErrorReason_INVALID_ORDER_STATUS.String())
	if repo.payCalls != 1 {
		t.Fatalf("状态不允许时不应调用仓储，实际=%d", repo.payCalls)
	}
}

func TestCancelOrder(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrderUsecase(repo, nil)
	created, err := uc.CreateOrder(context.Background(), &Order{
		Items: []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x", UnitPrice: 100, Quantity: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 非法取消原因
	_, err = uc.CancelOrder(context.Background(), created.ID, strPtr("other"))
	requireOrderReason(t, err, orderv1.ErrorReason_INVALID_ORDER_PARAMETER.String())

	canceled, err := uc.CancelOrder(context.Background(), created.ID, strPtr(CancelReasonUserCancel))
	if err != nil {
		t.Fatalf("取消订单失败: %v", err)
	}
	if canceled.Status != StatusCanceled || canceled.CanceledAt == nil || canceled.CancelReason == nil ||
		*canceled.CancelReason != CancelReasonUserCancel {
		t.Fatalf("取消结果异常: %+v", canceled)
	}
	// 重复取消幂等：不重新调用仓储、保留原取消原因
	again, err := uc.CancelOrder(context.Background(), created.ID, strPtr(CancelReasonSystem))
	if err != nil {
		t.Fatalf("重复取消应幂等: %v", err)
	}
	if again.Status != StatusCanceled || again.CancelReason == nil || *again.CancelReason != CancelReasonUserCancel {
		t.Fatalf("重复取消不应改写原因: %+v", again.CancelReason)
	}
	if repo.cancelCalls != 1 {
		t.Fatalf("重复取消不应再次调用仓储，实际=%d", repo.cancelCalls)
	}

	// 已支付订单不可取消
	paidOrder, err := uc.CreateOrder(context.Background(), &Order{
		Items: []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "y", UnitPrice: 100, Quantity: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.PayOrder(context.Background(), paidOrder.ID); err != nil {
		t.Fatal(err)
	}
	_, err = uc.CancelOrder(context.Background(), paidOrder.ID, nil)
	requireOrderReason(t, err, orderv1.ErrorReason_INVALID_ORDER_STATUS.String())
}

func TestOrder_NotFound(t *testing.T) {
	uc := NewOrderUsecase(newFakeOrderRepo(), nil)
	_, err := uc.GetOrder(context.Background(), uuid.New())
	requireOrderReason(t, err, orderv1.ErrorReason_ORDER_NOT_FOUND.String())
	_, err = uc.PayOrder(context.Background(), uuid.New())
	requireOrderReason(t, err, orderv1.ErrorReason_ORDER_NOT_FOUND.String())
	_, err = uc.CancelOrder(context.Background(), uuid.New(), nil)
	requireOrderReason(t, err, orderv1.ErrorReason_ORDER_NOT_FOUND.String())
}

func strPtr(s string) *string { return &s }

var _ OrderRepo = (*fakeOrderRepo)(nil)

func TestCreateOrder_PreservesExplicitExpireAt(t *testing.T) {
	repo := newFakeOrderRepo()
	uc := NewOrderUsecase(repo, nil)
	expire := time.Now().UTC().Add(45 * time.Minute)
	got, err := uc.CreateOrder(context.Background(), &Order{
		ExpireAt: &expire,
		Items:    []*OrderItem{{ItemType: ItemTypeAddOn, NameSnapshot: "x", UnitPrice: 100, Quantity: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.ExpireAt == nil || !got.ExpireAt.Equal(expire) {
		t.Fatalf("显式 expire_at 不应被覆盖: got=%v want=%v", got.ExpireAt, expire)
	}
}
