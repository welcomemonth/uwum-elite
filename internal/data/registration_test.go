package data

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

func newTestRegistrationGroup(t *testing.T, d *Data, eventID uuid.UUID, level, dance string, quota int) uuid.UUID {
	t.Helper()
	po, err := d.db.EventGroup.Create().
		SetEventID(eventID).
		SetLevel(level).
		SetDanceType(dance).
		SetBirthYearFrom(2016).
		SetBirthYearTo(2018).
		SetQuota(quota).
		Save(context.Background())
	if err != nil {
		t.Fatalf("创建测试组别失败: %v", err)
	}
	return po.ID
}

func newTestPlayer(t *testing.T, d *Data, no string) uuid.UUID {
	t.Helper()
	po, err := d.db.Player.Create().
		SetPlayerNo(no).
		SetName("选手" + no).
		SetIDType("id_card").
		Save(context.Background())
	if err != nil {
		t.Fatalf("创建测试选手失败: %v", err)
	}
	return po.ID
}

func baseRegistration(eventID, groupID, playerID uuid.UUID, level, dance string) *regbiz.Registration {
	phone := "13800138000"
	return &regbiz.Registration{
		EventID:      eventID,
		GroupID:      groupID,
		PlayerID:     playerID,
		Level:        level,
		DanceType:    dance,
		ContactPhone: &phone,
		Status:       regbiz.StatusPendingPayment,
		Source:       regbiz.SourceManual,
		SubmittedAt:  time.Now().UTC(),
	}
}

func TestRegistrationRepo_CreateAttachesSnapshotAndSeat(t *testing.T) {
	d := newTestData(t)
	repo := NewRegistrationRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)
	player1 := newTestPlayer(t, d, "no00001")
	player2 := newTestPlayer(t, d, "no00002")

	created, err := repo.CreateRegistration(ctx, baseRegistration(eventID, groupID, player1, eventbiz.LevelU11, eventbiz.DanceTypeClassical))
	if err != nil {
		t.Fatalf("创建报名失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Status != regbiz.StatusPendingPayment {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if got := loadTaken(t, d, groupID); got != 1 {
		t.Fatalf("创建报名后应占用 1 个名额，实际=%d", got)
	}

	// 关闭的组别不可报名
	disabledGroup := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU13, eventbiz.DanceTypeClassical, 1)
	if _, err := d.db.EventGroup.UpdateOneID(disabledGroup).SetEnabled(false).Save(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = repo.CreateRegistration(ctx, baseRegistration(eventID, disabledGroup, player2, eventbiz.LevelU13, eventbiz.DanceTypeClassical))
	if err != eventbiz.ErrEventGroupDisabled {
		t.Fatalf("关闭组别报名应返回 ErrEventGroupDisabled，实际=%v", err)
	}
}

func TestRegistrationRepo_CreateConflictRollsBackSeat(t *testing.T) {
	d := newTestData(t)
	repo := NewRegistrationRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	classical := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)
	folk := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeFolk, 2)
	player1 := newTestPlayer(t, d, "no00001")
	player2 := newTestPlayer(t, d, "no00002")

	if _, err := repo.CreateRegistration(ctx, baseRegistration(eventID, classical, player1, eventbiz.LevelU11, eventbiz.DanceTypeClassical)); err != nil {
		t.Fatal(err)
	}
	// 同报名单元重复：冲突且名额不回滚增多
	_, err := repo.CreateRegistration(ctx, baseRegistration(eventID, classical, player1, eventbiz.LevelU11, eventbiz.DanceTypeClassical))
	if err != regbiz.ErrRegistrationGroupConflict {
		t.Fatalf("同组别重复应返回 ErrRegistrationGroupConflict，实际=%v", err)
	}
	if got := loadTaken(t, d, classical); got != 1 {
		t.Fatalf("冲突后名额应保持 1，实际=%d", got)
	}

	// 同赛事同选手同级别不同舞种：级别冲突
	_, err = repo.CreateRegistration(ctx, baseRegistration(eventID, folk, player1, eventbiz.LevelU11, eventbiz.DanceTypeFolk))
	if err != regbiz.ErrRegistrationLevelConflict {
		t.Fatalf("同级别重复应返回 ErrRegistrationLevelConflict，实际=%v", err)
	}
	if got := loadTaken(t, d, folk); got != 0 {
		t.Fatalf("级别冲突不应占用名额，实际=%d", got)
	}

	// 另一选手占满名额
	if _, err := repo.CreateRegistration(ctx, baseRegistration(eventID, classical, player2, eventbiz.LevelU11, eventbiz.DanceTypeClassical)); err != nil {
		t.Fatal(err)
	}
	player3 := newTestPlayer(t, d, "no00003")
	_, err = repo.CreateRegistration(ctx, baseRegistration(eventID, classical, player3, eventbiz.LevelU11, eventbiz.DanceTypeClassical))
	if err != eventbiz.ErrEventGroupFull {
		t.Fatalf("满员应返回 ErrEventGroupFull，实际=%v", err)
	}
	if got := loadTaken(t, d, classical); got != 2 {
		t.Fatalf("满员后名额应保持 2，实际=%d", got)
	}
}

func loadTaken(t *testing.T, d *Data, groupID uuid.UUID) int {
	t.Helper()
	po, err := d.db.EventGroup.Get(context.Background(), groupID)
	if err != nil {
		t.Fatalf("查询组别失败: %v", err)
	}
	return po.Taken
}

func TestRegistrationRepo_StatusTransitions(t *testing.T) {
	d := newTestData(t)
	repo := NewRegistrationRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU13, eventbiz.DanceTypeFolk, 1)
	player := newTestPlayer(t, d, "no00009")

	reg, err := repo.CreateRegistration(ctx, baseRegistration(eventID, groupID, player, eventbiz.LevelU13, eventbiz.DanceTypeFolk))
	if err != nil {
		t.Fatal(err)
	}
	// 待支付不可直接退赛
	if _, _, err := repo.WithdrawRegistration(ctx, reg.ID, time.Now().UTC()); err == nil {
		t.Fatal("待支付报名不应允许退赛")
	}

	// 确认
	confirmed, err := repo.ConfirmRegistration(ctx, reg.ID, time.Now().UTC())
	if err != nil || confirmed.Status != regbiz.StatusActive || confirmed.ConfirmedAt == nil {
		t.Fatalf("确认失败: reg=%+v err=%v", confirmed, err)
	}
	// 重复确认失败
	if _, err := repo.ConfirmRegistration(ctx, reg.ID, time.Now().UTC()); err == nil {
		t.Fatal("重复确认应失败")
	}

	// 退赛释放名额
	withdrawn, released, err := repo.WithdrawRegistration(ctx, reg.ID, time.Now().UTC())
	if err != nil || !released || withdrawn.Status != regbiz.StatusWithdrawn || withdrawn.WithdrawnAt == nil {
		t.Fatalf("退赛结果异常: released=%v reg=%+v err=%v", released, withdrawn, err)
	}
	if got := loadTaken(t, d, groupID); got != 0 {
		t.Fatalf("退赛后名额应释放为 0，实际=%d", got)
	}
	// 重复退赛幂等，不重复释放
	_, released, err = repo.WithdrawRegistration(ctx, reg.ID, time.Now().UTC())
	if err != nil || released {
		t.Fatalf("重复退赛应幂等 released=false: released=%v err=%v", released, err)
	}
	if got := loadTaken(t, d, groupID); got != 0 {
		t.Fatalf("重复退赛后名额不应为负，实际=%d", got)
	}

	// 退赛后同一选手/组别可重新报名（部分唯一索引只约束进行中）
	if _, err := repo.CreateRegistration(ctx, baseRegistration(eventID, groupID, player, eventbiz.LevelU13, eventbiz.DanceTypeFolk)); err != nil {
		t.Fatalf("退赛后重新报名失败: %v", err)
	}
}

func TestRegistrationRepo_CancelReleasesSeatAndAllowsReRegister(t *testing.T) {
	d := newTestData(t)
	repo := NewRegistrationRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU15, eventbiz.DanceTypeClassical, 1)
	player := newTestPlayer(t, d, "no00010")

	reg, err := repo.CreateRegistration(ctx, baseRegistration(eventID, groupID, player, eventbiz.LevelU15, eventbiz.DanceTypeClassical))
	if err != nil {
		t.Fatal(err)
	}
	canceled, released, err := repo.CancelRegistration(ctx, reg.ID, time.Now().UTC())
	if err != nil || !released || canceled.Status != regbiz.StatusCanceled || canceled.CanceledAt == nil {
		t.Fatalf("取消结果异常: released=%v reg=%+v err=%v", released, canceled, err)
	}
	if got := loadTaken(t, d, groupID); got != 0 {
		t.Fatalf("取消后名额应释放，实际=%d", got)
	}
	// 重复取消幂等
	_, released, err = repo.CancelRegistration(ctx, reg.ID, time.Now().UTC())
	if err != nil || released {
		t.Fatalf("重复取消应幂等: released=%v err=%v", released, err)
	}
	// 取消后重新报名允许（部分唯一索引只约束进行中）
	if _, err := repo.CreateRegistration(ctx, baseRegistration(eventID, groupID, player, eventbiz.LevelU15, eventbiz.DanceTypeClassical)); err != nil {
		t.Fatalf("取消后重新报名失败: %v", err)
	}
}

func TestRegistrationRepo_ConcurrentCreateLastSeat(t *testing.T) {
	d := newTestData(t)
	repo := NewRegistrationRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 2)

	const workers = 6
	players := make([]uuid.UUID, workers)
	for i := range players {
		players[i] = newTestPlayer(t, d, "no1"+string(rune('a'+i)))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := repo.CreateRegistration(ctx, baseRegistration(eventID, groupID, players[i], eventbiz.LevelU11, eventbiz.DanceTypeClassical))
			if err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if success != 2 {
		t.Fatalf("2 个名额并发应恰好成功 2 次，实际=%d", success)
	}
	if got := loadTaken(t, d, groupID); got != 2 {
		t.Fatalf("并发后 taken 应为 2，实际=%d", got)
	}
}

func TestRegistrationRepo_ListPagination(t *testing.T) {
	d := newTestData(t)
	repo := NewRegistrationRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	for i, no := range []string{"no20001", "no20002", "no20003"} {
		player := newTestPlayer(t, d, no)
		if _, err := repo.CreateRegistration(ctx, baseRegistration(eventID, groupID, player, eventbiz.LevelU11, eventbiz.DanceTypeClassical)); err != nil {
			t.Fatalf("创建第 %d 条失败: %v", i, err)
		}
	}
	list, err := repo.ListRegistrations(ctx, biz.ListLimit(2))
	if err != nil || len(list) != 2 {
		t.Fatalf("分页查询异常: len=%d err=%v", len(list), err)
	}
	all, err := repo.ListRegistrations(ctx, biz.ListLimit(10))
	if err != nil || len(all) != 3 {
		t.Fatalf("列表查询异常: len=%d err=%v", len(all), err)
	}
}
