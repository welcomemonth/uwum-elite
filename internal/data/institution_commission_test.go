package data

import (
	"context"
	stderrors "errors"
	"strings"
	"testing"
	"time"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	entorder "github.com/welcomemonth/uwum-elite/internal/data/ent/order"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/orderitem"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
)

func requireCommissionDataReason(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", kerrors.Reason(want))
	}
	if got, expected := kerrors.Reason(err), kerrors.Reason(want); got != expected {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", expected, got, err)
	}
}

// failingCommissionAccruer 在支付事务内返回错误，用于验证整体回滚。
type failingCommissionAccruer struct {
	err error
}

func (f failingCommissionAccruer) AccrueForOrder(context.Context, uuid.UUID) error {
	return f.err
}

func newActiveTestInstitution(t *testing.T, d *Data, name string, rate int) *institutionbiz.Institution {
	t.Helper()
	inst, err := NewInstitutionRepo(d).CreateInstitution(context.Background(), &institutionbiz.Institution{
		Name: name, CommissionRate: rate, Status: institutionbiz.StatusActive,
	})
	if err != nil {
		t.Fatalf("创建测试机构失败: %v", err)
	}
	return inst
}

func newNamedTestPlayer(t *testing.T, d *Data, no, name string) uuid.UUID {
	t.Helper()
	po, err := d.db.Player.Create().
		SetPlayerNo(no).
		SetName(name).
		SetIDType("id_card").
		Save(context.Background())
	if err != nil {
		t.Fatalf("创建测试选手失败: %v", err)
	}
	return po.ID
}

func newTestCommissionUsecase(d *Data) *institutionbiz.CommissionUsecase {
	instRepo := NewInstitutionRepo(d)
	rateUC := institutionbiz.NewInstitutionRateUsecase(NewInstitutionRateRepo(d), instRepo, nil, nil)
	balances := institutionbiz.NewBalanceUsecase(NewBalanceRepo(d), nil)
	return institutionbiz.NewCommissionUsecase(
		NewCommissionRepo(d),
		NewAttributionRepo(d),
		instRepo,
		NewEventRepo(d),
		rateUC,
		NewSettingRepo(d),
		balances,
		nil,
	)
}

func TestInstitutionCommissionRepo_CreateIdempotentConstraintsAndList(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewCommissionRepo(d)
	eventID := newTestEvent(t, d, "registering")
	inst := newActiveTestInstitution(t, d, "佣金仓储测试机构", 1000)
	playerName := "张小雨"
	regID := uuid.New()
	orderID := uuid.New()
	itemID := uuid.New()
	attrID := uuid.New()

	in := &institutionbiz.InstitutionCommission{
		InstitutionID:      inst.ID,
		AttributionID:      attrID,
		EventID:            eventID,
		RegistrationID:     &regID,
		OrderID:            orderID,
		OrderItemID:        itemID,
		PlayerNameSnapshot: &playerName,
		BaseAmount:         98000,
		CommissionRate:     1000,
		CommissionAmount:   9800,
		Status:             institutionbiz.CommissionStatusPending,
	}
	created, isNew, err := repo.CreateCommission(ctx, in)
	if err != nil {
		t.Fatalf("创建佣金失败: %v", err)
	}
	if !isNew || created.ID == uuid.Nil || created.Status != institutionbiz.CommissionStatusPending ||
		created.ReversedAmount != 0 || created.BaseAmount != 98000 || created.CommissionAmount != 9800 ||
		created.CommissionRate != 1000 || created.RegistrationID == nil || *created.RegistrationID != regID ||
		created.PlayerNameSnapshot == nil || *created.PlayerNameSnapshot != playerName {
		t.Fatalf("创建结果异常: %+v isNew=%v", created, isNew)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未填充: %+v", created)
	}

	// order_item_id 唯一幂等：重复创建返回已有记录且 created=false
	dup, isNew, err := repo.CreateCommission(ctx, &institutionbiz.InstitutionCommission{
		InstitutionID: inst.ID, AttributionID: attrID, EventID: eventID,
		OrderID: orderID, OrderItemID: itemID, BaseAmount: 123, CommissionRate: 1000,
		CommissionAmount: 12, Status: institutionbiz.CommissionStatusPending,
	})
	if err != nil || isNew || dup.ID != created.ID || dup.BaseAmount != 98000 {
		t.Fatalf("重复 order_item_id 应幂等返回已有记录: dup=%+v isNew=%v err=%v", dup, isNew, err)
	}

	got, err := repo.FindByID(ctx, created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("FindByID 异常: %+v err=%v", got, err)
	}
	gotItem, err := repo.FindByOrderItemID(ctx, itemID)
	if err != nil || gotItem.ID != created.ID {
		t.Fatalf("FindByOrderItemID 异常: %+v err=%v", gotItem, err)
	}
	requireCommissionDataReason(t, func() error {
		_, err := repo.FindByID(ctx, uuid.New())
		return err
	}(), institutionbiz.ErrInstitutionCommissionNotFound)
	requireCommissionDataReason(t, func() error {
		_, err := repo.FindByOrderItemID(ctx, uuid.New())
		return err
	}(), institutionbiz.ErrInstitutionCommissionNotFound)

	// 再创建一条用于列表过滤/排序/分页
	second, isNew, err := repo.CreateCommission(ctx, &institutionbiz.InstitutionCommission{
		InstitutionID: inst.ID, AttributionID: attrID, EventID: eventID,
		OrderID: orderID, OrderItemID: uuid.New(), BaseAmount: 500, CommissionRate: 2000,
		CommissionAmount: 100, Status: institutionbiz.CommissionStatusPending,
	})
	if err != nil || !isNew {
		t.Fatalf("创建第二条佣金失败: %+v err=%v", second, err)
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("event_id", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("order_id", filtering.TypeString),
	)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := filtering.ParseFilterString(`institution_id = "`+inst.ID.String()+`" AND status = "pending"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	var orderBy ordering.OrderBy
	if err := orderBy.UnmarshalString("created_at desc"); err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListCommissions(ctx, biz.ListFilter(filter), biz.ListOrderBy(orderBy), biz.ListLimit(1), biz.ListOffset(0))
	if err != nil || len(list) != 1 {
		t.Fatalf("佣金列表分页异常: len=%d err=%v", len(list), err)
	}
	page2, err := repo.ListCommissions(ctx, biz.ListFilter(filter), biz.ListOrderBy(orderBy), biz.ListLimit(1), biz.ListOffset(1))
	if err != nil || len(page2) != 1 || page2[0].ID == list[0].ID {
		t.Fatalf("佣金列表第二页异常: %+v err=%v", page2, err)
	}

	// 数据库层级约束校验
	now := time.Now().UTC()
	insertSQL := `INSERT INTO institution_commissions (id, institution_id, attribution_id, event_id, order_id, order_item_id, base_amount, commission_rate, commission_amount, reversed_amount, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	baseArgs := func(id uuid.UUID, item uuid.UUID) []any {
		return []any{id.String(), inst.ID.String(), attrID.String(), eventID.String(), orderID.String(), item.String(), 1000, 1000, 100, 0, "pending", now, now}
	}
	// 唯一 order_item_id
	dupArgs := baseArgs(uuid.New(), itemID)
	if _, err := d.db.ExecContext(ctx, insertSQL, dupArgs...); err == nil {
		t.Fatal("数据库应拒绝重复 order_item_id")
	}
	// CHECK: rate 范围
	for _, badRate := range []int{-1, 10001} {
		args := baseArgs(uuid.New(), uuid.New())
		args[7] = badRate
		if _, err := d.db.ExecContext(ctx, insertSQL, args...); err == nil {
			t.Fatalf("数据库应拒绝非法比例 %d", badRate)
		}
	}
	// CHECK: base_amount >= 0
	args := baseArgs(uuid.New(), uuid.New())
	args[6] = -1
	if _, err := d.db.ExecContext(ctx, insertSQL, args...); err == nil {
		t.Fatal("数据库应拒绝负数 base_amount")
	}
	// CHECK: commission_amount >= 0
	args = baseArgs(uuid.New(), uuid.New())
	args[8] = -1
	if _, err := d.db.ExecContext(ctx, insertSQL, args...); err == nil {
		t.Fatal("数据库应拒绝负数 commission_amount")
	}
	// CHECK: 0 <= reversed_amount <= commission_amount
	args = baseArgs(uuid.New(), uuid.New())
	args[9] = -1
	if _, err := d.db.ExecContext(ctx, insertSQL, args...); err == nil {
		t.Fatal("数据库应拒绝负数 reversed_amount")
	}
	args = baseArgs(uuid.New(), uuid.New())
	args[9] = 101
	if _, err := d.db.ExecContext(ctx, insertSQL, args...); err == nil {
		t.Fatal("数据库应拒绝 reversed_amount 大于 commission_amount")
	}
	// CHECK: status 枚举
	args = baseArgs(uuid.New(), uuid.New())
	args[10] = "bogus"
	if _, err := d.db.ExecContext(ctx, insertSQL, args...); err == nil {
		t.Fatal("数据库应拒绝非法状态")
	}

	// 表结构：列、唯一索引、两个组合索引与 CHECK / 默认值
	colRows, err := d.db.QueryContext(ctx, `PRAGMA table_info("institution_commissions")`)
	if err != nil {
		t.Fatalf("查询表列失败: %v", err)
	}
	cols := map[string]bool{}
	for colRows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt *string
		if err := colRows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	colRows.Close()
	for _, col := range []string{
		"id", "institution_id", "attribution_id", "event_id", "registration_id", "order_id",
		"order_item_id", "player_name_snapshot", "base_amount", "commission_rate",
		"commission_amount", "reversed_amount", "status", "settled_at", "canceled_at",
		"cancel_reason", "created_at", "updated_at",
	} {
		if !cols[col] {
			t.Fatalf("institution_commissions 缺少列 %s: %v", col, cols)
		}
	}
	idxRows, err := d.db.QueryContext(ctx, `SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = 'institution_commissions'`)
	if err != nil {
		t.Fatalf("查询索引失败: %v", err)
	}
	indexes := map[string]string{}
	for idxRows.Next() {
		var name string
		var sql *string
		if err := idxRows.Scan(&name, &sql); err != nil {
			t.Fatal(err)
		}
		if sql != nil {
			indexes[name] = *sql
		}
	}
	idxRows.Close()
	uq, ok := indexes["uq_institution_commissions_order_item"]
	if !ok || !strings.Contains(strings.ToUpper(uq), "UNIQUE") || !strings.Contains(strings.ToLower(uq), "order_item_id") {
		t.Fatalf("缺少唯一索引 uq_institution_commissions_order_item: %v", indexes)
	}
	instIdx, ok := indexes["idx_institution_commissions_institution_status"]
	if !ok || !strings.Contains(strings.ToLower(instIdx), "institution_id") || !strings.Contains(strings.ToLower(instIdx), "status") {
		t.Fatalf("缺少 (institution_id,status) 索引: %v", indexes)
	}
	eventIdx, ok := indexes["idx_institution_commissions_event_status"]
	if !ok || !strings.Contains(strings.ToLower(eventIdx), "event_id") || !strings.Contains(strings.ToLower(eventIdx), "status") {
		t.Fatalf("缺少 (event_id,status) 索引: %v", indexes)
	}
	tableSQLRow, err := d.db.QueryContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'institution_commissions'`)
	if err != nil {
		t.Fatal(err)
	}
	var tableSQL string
	if tableSQLRow.Next() {
		if err := tableSQLRow.Scan(&tableSQL); err != nil {
			t.Fatal(err)
		}
	}
	tableSQLRow.Close()
	upper := strings.ToUpper(tableSQL)
	if !strings.Contains(upper, "CHECK") || !strings.Contains(upper, "10000") ||
		!strings.Contains(upper, "REVERSED_AMOUNT") || !strings.Contains(upper, "PARTIALLY_REVERSED") {
		t.Fatalf("表 CHECK 约束不完整: %s", tableSQL)
	}
}

func TestCommissionRepo_OrderResolutionAndBackfillQuery(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	orderRepo := NewOrderRepo(d)
	repo := NewCommissionRepo(d)

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	event2 := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	playerID := newNamedTestPlayer(t, d, "no88001", "张小雨")
	regID := newTestRegistrationRow(t, d, eventID, groupID, playerID)
	addonRef := uuid.New()

	order, err := orderRepo.CreateOrder(ctx, baseOrder("20270101093000008801",
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regID, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeAddOn, RefID: &addonRef, NameSnapshot: "赛事摄影", UnitPrice: 5000, Quantity: 1, Amount: 5000},
	))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orderRepo.PayOrder(ctx, order.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	source, err := repo.LoadOrderForAccrual(ctx, order.ID)
	if err != nil {
		t.Fatalf("LoadOrderForAccrual 失败: %v", err)
	}
	if source.Status != string(orderbiz.StatusPaid) || len(source.Items) != 2 {
		t.Fatalf("订单来源异常: %+v", source)
	}
	fee := source.Items[0]
	if fee.ItemType != orderbiz.ItemTypeRegistrationFee || fee.Amount != 98000 ||
		fee.EventID != eventID || fee.PlayerID != playerID || fee.PlayerName != "张小雨" ||
		fee.RegistrationID == nil || *fee.RegistrationID != regID || fee.OrderID != order.ID {
		t.Fatalf("报名费明细解析异常: %+v", fee)
	}
	addon := source.Items[1]
	if addon.ItemType != orderbiz.ItemTypeAddOn || addon.Amount != 5000 ||
		addon.EventID != eventID || addon.PlayerID != playerID || addon.PlayerName != "张小雨" ||
		addon.RegistrationID == nil || *addon.RegistrationID != regID {
		t.Fatalf("增值服务明细应复用订单唯一报名上下文: %+v", addon)
	}

	// 补建查询：只返回已支付订单中该赛事×选手的可解析明细
	backfill, err := repo.FindBackfillableItems(ctx, eventID, playerID)
	if err != nil {
		t.Fatalf("FindBackfillableItems 失败: %v", err)
	}
	if len(backfill) != 2 {
		t.Fatalf("期望 2 条可补建明细，实际=%d: %+v", len(backfill), backfill)
	}
	for _, it := range backfill {
		if it.EventID != eventID || it.PlayerID != playerID || it.OrderID != order.ID {
			t.Fatalf("补建明细过滤异常: %+v", it)
		}
	}
	if got, err := repo.FindBackfillableItems(ctx, event2, playerID); err != nil || len(got) != 0 {
		t.Fatalf("其他赛事不应命中补建明细: %+v err=%v", got, err)
	}

	// 订单不存在
	requireCommissionDataReason(t, func() error {
		_, err := repo.LoadOrderForAccrual(ctx, uuid.New())
		return err
	}(), orderbiz.ErrOrderNotFound)
}

func seedRegistrationOrderForAccrual(t *testing.T, d *Data, eventID uuid.UUID, playerNo, playerName, orderNo string, baseAmount int64) (orderID, regID, playerID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	playerID = newNamedTestPlayer(t, d, playerNo, playerName)
	regID = newTestRegistrationRow(t, d, eventID, groupID, playerID)
	order, err := NewOrderRepo(d).CreateOrder(ctx, baseOrder(orderNo,
		&orderbiz.OrderItem{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regID, NameSnapshot: "报名费", UnitPrice: baseAmount, Quantity: 1, Amount: baseAmount},
	))
	if err != nil {
		t.Fatal(err)
	}
	return order.ID, regID, playerID
}

func TestPaymentRepo_AccruesCommissionInSameTxAndIdempotentReplay(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	inst := newActiveTestInstitution(t, d, "支付计佣机构", 1000)
	orderID, regID, playerID := seedRegistrationOrderForAccrual(t, d, eventID, "no88002", "张小雨", "20270101093000008802", 98000)
	attr, err := NewAttributionRepo(d).CreateAttribution(ctx, &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: playerID, InstitutionID: inst.ID,
		Source: institutionbiz.SourceAdmin, Status: institutionbiz.StatusAttributionActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 赛事专属比例覆盖机构默认比例
	if _, err := NewInstitutionRateRepo(d).Upsert(ctx, &institutionbiz.InstitutionEventRate{
		EventID: eventID, InstitutionID: inst.ID, CommissionRate: 2500,
	}); err != nil {
		t.Fatal(err)
	}

	uc := newTestCommissionUsecase(d)
	payRepo := NewPaymentRepo(d, uc)
	now := time.Now().UTC()
	txID := "42000008802"
	payment, created, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: orderID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now)
	if err != nil || !created || payment.ID == uuid.Nil {
		t.Fatalf("支付入账失败: payment=%+v created=%v err=%v", payment, created, err)
	}

	// 订单已支付、报名单 active、佣金已生成
	order, err := NewOrderRepo(d).FindByID(ctx, orderID)
	if err != nil || order.Status != orderbiz.StatusPaid {
		t.Fatalf("订单应置为已支付: %+v err=%v", order, err)
	}
	regPO, err := d.db.Registration.Get(ctx, regID)
	if err != nil || regPO.Status != "active" {
		t.Fatalf("报名单应置为 active: %+v err=%v", regPO, err)
	}
	commissionRepo := NewCommissionRepo(d)
	commission, err := commissionRepo.FindByOrderItemID(ctx, order.Items[0].ID)
	if err != nil {
		t.Fatalf("支付成功应生成佣金: %v", err)
	}
	if commission.InstitutionID != inst.ID || commission.AttributionID != attr.ID ||
		commission.EventID != eventID || commission.OrderID != orderID ||
		commission.RegistrationID == nil || *commission.RegistrationID != regID ||
		commission.PlayerNameSnapshot == nil || *commission.PlayerNameSnapshot != "张小雨" ||
		commission.BaseAmount != 98000 || commission.CommissionRate != 2500 ||
		commission.CommissionAmount != 24500 || commission.ReversedAmount != 0 ||
		commission.Status != institutionbiz.CommissionStatusPending {
		t.Fatalf("支付计佣结果异常: %+v", commission)
	}

	// 幂等重放：同一交易号重复回调不重复生成佣金
	if _, created, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: orderID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now); err != nil || created {
		t.Fatalf("重复支付回调应幂等: created=%v err=%v", created, err)
	}
	count, err := d.db.InstitutionCommission.Query().Count(ctx)
	if err != nil || count != 1 {
		t.Fatalf("重复回调后佣金数量应为 1，实际=%d err=%v", count, err)
	}
}

func TestPaymentRepo_CommissionAccrualFailureRollsBackTransaction(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	orderID, regID, playerID := seedRegistrationOrderForAccrual(t, d, eventID, "no88003", "李明", "20270101093000008803", 98000)
	inst := newActiveTestInstitution(t, d, "回滚计佣机构", 1000)
	if _, err := NewAttributionRepo(d).CreateAttribution(ctx, &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: playerID, InstitutionID: inst.ID,
		Source: institutionbiz.SourceAdmin, Status: institutionbiz.StatusAttributionActive,
	}); err != nil {
		t.Fatal(err)
	}

	accrualErr := stderrors.New("commission accrual failed")
	payRepo := NewPaymentRepo(d, failingCommissionAccruer{err: accrualErr})
	now := time.Now().UTC()
	txID := "42000008803"
	if _, _, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: orderID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now); !stderrors.Is(err, accrualErr) {
		t.Fatalf("佣金计提失败应返回错误，实际=%v", err)
	}

	// 事务整体回滚：流水、订单、报名单、佣金均保持原状
	payCount, err := d.db.Payment.Query().Count(ctx)
	if err != nil || payCount != 0 {
		t.Fatalf("回滚后流水数量应为 0，实际=%d err=%v", payCount, err)
	}
	order, err := NewOrderRepo(d).FindByID(ctx, orderID)
	if err != nil || order.Status != orderbiz.StatusPendingPayment {
		t.Fatalf("回滚后订单应保持 pending_payment: %+v err=%v", order, err)
	}
	regPO, err := d.db.Registration.Get(ctx, regID)
	if err != nil || regPO.Status != "pending_payment" || regPO.ConfirmedAt != nil {
		t.Fatalf("回滚后报名单应保持 pending_payment: %+v err=%v", regPO, err)
	}
	commCount, err := d.db.InstitutionCommission.Query().Count(ctx)
	if err != nil || commCount != 0 {
		t.Fatalf("回滚后不应存在佣金，实际=%d err=%v", commCount, err)
	}

	// 换用正常 accruer 重试同一交易号可成功结算
	okPayRepo := NewPaymentRepo(d, newTestCommissionUsecase(d))
	if _, created, err := okPayRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: orderID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now); err != nil || !created {
		t.Fatalf("回滚后重试支付应成功: created=%v err=%v", created, err)
	}
	if n, _ := d.db.InstitutionCommission.Query().Count(ctx); n != 1 {
		t.Fatalf("重试成功后应生成 1 条佣金，实际=%d", n)
	}
}

func TestCommissionUsecase_BackfillParticipatesInTxContext(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	orderID, _, playerID := seedRegistrationOrderForAccrual(t, d, eventID, "no88004", "王芳", "20270101093000008804", 98000)
	inst := newActiveTestInstitution(t, d, "补建计佣机构", 1000)
	// 支付时尚未建立归属（不传 accruer），因此无佣金
	payRepo := NewPaymentRepo(d, nil)
	now := time.Now().UTC()
	txID := "42000008804"
	if _, _, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: orderID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.db.InstitutionCommission.Query().Count(ctx); n != 0 {
		t.Fatalf("无归属支付不应生成佣金: %d", n)
	}

	uc := newTestCommissionUsecase(d)
	claimRepo := NewInstitutionStudentClaimRepo(d)
	attrID := uuid.New()

	// 在事务中补建后返回错误：佣金补建随事务回滚
	rollbackErr := stderrors.New("force rollback")
	err := claimRepo.RunInTx(ctx, func(txCtx context.Context) error {
		if err := uc.BackfillPaidOrderCommissions(txCtx, eventID, playerID, inst.ID, attrID); err != nil {
			return err
		}
		if n, err := d.client(txCtx).InstitutionCommission.Query().Count(txCtx); err != nil || n != 1 {
			t.Fatalf("事务内应可见补建佣金: n=%d err=%v", n, err)
		}
		return rollbackErr
	})
	if !stderrors.Is(err, rollbackErr) {
		t.Fatalf("期望事务返回强制回滚错误，实际=%v", err)
	}
	if n, _ := d.db.InstitutionCommission.Query().Count(ctx); n != 0 {
		t.Fatalf("事务回滚后佣金应不落库，实际=%d", n)
	}

	// 在事务中补建成功：佣金设置传入的 attribution_id 且 order_item_id 幂等
	err = claimRepo.RunInTx(ctx, func(txCtx context.Context) error {
		if err := uc.BackfillPaidOrderCommissions(txCtx, eventID, playerID, inst.ID, attrID); err != nil {
			return err
		}
		return uc.BackfillPaidOrderCommissions(txCtx, eventID, playerID, inst.ID, attrID)
	})
	if err != nil {
		t.Fatalf("事务内补建佣金失败: %v", err)
	}
	order, err := d.client(ctx).Order.Query().Where(entorder.IDEQ(orderID)).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	item, err := d.client(ctx).OrderItem.Query().Where(orderitem.OrderIDEQ(order.ID)).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	commission, err := NewCommissionRepo(d).FindByOrderItemID(ctx, item.ID)
	if err != nil {
		t.Fatalf("补建佣金未找到: %v", err)
	}
	if commission.AttributionID != attrID || commission.InstitutionID != inst.ID ||
		commission.EventID != eventID || commission.Status != institutionbiz.CommissionStatusPending ||
		commission.BaseAmount != 98000 || commission.CommissionRate != 1000 ||
		commission.CommissionAmount != 9800 {
		t.Fatalf("补建佣金字段异常: %+v", commission)
	}
	if n, _ := d.db.InstitutionCommission.Query().Count(ctx); n != 1 {
		t.Fatalf("重复补建应幂等，实际佣金数=%d", n)
	}
}
