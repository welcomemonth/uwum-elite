package data

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
)

func newTestMiniappUser(t *testing.T, d *Data, phone string) uuid.UUID {
	t.Helper()
	c := d.db.User.Create().SetNickname("小程序用户")
	if phone != "" {
		c.SetPhone(phone)
	}
	po, err := c.Save(context.Background())
	if err != nil {
		t.Fatalf("创建测试用户失败: %v", err)
	}
	return po.ID
}

func newTestMiniappAddon(t *testing.T, d *Data, name string, price int64, enabled bool) uuid.UUID {
	t.Helper()
	po, err := d.db.AddOnService.Create().
		SetName(name).SetPrice(price).SetEnabled(enabled).Save(context.Background())
	if err != nil {
		t.Fatalf("创建测试增值服务失败: %v", err)
	}
	return po.ID
}

func baseCheckoutData(userID, eventID, groupID uuid.UUID, requestID, orderNo, hash, name string, now time.Time) *miniappbiz.RegistrationCheckoutData {
	phone := "13800138000"
	expire := now.Add(15 * time.Minute)
	request := requestID
	return &miniappbiz.RegistrationCheckoutData{
		Player: &playerbiz.Player{
			Name: name, IDType: playerbiz.IDTypeIDCard, IDCardHash: &hash,
		},
		Registration: &regbiz.Registration{
			EventID: eventID, GroupID: groupID, UserID: &userID,
			Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical,
			ContactPhone: &phone, Status: regbiz.StatusPendingPayment,
			Source: regbiz.SourceMiniapp, SubmittedAt: now,
		},
		Order: &orderbiz.Order{
			OrderNo: orderNo, UserID: &userID, Source: orderbiz.SourceMiniapp,
			Status: orderbiz.StatusPendingPayment, Amount: 98000,
			RequestID: &request, ExpireAt: &expire,
		},
		RegistrationFee: &orderbiz.OrderItem{
			ItemType: orderbiz.ItemTypeRegistrationFee, NameSnapshot: "报名费",
			UnitPrice: 98000, Quantity: 1, Amount: 98000,
		},
		Now: now,
	}
}

func countMiniappRows(t *testing.T, d *Data) (players, regs, orders, items int) {
	t.Helper()
	ctx := context.Background()
	players, _ = d.db.Player.Query().Count(ctx)
	regs, _ = d.db.Registration.Query().Count(ctx)
	orders, _ = d.db.Order.Query().Count(ctx)
	items, _ = d.db.OrderItem.Query().Count(ctx)
	return
}

func TestMiniappCheckoutRepo_CreateAtomicSnapshotAndWaitlist(t *testing.T) {
	d := newTestData(t)
	repo := NewMiniappRegistrationCheckoutRepo(d)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)
	userID := newTestMiniappUser(t, d, "13800138000")
	photo := newTestMiniappAddon(t, d, "赛事摄影", 29900, true)
	makeup := newTestMiniappAddon(t, d, "舞台化妆", 1000, true)
	wl, err := d.db.Waitlist.Create().
		SetEventID(eventID).SetGroupID(groupID).SetUserID(userID).
		SetDanceType(eventbiz.DanceTypeClassical).SetName("张小雨").
		SetPhone("13800138000").SetStatus(string(waitbiz.StatusNotified)).SetPositionNo(1).
		Save(ctx)
	if err != nil {
		t.Fatalf("创建候补失败: %v", err)
	}

	data := baseCheckoutData(userID, eventID, groupID, "req-atomic", "20270101093000000001", "hash-new-player", "张小雨", now)
	data.Order.Amount = 98000 + 29900 + 1000
	data.AddOnItems = []*orderbiz.OrderItem{
		{ItemType: orderbiz.ItemTypeAddOn, RefID: &photo, NameSnapshot: "赛事摄影", UnitPrice: 29900, Quantity: 1, Amount: 29900},
		{ItemType: orderbiz.ItemTypeAddOn, RefID: &makeup, NameSnapshot: "舞台化妆", UnitPrice: 1000, Quantity: 1, Amount: 1000},
	}

	snap, err := repo.CreateCheckout(ctx, data)
	if err != nil {
		t.Fatalf("创建报名下单事务失败: %v", err)
	}
	if !snap.Created || snap.Registration == nil || snap.Order == nil || snap.Player == nil {
		t.Fatalf("事务结果异常: %+v", snap)
	}
	if snap.Player.ID == uuid.Nil || snap.Player.PlayerNo == "" || snap.Player.IDCardHash == nil ||
		*snap.Player.IDCardHash != "hash-new-player" {
		t.Fatalf("新建选手落库异常: %+v", snap.Player)
	}
	if snap.Registration.PlayerID != snap.Player.ID || snap.Registration.Status != regbiz.StatusPendingPayment {
		t.Fatalf("报名单落库异常: %+v", snap.Registration)
	}
	if snap.Order.Amount != 128900 || snap.Order.RequestID == nil || *snap.Order.RequestID != "req-atomic" ||
		snap.Order.ExpireAt == nil || !snap.Order.ExpireAt.Equal(now.Add(15*time.Minute)) {
		t.Fatalf("订单落库异常: %+v", snap.Order)
	}
	if len(snap.Order.Items) != 3 {
		t.Fatalf("订单明细数应为 3，实际=%d", len(snap.Order.Items))
	}
	if snap.Order.Items[0].ItemType != orderbiz.ItemTypeRegistrationFee ||
		snap.Order.Items[0].RefID == nil || *snap.Order.Items[0].RefID != snap.Registration.ID ||
		snap.Order.Items[0].UnitPrice != 98000 || snap.Order.Items[0].Amount != 98000 {
		t.Fatalf("报名费明细异常: %+v", snap.Order.Items[0])
	}
	if snap.Order.Items[1].NameSnapshot != "赛事摄影" || snap.Order.Items[1].UnitPrice != 29900 ||
		snap.Order.Items[2].NameSnapshot != "舞台化妆" || snap.Order.Items[2].UnitPrice != 1000 {
		t.Fatalf("增值服务快照异常: %+v %+v", snap.Order.Items[1], snap.Order.Items[2])
	}
	if got := loadTaken(t, d, groupID); got != 1 {
		t.Fatalf("占名额后 taken 应为 1，实际=%d", got)
	}
	if snap.ConvertedWaitlistID == nil || *snap.ConvertedWaitlistID != wl.ID {
		t.Fatalf("应转换匹配候补: %+v", snap.ConvertedWaitlistID)
	}
	wpo, err := d.db.Waitlist.Get(ctx, wl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if wpo.Status != string(waitbiz.StatusConverted) || wpo.ConvertedRegistrationID == nil ||
		*wpo.ConvertedRegistrationID != snap.Registration.ID || wpo.HandledAt == nil {
		t.Fatalf("候补转换落库异常: %+v", wpo)
	}

	// 重新读取订单确认落库持久化与明细关联
	orderRepo := NewOrderRepo(d)
	loaded, err := orderRepo.FindByID(ctx, snap.Order.ID)
	if err != nil {
		t.Fatalf("读取已创建订单失败: %v", err)
	}
	if loaded.Amount != 128900 || len(loaded.Items) != 3 || loaded.Status != orderbiz.StatusPendingPayment {
		t.Fatalf("订单持久化异常: %+v", loaded)
	}
}

func TestMiniappCheckoutRepo_MatchesExistingPlayer(t *testing.T) {
	d := newTestData(t)
	repo := NewMiniappRegistrationCheckoutRepo(d)
	ctx := context.Background()
	now := time.Now().UTC()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)
	userID := newTestMiniappUser(t, d, "13800138000")

	hash := "hash-existing-player"
	existingPO, err := d.db.Player.Create().
		SetPlayerNo("EXIST001").SetName("已有选手").SetIDType("id_card").SetIDCardHash(hash).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wl, err := d.db.Waitlist.Create().
		SetEventID(eventID).SetGroupID(groupID).SetPlayerID(existingPO.ID).
		SetDanceType(eventbiz.DanceTypeClassical).SetName("已有选手").
		SetPhone("13800138000").SetStatus(string(waitbiz.StatusWaiting)).SetPositionNo(1).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}

	data := baseCheckoutData(userID, eventID, groupID, "req-existing", "20270101093000000002", hash, "本次姓名", now)
	snap, err := repo.CreateCheckout(ctx, data)
	if err != nil {
		t.Fatalf("已有选手报名失败: %v", err)
	}
	if snap.Player.ID != existingPO.ID || snap.Registration.PlayerID != existingPO.ID {
		t.Fatalf("应匹配已有选手: player=%+v reg=%+v", snap.Player, snap.Registration)
	}
	count, _ := d.db.Player.Query().Count(ctx)
	if count != 1 {
		t.Fatalf("匹配已有选手时不应新建档案，实际选手数=%d", count)
	}
	if snap.ConvertedWaitlistID == nil || *snap.ConvertedWaitlistID != wl.ID {
		t.Fatalf("同选手候补应转换: %+v", snap.ConvertedWaitlistID)
	}
}

func TestMiniappCheckoutRepo_RollbackOnFailure(t *testing.T) {
	d := newTestData(t)
	repo := NewMiniappRegistrationCheckoutRepo(d)
	ctx := context.Background()
	now := time.Now().UTC()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)
	userID := newTestMiniappUser(t, d, "13800138000")
	addon := newTestMiniappAddon(t, d, "赛事摄影", 29900, true)
	wl, err := d.db.Waitlist.Create().
		SetEventID(eventID).SetGroupID(groupID).SetUserID(userID).
		SetDanceType(eventbiz.DanceTypeClassical).SetName("回滚选手").
		SetPhone("13800138000").SetStatus(string(waitbiz.StatusWaiting)).SetPositionNo(1).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}

	data := baseCheckoutData(userID, eventID, groupID, "req-rollback", "20270101093000000003", "hash-rollback", "回滚选手", now)
	data.Order.Amount = 98000 + 29900
	// 同一 add_on ref_id 重复会触发 order_items 部分唯一约束，使事务在中途失败
	data.AddOnItems = []*orderbiz.OrderItem{
		{ItemType: orderbiz.ItemTypeAddOn, RefID: &addon, NameSnapshot: "赛事摄影", UnitPrice: 29900, Quantity: 1, Amount: 29900},
		{ItemType: orderbiz.ItemTypeAddOn, RefID: &addon, NameSnapshot: "赛事摄影", UnitPrice: 29900, Quantity: 1, Amount: 29900},
	}
	if _, err := repo.CreateCheckout(ctx, data); err == nil {
		t.Fatal("重复明细应导致事务失败")
	}
	// 整个事务必须回滚：名额、选手、报名单、订单、明细、候补都不能残留
	if got := loadTaken(t, d, groupID); got != 0 {
		t.Fatalf("失败回滚后 taken 应为 0，实际=%d", got)
	}
	players, regs, orders, items := countMiniappRows(t, d)
	if players != 0 || regs != 0 || orders != 0 || items != 0 {
		t.Fatalf("失败回滚后不应残留数据: players=%d regs=%d orders=%d items=%d", players, regs, orders, items)
	}
	wpo, err := d.db.Waitlist.Get(ctx, wl.ID)
	if err != nil {
		t.Fatal(err)
	}
	if wpo.Status != string(waitbiz.StatusWaiting) || wpo.ConvertedRegistrationID != nil {
		t.Fatalf("失败回滚后候补状态不应变化: %+v", wpo)
	}
}

func TestMiniappCheckoutRepo_RequestIDIdempotentAndEndedConflict(t *testing.T) {
	d := newTestData(t)
	repo := NewMiniappRegistrationCheckoutRepo(d)
	ctx := context.Background()
	now := time.Now().UTC()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)
	userID := newTestMiniappUser(t, d, "13800138000")
	otherUser := newTestMiniappUser(t, d, "13900139000")

	first, err := repo.CreateCheckout(ctx, baseCheckoutData(userID, eventID, groupID, "req-same", "20270101093000000011", "hash-idem", "幂等选手", now))
	if err != nil {
		t.Fatal(err)
	}
	// 重复提交同 request_id：返回已有结果，不重复占名额/建单
	second, err := repo.CreateCheckout(ctx, baseCheckoutData(userID, eventID, groupID, "req-same", "20270101093000000012", "hash-idem", "幂等选手", now))
	if err != nil {
		t.Fatalf("同 request_id 重复提交失败: %v", err)
	}
	if second.Created || second.Order.ID != first.Order.ID || second.Registration.ID != first.Registration.ID {
		t.Fatalf("幂等应返回首次结果: first=%+v second=%+v", first, second)
	}
	if got := loadTaken(t, d, groupID); got != 1 {
		t.Fatalf("幂等重复后 taken 应保持 1，实际=%d", got)
	}
	loaded, err := repo.FindByRequest(ctx, userID, "req-same")
	if err != nil || loaded.Order.ID != first.Order.ID {
		t.Fatalf("FindByRequest 异常: snap=%+v err=%v", loaded, err)
	}
	if _, err := repo.FindByRequest(ctx, userID, "req-missing"); err != orderbiz.ErrOrderNotFound {
		t.Fatalf("不存在幂等键应返回 ErrOrderNotFound，实际=%v", err)
	}
	// 不同用户可复用同一 request_id
	if _, err := repo.CreateCheckout(ctx, baseCheckoutData(otherUser, eventID, groupID, "req-same", "20270101093000000013", "hash-idem-other", "其他选手", now)); err != nil {
		t.Fatalf("不同用户同 request_id 应允许: %v", err)
	}
	// 订单已结束（取消）同键再提交返回冲突
	if _, err := d.db.Order.UpdateOneID(first.Order.ID).SetStatus(string(orderbiz.StatusCanceled)).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateCheckout(ctx, baseCheckoutData(userID, eventID, groupID, "req-same", "20270101093000000014", "hash-idem", "幂等选手", now)); err != miniappbiz.ErrRegistrationRequestConflict {
		t.Fatalf("订单已结束同 request_id 应返回冲突，实际=%v", err)
	}
}

func TestMiniappCheckoutRepo_DuplicateRegistrationConflict(t *testing.T) {
	d := newTestData(t)
	repo := NewMiniappRegistrationCheckoutRepo(d)
	ctx := context.Background()
	now := time.Now().UTC()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	classical := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)
	folk := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeFolk, 2)
	userID := newTestMiniappUser(t, d, "13800138000")
	hash := "hash-dup"

	if _, err := repo.CreateCheckout(ctx, baseCheckoutData(userID, eventID, classical, "req-dup-1", "20270101093000000021", hash, "重复选手", now)); err != nil {
		t.Fatal(err)
	}
	// 同报名单元重复
	_, err := repo.CreateCheckout(ctx, baseCheckoutData(userID, eventID, classical, "req-dup-2", "20270101093000000022", hash, "重复选手", now))
	if err != regbiz.ErrRegistrationGroupConflict {
		t.Fatalf("同报名单元重复应返回 ErrRegistrationGroupConflict，实际=%v", err)
	}
	// 同赛事同选手同级别不同舞种重复
	data := baseCheckoutData(userID, eventID, folk, "req-dup-3", "20270101093000000023", hash, "重复选手", now)
	data.Registration.DanceType = eventbiz.DanceTypeFolk
	_, err = repo.CreateCheckout(ctx, data)
	if err != regbiz.ErrRegistrationLevelConflict {
		t.Fatalf("同级别重复应返回 ErrRegistrationLevelConflict，实际=%v", err)
	}
	if got := loadTaken(t, d, classical); got != 1 {
		t.Fatalf("冲突后 classical 名额应保持 1，实际=%d", got)
	}
	if got := loadTaken(t, d, folk); got != 0 {
		t.Fatalf("级别冲突不应占用 folk 名额，实际=%d", got)
	}
	players, regs, orders, items := countMiniappRows(t, d)
	if players != 1 || regs != 1 || orders != 1 || items != 1 {
		t.Fatalf("冲突后不应残留多余数据: players=%d regs=%d orders=%d items=%d", players, regs, orders, items)
	}
}

func TestMiniappCheckoutRepo_ConcurrentSeatLimit(t *testing.T) {
	d := newTestData(t)
	repo := NewMiniappRegistrationCheckoutRepo(d)
	ctx := context.Background()
	now := time.Now().UTC()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)

	const workers = 6
	var wg sync.WaitGroup
	var mu sync.Mutex
	success, full, other := 0, 0, 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			data := baseCheckoutData(uuid.New(), eventID, groupID,
				fmt.Sprintf("req-conc-%d", i), fmt.Sprintf("20270101093000%08d", i+100),
				fmt.Sprintf("hash-conc-%d", i), fmt.Sprintf("并发选手%d", i), now)
			snap, err := repo.CreateCheckout(ctx, data)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil && snap.Created:
				success++
			case err == eventbiz.ErrEventGroupFull:
				full++
			default:
				other++
				t.Logf("并发提交出现非预期错误: %v", err)
			}
		}(i)
	}
	wg.Wait()
	if success != 2 || full != workers-2 || other != 0 {
		t.Fatalf("quota=2 并发应恰好成功 2 次、满员 4 次，实际 success=%d full=%d other=%d", success, full, other)
	}
	if got := loadTaken(t, d, groupID); got != 2 {
		t.Fatalf("并发后 taken 应为 2，实际=%d", got)
	}
	players, regs, orders, items := countMiniappRows(t, d)
	if players != 2 || regs != 2 || orders != 2 || items != 2 {
		t.Fatalf("并发后落库数量异常: players=%d regs=%d orders=%d items=%d", players, regs, orders, items)
	}
}
