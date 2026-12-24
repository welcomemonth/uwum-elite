package institution

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
)

// fakeCommissionRepo 是佣金仓储的内存替身，模拟 order_item_id 唯一约束。
type fakeCommissionEvent struct {
	Status    string
	UpdatedAt time.Time
}

type fakeCommissionRepo struct {
	items       map[uuid.UUID]*InstitutionCommission
	byOrderItem map[uuid.UUID]uuid.UUID
	orders      map[uuid.UUID]*CommissionOrder
	events      map[uuid.UUID]*fakeCommissionEvent
	createCalls int
	createErr   error
	settleCalls []fakeSettleCall
}

type fakeSettleCall struct {
	EventStatus    string
	FinishedBefore time.Time
	EventID        *uuid.UUID
}

func newFakeCommissionRepo() *fakeCommissionRepo {
	return &fakeCommissionRepo{
		items:       make(map[uuid.UUID]*InstitutionCommission),
		byOrderItem: make(map[uuid.UUID]uuid.UUID),
		orders:      make(map[uuid.UUID]*CommissionOrder),
		events:      make(map[uuid.UUID]*fakeCommissionEvent),
	}
}

func cloneCommission(in *InstitutionCommission) *InstitutionCommission {
	if in == nil {
		return nil
	}
	out := *in
	if in.RegistrationID != nil {
		v := *in.RegistrationID
		out.RegistrationID = &v
	}
	if in.PlayerNameSnapshot != nil {
		v := *in.PlayerNameSnapshot
		out.PlayerNameSnapshot = &v
	}
	if in.SettledAt != nil {
		v := *in.SettledAt
		out.SettledAt = &v
	}
	if in.CanceledAt != nil {
		v := *in.CanceledAt
		out.CanceledAt = &v
	}
	if in.CancelReason != nil {
		v := *in.CancelReason
		out.CancelReason = &v
	}
	return &out
}

func cloneCommissionOrderItem(in *CommissionOrderItem) *CommissionOrderItem {
	if in == nil {
		return nil
	}
	out := *in
	if in.RegistrationID != nil {
		v := *in.RegistrationID
		out.RegistrationID = &v
	}
	return &out
}

func (r *fakeCommissionRepo) FindByID(_ context.Context, id uuid.UUID) (*InstitutionCommission, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionCommissionNotFound
	}
	return cloneCommission(it), nil
}

func (r *fakeCommissionRepo) FindByOrderItemID(_ context.Context, orderItemID uuid.UUID) (*InstitutionCommission, error) {
	id, ok := r.byOrderItem[orderItemID]
	if !ok {
		return nil, ErrInstitutionCommissionNotFound
	}
	return cloneCommission(r.items[id]), nil
}

func (r *fakeCommissionRepo) ListCommissions(_ context.Context, _ ...biz.ListOption) ([]*InstitutionCommission, error) {
	out := make([]*InstitutionCommission, 0, len(r.items))
	for _, it := range r.items {
		out = append(out, cloneCommission(it))
	}
	return out, nil
}

func (r *fakeCommissionRepo) CreateCommission(_ context.Context, in *InstitutionCommission) (*InstitutionCommission, bool, error) {
	r.createCalls++
	if r.createErr != nil {
		return nil, false, r.createErr
	}
	if id, ok := r.byOrderItem[in.OrderItemID]; ok {
		return cloneCommission(r.items[id]), false, nil
	}
	stored := cloneCommission(in)
	if stored.ID == uuid.Nil {
		stored.ID = uuid.New()
	}
	if stored.Status == "" {
		stored.Status = CommissionStatusPending
	}
	now := time.Now().UTC()
	if stored.CreatedAt.IsZero() {
		stored.CreatedAt = now
	}
	stored.UpdatedAt = now
	r.items[stored.ID] = stored
	r.byOrderItem[stored.OrderItemID] = stored.ID
	return cloneCommission(stored), true, nil
}

func (r *fakeCommissionRepo) LoadOrderForAccrual(_ context.Context, orderID uuid.UUID) (*CommissionOrder, error) {
	o, ok := r.orders[orderID]
	if !ok {
		return nil, orderbiz.ErrOrderNotFound
	}
	out := &CommissionOrder{OrderID: o.OrderID, Status: o.Status}
	for _, it := range o.Items {
		out.Items = append(out.Items, cloneCommissionOrderItem(it))
	}
	return out, nil
}

func (r *fakeCommissionRepo) FindBackfillableItems(_ context.Context, eventID, playerID uuid.UUID) ([]*CommissionOrderItem, error) {
	out := make([]*CommissionOrderItem, 0)
	for _, o := range r.orders {
		for _, it := range o.Items {
			if it.EventID == eventID && it.PlayerID == playerID {
				out = append(out, cloneCommissionOrderItem(it))
			}
		}
	}
	return out, nil
}

func (r *fakeCommissionRepo) CancelCommission(_ context.Context, id uuid.UUID, reason *string, now time.Time) (*InstitutionCommission, bool, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionCommissionNotFound
	}
	if it.Status == CommissionStatusCanceled {
		return cloneCommission(it), false, nil
	}
	if it.Status != CommissionStatusPending {
		return nil, false, ErrInstitutionCommissionNotCancelable
	}
	updated := cloneCommission(it)
	updated.Status = CommissionStatusCanceled
	canceledAt := now
	updated.CanceledAt = &canceledAt
	updated.UpdatedAt = now
	if reason != nil {
		v := *reason
		updated.CancelReason = &v
	}
	r.items[id] = updated
	return cloneCommission(updated), true, nil
}

func (r *fakeCommissionRepo) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func (r *fakeCommissionRepo) FindByOrderID(_ context.Context, orderID uuid.UUID) ([]*InstitutionCommission, error) {
	out := make([]*InstitutionCommission, 0)
	for _, it := range r.items {
		if it.OrderID == orderID {
			out = append(out, cloneCommission(it))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (r *fakeCommissionRepo) FindSettleEligibleCommissions(
	_ context.Context,
	eventStatus string,
	finishedBefore time.Time,
	eventID *uuid.UUID,
) ([]*InstitutionCommission, error) {
	r.settleCalls = append(r.settleCalls, fakeSettleCall{
		EventStatus: eventStatus, FinishedBefore: finishedBefore, EventID: eventID,
	})
	out := make([]*InstitutionCommission, 0)
	for _, it := range r.items {
		if it.Status != CommissionStatusPending {
			continue
		}
		if eventID != nil && it.EventID != *eventID {
			continue
		}
		ev, ok := r.events[it.EventID]
		if !ok || ev.Status != eventStatus || ev.UpdatedAt.After(finishedBefore) {
			continue
		}
		out = append(out, cloneCommission(it))
	}
	return out, nil
}

func (r *fakeCommissionRepo) SettleCommission(_ context.Context, id uuid.UUID, now time.Time) (*InstitutionCommission, bool, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionCommissionNotFound
	}
	if it.Status != CommissionStatusPending {
		return cloneCommission(it), false, nil
	}
	updated := cloneCommission(it)
	updated.Status = CommissionStatusSettled
	settledAt := now
	updated.SettledAt = &settledAt
	updated.UpdatedAt = now
	r.items[id] = updated
	return cloneCommission(updated), true, nil
}

func (r *fakeCommissionRepo) UpdatePendingCommissionForRefund(
	_ context.Context,
	id uuid.UUID,
	expectedCommissionAmount, newBaseAmount, newCommissionAmount int64,
	cancel bool,
	reason *string,
	now time.Time,
) (*InstitutionCommission, bool, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionCommissionNotFound
	}
	if it.Status != CommissionStatusPending || it.CommissionAmount != expectedCommissionAmount {
		return cloneCommission(it), false, nil
	}
	updated := cloneCommission(it)
	updated.BaseAmount = newBaseAmount
	updated.CommissionAmount = newCommissionAmount
	updated.UpdatedAt = now
	if cancel {
		updated.Status = CommissionStatusCanceled
		canceledAt := now
		updated.CanceledAt = &canceledAt
		if reason != nil {
			v := *reason
			updated.CancelReason = &v
		}
	}
	r.items[id] = updated
	return cloneCommission(updated), true, nil
}

func (r *fakeCommissionRepo) UpdatePendingCommissionAmount(
	_ context.Context,
	id uuid.UUID,
	expectedCommissionAmount, newCommissionAmount int64,
	now time.Time,
) (*InstitutionCommission, bool, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionCommissionNotFound
	}
	if it.Status != CommissionStatusPending || it.CommissionAmount != expectedCommissionAmount {
		return cloneCommission(it), false, nil
	}
	updated := cloneCommission(it)
	updated.CommissionAmount = newCommissionAmount
	updated.UpdatedAt = now
	r.items[id] = updated
	return cloneCommission(updated), true, nil
}

func (r *fakeCommissionRepo) UpdateSettledCommissionReversal(
	_ context.Context,
	id uuid.UUID,
	expectedReversedAmount, newReversedAmount int64,
	status string,
	now time.Time,
) (*InstitutionCommission, bool, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionCommissionNotFound
	}
	if (it.Status != CommissionStatusSettled && it.Status != CommissionStatusPartiallyReversed) ||
		it.ReversedAmount != expectedReversedAmount {
		return cloneCommission(it), false, nil
	}
	updated := cloneCommission(it)
	updated.ReversedAmount = newReversedAmount
	updated.Status = status
	updated.UpdatedAt = now
	r.items[id] = updated
	return cloneCommission(updated), true, nil
}

// fakeCommissionSettingRepo 是 settings 仓储的测试替身。
type fakeCommissionSettingRepo struct {
	items map[string]*systembiz.Content
	err   error
}

func newFakeCommissionSettingRepo() *fakeCommissionSettingRepo {
	return &fakeCommissionSettingRepo{items: make(map[string]*systembiz.Content)}
}

func (r *fakeCommissionSettingRepo) FindSetting(_ context.Context, key string) (*systembiz.Content, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.items[key], nil
}

func (r *fakeCommissionSettingRepo) SaveSetting(_ context.Context, key, value string, now time.Time) (*systembiz.Content, error) {
	c := &systembiz.Content{Key: key, Value: value, CreatedAt: &now, UpdatedAt: &now}
	r.items[key] = c
	return c, nil
}

func (r *fakeCommissionSettingRepo) set(key, value string) {
	r.items[key] = &systembiz.Content{Key: key, Value: value}
}

type commissionFixture struct {
	uc           *CommissionUsecase
	repo         *fakeCommissionRepo
	instRepo     *fakeInstitutionRepo
	attrRepo     *fakeAttributionRepo
	rateRepo     *fakeInstitutionRateRepo
	settings     *fakeCommissionSettingRepo
	balanceRepo  *fakeBalanceRepo
	recorder     *fakeBalanceAuditRecorder
	institution  *Institution
	eventID      uuid.UUID
	otherEventID uuid.UUID
	playerID     uuid.UUID
	regID        uuid.UUID
	attribution  *EventStudentInstitution
}

func newCommissionFixture(t *testing.T) *commissionFixture {
	t.Helper()
	repo := newFakeCommissionRepo()
	instRepo := newFakeRepo()
	attrRepo := newFakeAttributionRepo()
	rateRepo := newFakeRateRepo()
	settings := newFakeCommissionSettingRepo()

	inst := instRepo.seed(&Institution{
		Name:           "返点测试机构",
		CommissionRate: 1000,
		Status:         StatusActive,
	})
	eventID := uuid.New()
	otherEventID := uuid.New()
	playerID := uuid.New()
	regID := uuid.New()
	attr, err := attrRepo.CreateAttribution(context.Background(), &EventStudentInstitution{
		EventID:       eventID,
		PlayerID:      playerID,
		InstitutionID: inst.ID,
		Source:        SourceAdmin,
		Status:        StatusAttributionActive,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 认领仅支持已结束赛事，默认赛事为 finished；otherEventID 保持未结束用于对照
	events := &fakeEventRepo{events: map[uuid.UUID]*eventbiz.Event{
		eventID:      {ID: eventID, Status: eventbiz.EventStatusFinished},
		otherEventID: {ID: otherEventID, Status: eventbiz.EventStatusOngoing},
	}}
	rates := NewInstitutionRateUsecase(rateRepo, instRepo, nil, nil)
	balanceRepo := newFakeBalanceRepo()
	balances := NewBalanceUsecase(balanceRepo, nil)
	recorder := &fakeBalanceAuditRecorder{}
	uc := NewCommissionUsecase(repo, attrRepo, instRepo, events, rates, settings, balances, recorder)
	return &commissionFixture{
		uc: uc, repo: repo, instRepo: instRepo, attrRepo: attrRepo,
		rateRepo: rateRepo, settings: settings, balanceRepo: balanceRepo, recorder: recorder, institution: inst,
		eventID: eventID, otherEventID: otherEventID, playerID: playerID,
		regID: regID, attribution: attr,
	}
}

func (f *commissionFixture) seedOrder(orderID uuid.UUID, status string, items ...*CommissionOrderItem) {
	for _, it := range items {
		it.OrderID = orderID
		if it.ItemType == "" {
			it.ItemType = orderbiz.ItemTypeRegistrationFee
		}
		if it.EventID == uuid.Nil {
			it.EventID = f.eventID
		}
		if it.PlayerID == uuid.Nil {
			it.PlayerID = f.playerID
		}
		if it.PlayerName == "" {
			it.PlayerName = "张小雨"
		}
		if it.RegistrationID == nil && it.EventID == f.eventID && it.PlayerID == f.playerID {
			reg := f.regID
			it.RegistrationID = &reg
		}
		if it.OrderItemID == uuid.Nil {
			it.OrderItemID = uuid.New()
		}
	}
	f.repo.orders[orderID] = &CommissionOrder{OrderID: orderID, Status: status, Items: items}
}

func requireCommissionReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望 reason=%s，实际为 nil", want)
	}
	if got := kerrors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestCommissionAccrue_RatePrioritySnapshotAndFloor(t *testing.T) {
	f := newCommissionFixture(t)
	ctx := context.Background()

	// 1. 默认回退机构默认比例 1000，floor(101*1000/10000)=10
	orderA := uuid.New()
	itemA := uuid.New()
	f.seedOrder(orderA, string(orderbiz.StatusPaid), &CommissionOrderItem{
		OrderItemID: itemA, ItemType: orderbiz.ItemTypeRegistrationFee, Amount: 101,
	})
	if err := f.uc.AccrueForOrder(ctx, orderA); err != nil {
		t.Fatalf("按机构默认比例计提失败: %v", err)
	}
	list, _ := f.repo.ListCommissions(ctx)
	if len(list) != 1 {
		t.Fatalf("期望生成 1 条佣金，实际=%d", len(list))
	}
	c := list[0]
	if c.BaseAmount != 101 || c.CommissionRate != 1000 || c.CommissionAmount != 10 {
		t.Fatalf("默认比例/floor 结果异常: %+v", c)
	}
	if c.Status != CommissionStatusPending || c.ReversedAmount != 0 ||
		c.InstitutionID != f.institution.ID || c.AttributionID != f.attribution.ID ||
		c.EventID != f.eventID || c.OrderID != orderA || c.OrderItemID != itemA ||
		c.RegistrationID == nil || *c.RegistrationID != f.regID ||
		c.PlayerNameSnapshot == nil || *c.PlayerNameSnapshot != "张小雨" {
		t.Fatalf("佣金字段异常: %+v", c)
	}
	if c.SettledAt != nil || c.CanceledAt != nil || c.CancelReason != nil {
		t.Fatalf("pending 佣金不应有结算/取消字段: %+v", c)
	}

	// 2. 赛事专属比例覆盖机构默认比例，且历史佣金比例快照不被改写
	f.rateRepo.seed(&InstitutionEventRate{
		EventID: f.eventID, InstitutionID: f.institution.ID, CommissionRate: 2500,
	})
	if got, err := f.repo.FindByID(ctx, c.ID); err != nil || got.CommissionRate != 1000 || got.CommissionAmount != 10 {
		t.Fatalf("历史佣金快照不应随新比例变化: %+v err=%v", got, err)
	}
	orderB := uuid.New()
	f.seedOrder(orderB, string(orderbiz.StatusPaid), &CommissionOrderItem{
		OrderItemID: uuid.New(), ItemType: orderbiz.ItemTypeRegistrationFee, Amount: 98000,
	})
	if err := f.uc.AccrueForOrder(ctx, orderB); err != nil {
		t.Fatalf("按赛事专属比例计提失败: %v", err)
	}
	second, err := f.repo.FindByOrderItemID(ctx, f.repo.orders[orderB].Items[0].OrderItemID)
	if err != nil {
		t.Fatal(err)
	}
	if second.CommissionRate != 2500 || second.CommissionAmount != 24500 || second.BaseAmount != 98000 {
		t.Fatalf("赛事专属比例快照异常: %+v", second)
	}

	// 3. 不同赛事无专属比例时回退机构默认比例
	orderC := uuid.New()
	otherItem := uuid.New()
	otherPlayer := uuid.New()
	f.seedOrder(orderC, string(orderbiz.StatusPaid), &CommissionOrderItem{
		OrderItemID: otherItem, ItemType: orderbiz.ItemTypeRegistrationFee, Amount: 98000,
		EventID: f.otherEventID, PlayerID: otherPlayer,
	})
	// 为 otherEvent 下该选手建立 active 归属
	if _, err := f.attrRepo.CreateAttribution(ctx, &EventStudentInstitution{
		EventID: f.otherEventID, PlayerID: otherPlayer,
		InstitutionID: f.institution.ID, Source: SourceAdmin, Status: StatusAttributionActive,
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.uc.AccrueForOrder(ctx, orderC); err != nil {
		t.Fatalf("其他赛事按机构默认比例计提失败: %v", err)
	}
	third, err := f.repo.FindByOrderItemID(ctx, otherItem)
	if err != nil {
		t.Fatal(err)
	}
	if third.CommissionRate != 1000 || third.CommissionAmount != 9800 {
		t.Fatalf("其他赛事应回退机构默认比例: %+v", third)
	}
}

func TestCommissionAccrue_BillableItemTypesConfigurable(t *testing.T) {
	f := newCommissionFixture(t)
	ctx := context.Background()

	makeOrder := func() (uuid.UUID, uuid.UUID, uuid.UUID) {
		orderID := uuid.New()
		feeItem := uuid.New()
		addonItem := uuid.New()
		f.seedOrder(orderID, string(orderbiz.StatusPaid),
			&CommissionOrderItem{OrderItemID: feeItem, ItemType: orderbiz.ItemTypeRegistrationFee, Amount: 98000},
			&CommissionOrderItem{OrderItemID: addonItem, ItemType: orderbiz.ItemTypeAddOn, Amount: 5000},
		)
		return orderID, feeItem, addonItem
	}

	// 默认仅 registration_fee 计佣
	order1, fee1, addon1 := makeOrder()
	if err := f.uc.AccrueForOrder(ctx, order1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.FindByOrderItemID(ctx, fee1); err != nil {
		t.Fatalf("registration_fee 应生成佣金: %v", err)
	}
	if _, err := f.repo.FindByOrderItemID(ctx, addon1); !errors.Is(err, ErrInstitutionCommissionNotFound) {
		t.Fatalf("默认 add_on 不应生成佣金: %v", err)
	}

	// 非法 JSON 容错：回退默认仅 registration_fee
	f.settings.set(systembiz.SettingCommissionBillableItemTypes, "not-json")
	order2, fee2, addon2 := makeOrder()
	if err := f.uc.AccrueForOrder(ctx, order2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.FindByOrderItemID(ctx, fee2); err != nil {
		t.Fatalf("非法配置应回退默认并计佣 registration_fee: %v", err)
	}
	if _, err := f.repo.FindByOrderItemID(ctx, addon2); !errors.Is(err, ErrInstitutionCommissionNotFound) {
		t.Fatalf("非法配置下 add_on 不应生成佣金: %v", err)
	}

	// 显式配置包含 add_on：两类明细都计佣，add_on 复用订单唯一报名上下文与选手快照
	f.settings.set(systembiz.SettingCommissionBillableItemTypes, `["registration_fee","add_on"]`)
	order3, fee3, addon3 := makeOrder()
	if err := f.uc.AccrueForOrder(ctx, order3); err != nil {
		t.Fatal(err)
	}
	feeComm, err := f.repo.FindByOrderItemID(ctx, fee3)
	if err != nil {
		t.Fatalf("registration_fee 应生成佣金: %v", err)
	}
	addonComm, err := f.repo.FindByOrderItemID(ctx, addon3)
	if err != nil {
		t.Fatalf("配置后 add_on 应生成佣金: %v", err)
	}
	if addonComm.BaseAmount != 5000 || addonComm.CommissionAmount != 500 ||
		addonComm.RegistrationID == nil || *addonComm.RegistrationID != f.regID ||
		addonComm.PlayerNameSnapshot == nil || *addonComm.PlayerNameSnapshot != "张小雨" ||
		feeComm.CommissionAmount != 9800 {
		t.Fatalf("add_on 计佣结果异常: fee=%+v addon=%+v", feeComm, addonComm)
	}

	// 配置仅 add_on：覆盖默认列表，registration_fee 不再计佣
	f.settings.set(systembiz.SettingCommissionBillableItemTypes, `[" add_on "]`)
	order4, fee4, addon4 := makeOrder()
	if err := f.uc.AccrueForOrder(ctx, order4); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.FindByOrderItemID(ctx, fee4); !errors.Is(err, ErrInstitutionCommissionNotFound) {
		t.Fatalf("仅配置 add_on 时 registration_fee 不应计佣: %v", err)
	}
	if _, err := f.repo.FindByOrderItemID(ctx, addon4); err != nil {
		t.Fatalf("仅配置 add_on 时应计佣 add_on: %v", err)
	}

	// 无可解析报名上下文的 add_on 明细跳过
	f.settings.set(systembiz.SettingCommissionBillableItemTypes, `["registration_fee","add_on"]`)
	order5 := uuid.New()
	orphanAddon := uuid.New()
	f.repo.orders[order5] = &CommissionOrder{OrderID: order5, Status: string(orderbiz.StatusPaid), Items: []*CommissionOrderItem{{
		OrderID: order5, OrderItemID: orphanAddon, ItemType: orderbiz.ItemTypeAddOn, Amount: 5000,
	}}}
	if err := f.uc.AccrueForOrder(ctx, order5); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.FindByOrderItemID(ctx, orphanAddon); !errors.Is(err, ErrInstitutionCommissionNotFound) {
		t.Fatalf("无报名上下文的 add_on 不应生成佣金: %v", err)
	}
}

func TestCommissionAccrue_IdempotentByOrderItem(t *testing.T) {
	f := newCommissionFixture(t)
	ctx := context.Background()
	orderID := uuid.New()
	itemID := uuid.New()
	f.seedOrder(orderID, string(orderbiz.StatusPaid), &CommissionOrderItem{
		OrderItemID: itemID, ItemType: orderbiz.ItemTypeRegistrationFee, Amount: 98000,
	})
	if err := f.uc.AccrueForOrder(ctx, orderID); err != nil {
		t.Fatal(err)
	}
	if err := f.uc.AccrueForOrder(ctx, orderID); err != nil {
		t.Fatal(err)
	}
	list, _ := f.repo.ListCommissions(ctx)
	if len(list) != 1 {
		t.Fatalf("重复计提应保持 1 条佣金，实际=%d", len(list))
	}
	if len(f.repo.items) != 1 {
		t.Fatalf("幂等重放不应产生新佣金: %d", len(f.repo.items))
	}
}

func TestCommissionAccrue_SkipsWhenNotEligible(t *testing.T) {
	ctx := context.Background()

	// 订单未支付
	f := newCommissionFixture(t)
	orderID := uuid.New()
	f.seedOrder(orderID, string(orderbiz.StatusPendingPayment), &CommissionOrderItem{Amount: 98000})
	if err := f.uc.AccrueForOrder(ctx, orderID); err != nil {
		t.Fatal(err)
	}
	if len(f.repo.items) != 0 {
		t.Fatalf("未支付订单不应生成佣金: %d", len(f.repo.items))
	}

	// 无归属
	f2 := newCommissionFixture(t)
	otherPlayer := uuid.New()
	order2 := uuid.New()
	f2.seedOrder(order2, string(orderbiz.StatusPaid), &CommissionOrderItem{
		OrderItemID: uuid.New(), Amount: 98000, PlayerID: otherPlayer, RegistrationID: nil,
	})
	if err := f2.uc.AccrueForOrder(ctx, order2); err != nil {
		t.Fatal(err)
	}
	if len(f2.repo.items) != 0 {
		t.Fatalf("无 active 归属不应生成佣金: %d", len(f2.repo.items))
	}

	// 机构非 active
	for _, status := range []string{StatusPending, StatusDisabled} {
		f3 := newCommissionFixture(t)
		f3.institution.Status = status
		f3.instRepo.items[f3.institution.ID].Status = status
		order3 := uuid.New()
		f3.seedOrder(order3, string(orderbiz.StatusPaid), &CommissionOrderItem{OrderItemID: uuid.New(), Amount: 98000})
		if err := f3.uc.AccrueForOrder(ctx, order3); err != nil {
			t.Fatal(err)
		}
		if len(f3.repo.items) != 0 {
			t.Fatalf("机构状态 %s 不应生成佣金: %d", status, len(f3.repo.items))
		}
	}

	// 明细无法解析赛事/选手
	f4 := newCommissionFixture(t)
	order4 := uuid.New()
	f4.repo.orders[order4] = &CommissionOrder{OrderID: order4, Status: string(orderbiz.StatusPaid), Items: []*CommissionOrderItem{{
		OrderID: order4, OrderItemID: uuid.New(), ItemType: orderbiz.ItemTypeRegistrationFee, Amount: 98000,
	}}}
	if err := f4.uc.AccrueForOrder(ctx, order4); err != nil {
		t.Fatal(err)
	}
	if len(f4.repo.items) != 0 {
		t.Fatalf("无报名上下文不应生成佣金: %d", len(f4.repo.items))
	}
}

func TestCommissionAccrue_ErrorsPropagate(t *testing.T) {
	ctx := context.Background()

	// 订单不存在返回订单领域错误
	f := newCommissionFixture(t)
	if err := f.uc.AccrueForOrder(ctx, uuid.New()); !errors.Is(err, orderbiz.ErrOrderNotFound) {
		t.Fatalf("订单不存在应返回 ErrOrderNotFound: %v", err)
	}
	// 空订单 ID
	requireCommissionReason(t, f.uc.AccrueForOrder(ctx, uuid.Nil), institutionv1.ErrorReason_INVALID_INSTITUTION_COMMISSION_PARAMETER.String())

	// 仓储创建失败向上传播
	f2 := newCommissionFixture(t)
	orderID := uuid.New()
	f2.seedOrder(orderID, string(orderbiz.StatusPaid), &CommissionOrderItem{OrderItemID: uuid.New(), Amount: 98000})
	f2.repo.createErr = errors.New("db down")
	if err := f2.uc.AccrueForOrder(ctx, orderID); err == nil || err.Error() != "db down" {
		t.Fatalf("创建失败应向上传播: %v", err)
	}

	// settings 读取失败向上传播（不静默绕过）
	f3 := newCommissionFixture(t)
	order3 := uuid.New()
	f3.seedOrder(order3, string(orderbiz.StatusPaid), &CommissionOrderItem{OrderItemID: uuid.New(), Amount: 98000})
	f3.settings.err = errors.New("settings down")
	if err := f3.uc.AccrueForOrder(ctx, order3); err == nil || err.Error() != "settings down" {
		t.Fatalf("settings 读取失败应向上传播: %v", err)
	}
}

func TestCommissionBackfill_PaidItemsIdempotentAndInactiveSkip(t *testing.T) {
	f := newCommissionFixture(t)
	ctx := context.Background()

	orderID := uuid.New()
	feeItem := uuid.New()
	addonItem := uuid.New()
	f.seedOrder(orderID, string(orderbiz.StatusPaid),
		&CommissionOrderItem{OrderItemID: feeItem, ItemType: orderbiz.ItemTypeRegistrationFee, Amount: 98000},
		&CommissionOrderItem{OrderItemID: addonItem, ItemType: orderbiz.ItemTypeAddOn, Amount: 5000},
	)
	// 另一选手的明细不应被补建
	f.seedOrder(uuid.New(), string(orderbiz.StatusPaid), &CommissionOrderItem{
		OrderItemID: uuid.New(), ItemType: orderbiz.ItemTypeRegistrationFee, Amount: 98000,
		PlayerID: uuid.New(), RegistrationID: nil, PlayerName: "其他人",
	})

	// 先手工生成一条已有佣金，补建应跳过它
	existingID := uuid.New()
	existing := &InstitutionCommission{
		ID: existingID, InstitutionID: f.institution.ID, AttributionID: f.attribution.ID,
		EventID: f.eventID, OrderID: orderID, OrderItemID: feeItem,
		BaseAmount: 98000, CommissionRate: 1000, CommissionAmount: 9800,
		Status: CommissionStatusPending,
	}
	f.repo.items[existingID] = existing
	f.repo.byOrderItem[feeItem] = existingID

	if err := f.uc.BackfillPaidOrderCommissions(
		ctx, f.eventID, f.playerID, f.institution.ID, f.attribution.ID,
	); err != nil {
		t.Fatalf("补建佣金失败: %v", err)
	}
	if len(f.repo.items) != 1 {
		t.Fatalf("默认仅 registration_fee 且已有佣金时不应新增，实际=%d", len(f.repo.items))
	}

	// 清空已有佣金并开启 add_on 计佣
	f.repo.items = make(map[uuid.UUID]*InstitutionCommission)
	f.repo.byOrderItem = make(map[uuid.UUID]uuid.UUID)
	f.settings.set(systembiz.SettingCommissionBillableItemTypes, `["registration_fee","add_on"]`)
	if err := f.uc.BackfillPaidOrderCommissions(
		ctx, f.eventID, f.playerID, f.institution.ID, f.attribution.ID,
	); err != nil {
		t.Fatalf("补建佣金（含 add_on）失败: %v", err)
	}
	if len(f.repo.items) != 2 {
		t.Fatalf("补建应生成 2 条佣金（报名费+增值服务），实际=%d", len(f.repo.items))
	}
	for _, c := range f.repo.items {
		// 已结束赛事的认领佣金应直接结算生效并可提现
		if c.Status != CommissionStatusSettled || c.SettledAt == nil ||
			c.AttributionID != f.attribution.ID ||
			c.InstitutionID != f.institution.ID || c.CommissionRate != 1000 {
			t.Fatalf("补建佣金字段异常: %+v", c)
		}
	}
	// 余额应从冻结转入可提现，且两种状态金额一致
	bal, err := f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if err != nil {
		t.Fatalf("查询余额失败: %v", err)
	}
	if bal.PendingAmount != 0 || bal.AvailableAmount != 10300 {
		t.Fatalf("已结束赛事补建佣金应直接可提现，余额异常: pending=%d available=%d", bal.PendingAmount, bal.AvailableAmount)
	}
	// 再次补建幂等
	if err := f.uc.BackfillPaidOrderCommissions(
		ctx, f.eventID, f.playerID, f.institution.ID, f.attribution.ID,
	); err != nil {
		t.Fatal(err)
	}
	if len(f.repo.items) != 2 {
		t.Fatalf("重复补建应幂等，实际=%d", len(f.repo.items))
	}

	// 机构非 active：跳过且不报错
	f2 := newCommissionFixture(t)
	f2.institution.Status = StatusDisabled
	f2.instRepo.items[f2.institution.ID].Status = StatusDisabled
	f2.seedOrder(uuid.New(), string(orderbiz.StatusPaid), &CommissionOrderItem{OrderItemID: uuid.New(), Amount: 98000})
	if err := f2.uc.BackfillPaidOrderCommissions(
		ctx, f2.eventID, f2.playerID, f2.institution.ID, f2.attribution.ID,
	); err != nil {
		t.Fatalf("机构非 active 补建应跳过: %v", err)
	}
	if len(f2.repo.items) != 0 {
		t.Fatalf("机构非 active 不应补建佣金: %d", len(f2.repo.items))
	}

	// 参数校验
	requireCommissionReason(t, f.uc.BackfillPaidOrderCommissions(
		ctx, uuid.Nil, f.playerID, f.institution.ID, f.attribution.ID,
	), institutionv1.ErrorReason_INVALID_INSTITUTION_COMMISSION_PARAMETER.String())
	requireCommissionReason(t, f.uc.BackfillPaidOrderCommissions(
		ctx, f.eventID, f.playerID, f.institution.ID, uuid.Nil,
	), institutionv1.ErrorReason_INVALID_INSTITUTION_COMMISSION_PARAMETER.String())
}

func TestCommissionUsecase_ListGetAndCalculate(t *testing.T) {
	f := newCommissionFixture(t)
	ctx := context.Background()

	requireCommissionReason(t, func() error {
		_, err := f.uc.GetCommission(ctx, uuid.Nil)
		return err
	}(), institutionv1.ErrorReason_INVALID_INSTITUTION_COMMISSION_ID.String())
	requireCommissionReason(t, func() error {
		_, err := f.uc.GetCommission(ctx, uuid.New())
		return err
	}(), institutionv1.ErrorReason_INSTITUTION_COMMISSION_NOT_FOUND.String())

	orderID := uuid.New()
	f.seedOrder(orderID, string(orderbiz.StatusPaid), &CommissionOrderItem{OrderItemID: uuid.New(), Amount: 98000})
	if err := f.uc.AccrueForOrder(ctx, orderID); err != nil {
		t.Fatal(err)
	}
	list, err := f.uc.ListCommissions(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListCommissions 异常: len=%d err=%v", len(list), err)
	}
	got, err := f.uc.GetCommission(ctx, list[0].ID)
	if err != nil || got.ID != list[0].ID {
		t.Fatalf("GetCommission 异常: %+v err=%v", got, err)
	}

	if got := calculateCommissionAmount(98000, 1000); got != 9800 {
		t.Fatalf("98000*1000/10000 期望 9800，实际=%d", got)
	}
	if got := calculateCommissionAmount(101, 333); got != 3 {
		t.Fatalf("floor(101*333/10000) 期望 3，实际=%d", got)
	}
	if got := calculateCommissionAmount(9999, 9999); got != 9998 {
		t.Fatalf("floor(9999*9999/10000) 期望 9998，实际=%d", got)
	}
	if got := calculateCommissionAmount(0, 1000); got != 0 {
		t.Fatalf("0 基数期望 0，实际=%d", got)
	}
	if got := calculateCommissionAmount(98000, 0); got != 0 {
		t.Fatalf("0 比例期望 0，实际=%d", got)
	}
	for _, status := range []string{
		CommissionStatusPending, CommissionStatusSettled, CommissionStatusCanceled,
		CommissionStatusPartiallyReversed, CommissionStatusReversed,
	} {
		if !ValidCommissionStatus(status) {
			t.Fatalf("合法状态 %s 应通过校验", status)
		}
	}
	if ValidCommissionStatus("bogus") {
		t.Fatal("非法状态不应通过校验")
	}
}

// 编译期断言：CommissionUsecase 同时实现 T05 补建接口与支付事务计佣接口。
var _ CommissionBackfiller = (*CommissionUsecase)(nil)
