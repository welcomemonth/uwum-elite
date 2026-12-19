package waitlist

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	waitlistv1 "github.com/welcomemonth/uwum-elite/api/waitlist/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

// ---- 测试替身 ----

type fakeEventRepo struct{ items map[uuid.UUID]*eventbiz.Event }

func (r *fakeEventRepo) FindByID(_ context.Context, id uuid.UUID) (*eventbiz.Event, error) {
	e, ok := r.items[id]
	if !ok {
		return nil, eventbiz.ErrEventNotFound
	}
	cp := *e
	return &cp, nil
}
func (r *fakeEventRepo) ListEvents(context.Context, ...biz.ListOption) ([]*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) CreateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) UpdateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) DeleteEvent(context.Context, uuid.UUID) error { return nil }

type fakeGroupRepo struct {
	items map[uuid.UUID]*eventbiz.EventGroup
}

func (r *fakeGroupRepo) FindEventGroupByID(_ context.Context, id uuid.UUID) (*eventbiz.EventGroup, error) {
	g, ok := r.items[id]
	if !ok {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	cp := *g
	return &cp, nil
}
func (r *fakeGroupRepo) ListEventGroupsByEvent(context.Context, uuid.UUID) ([]*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeGroupRepo) CreateEventGroup(context.Context, *eventbiz.EventGroup) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeGroupRepo) DeleteEventGroup(context.Context, uuid.UUID) error { return nil }
func (r *fakeGroupRepo) UpdateEventGroupQuota(context.Context, uuid.UUID, int) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeGroupRepo) SetEventGroupEnabled(context.Context, uuid.UUID, bool) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeGroupRepo) ReserveSeat(context.Context, uuid.UUID) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeGroupRepo) ReleaseSeat(context.Context, uuid.UUID) (*eventbiz.EventGroup, error) {
	return nil, nil
}

type fakePlayerRepo struct {
	items map[uuid.UUID]*playerbiz.Player
}

func (r *fakePlayerRepo) FindByID(_ context.Context, id uuid.UUID) (*playerbiz.Player, error) {
	p, ok := r.items[id]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	cp := *p
	return &cp, nil
}
func (r *fakePlayerRepo) FindByPlayerNo(context.Context, string) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakePlayerRepo) FindByIDCardHash(context.Context, string) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakePlayerRepo) ListPlayers(context.Context, ...biz.ListOption) ([]*playerbiz.Player, error) {
	return nil, nil
}
func (r *fakePlayerRepo) CreatePlayer(context.Context, *playerbiz.Player) (*playerbiz.Player, error) {
	return nil, nil
}
func (r *fakePlayerRepo) UpdatePlayer(context.Context, *playerbiz.Player) (*playerbiz.Player, error) {
	return nil, nil
}

type fakeRegRepo struct {
	items map[uuid.UUID]*regbiz.Registration
}

func (r *fakeRegRepo) FindByID(_ context.Context, id uuid.UUID) (*regbiz.Registration, error) {
	reg, ok := r.items[id]
	if !ok {
		return nil, regbiz.ErrRegistrationNotFound
	}
	cp := *reg
	return &cp, nil
}
func (r *fakeRegRepo) ListRegistrations(context.Context, ...biz.ListOption) ([]*regbiz.Registration, error) {
	return nil, nil
}
func (r *fakeRegRepo) CreateRegistration(context.Context, *regbiz.Registration) (*regbiz.Registration, error) {
	return nil, nil
}
func (r *fakeRegRepo) ConfirmRegistration(context.Context, uuid.UUID, time.Time) (*regbiz.Registration, error) {
	return nil, nil
}
func (r *fakeRegRepo) CancelRegistration(context.Context, uuid.UUID, time.Time) (*regbiz.Registration, bool, error) {
	return nil, false, nil
}
func (r *fakeRegRepo) WithdrawRegistration(context.Context, uuid.UUID, time.Time) (*regbiz.Registration, bool, error) {
	return nil, false, nil
}

type fakeWaitlistRepo struct {
	items       map[uuid.UUID]*Waitlist
	updateCalls int
	createCalls int
}

func (r *fakeWaitlistRepo) FindByID(_ context.Context, id uuid.UUID) (*Waitlist, error) {
	w, ok := r.items[id]
	if !ok {
		return nil, ErrWaitlistNotFound
	}
	cp := *w
	return &cp, nil
}
func (r *fakeWaitlistRepo) ListWaitlists(context.Context, ...biz.ListOption) ([]*Waitlist, error) {
	out := make([]*Waitlist, 0, len(r.items))
	for _, w := range r.items {
		cp := *w
		out = append(out, &cp)
	}
	return out, nil
}
func (r *fakeWaitlistRepo) CreateWaitlist(_ context.Context, w *Waitlist) (*Waitlist, error) {
	r.createCalls++
	for _, existing := range r.items {
		if existing.EventID == w.EventID && existing.GroupID == w.GroupID &&
			existing.Status == StatusWaiting && existing.PlayerID != nil && w.PlayerID != nil &&
			*existing.PlayerID == *w.PlayerID {
			return nil, ErrWaitlistAlreadyExists
		}
	}
	// 计算队列序号：同赛事同报名单元 waiting/notified 的最大序号 + 1
	maxPos := 0
	for _, existing := range r.items {
		if existing.EventID == w.EventID && existing.GroupID == w.GroupID &&
			(existing.Status == StatusWaiting || existing.Status == StatusNotified) &&
			existing.PositionNo > maxPos {
			maxPos = existing.PositionNo
		}
	}
	w.PositionNo = maxPos + 1
	if w.ID == uuid.Nil {
		w.ID = uuid.New()
	}
	cp := *w
	r.items[w.ID] = &cp
	return w, nil
}
func (r *fakeWaitlistRepo) UpdateWaitlist(_ context.Context, w *Waitlist) (*Waitlist, error) {
	r.updateCalls++
	if _, ok := r.items[w.ID]; !ok {
		return nil, ErrWaitlistNotFound
	}
	cp := *w
	r.items[w.ID] = &cp
	return w, nil
}

type fixture struct {
	events  *fakeEventRepo
	groups  *fakeGroupRepo
	players *fakePlayerRepo
	regs    *fakeRegRepo
	waits   *fakeWaitlistRepo
	uc      *WaitlistUsecase
	eventID uuid.UUID
	groupID uuid.UUID
	player1 uuid.UUID
	player2 uuid.UUID
}

func newFixture(eventStatus eventbiz.EventStatus) *fixture {
	f := &fixture{
		events:  &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{}},
		groups:  &fakeGroupRepo{items: map[uuid.UUID]*eventbiz.EventGroup{}},
		players: &fakePlayerRepo{items: map[uuid.UUID]*playerbiz.Player{}},
		regs:    &fakeRegRepo{items: map[uuid.UUID]*regbiz.Registration{}},
	}
	f.eventID = uuid.New()
	f.events.items[f.eventID] = &eventbiz.Event{ID: f.eventID, Name: "赛事", Status: eventStatus}
	f.groupID = uuid.New()
	f.groups.items[f.groupID] = &eventbiz.EventGroup{
		ID: f.groupID, EventID: f.eventID, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeFolk,
		Quota: 1, Taken: 1, Enabled: true,
	}
	f.player1 = uuid.New()
	f.player2 = uuid.New()
	f.players.items[f.player1] = &playerbiz.Player{ID: f.player1, PlayerNo: "no00001", Name: "张三"}
	f.players.items[f.player2] = &playerbiz.Player{ID: f.player2, PlayerNo: "no00002", Name: "李四"}
	f.waits = &fakeWaitlistRepo{items: map[uuid.UUID]*Waitlist{}}
	f.uc = NewWaitlistUsecase(f.waits, f.events, f.groups, f.players, f.regs, nil)
	return f
}

func requireWaitReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestCreateWaitlist_Success(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	phone := " 13800138000 "
	got, err := f.uc.CreateWaitlist(context.Background(), &Waitlist{
		EventID:     f.eventID,
		GroupID:     f.groupID,
		PlayerID:    &f.player1,
		Name:        " 张三 ",
		Institution: strPtr(" 小天鹅 "),
		Phone:       phone,
	})
	if err != nil {
		t.Fatalf("创建候补失败: %v", err)
	}
	if got.Status != StatusWaiting {
		t.Fatalf("新建候补状态应为 waiting，实际=%s", got.Status)
	}
	if got.PositionNo != 1 {
		t.Fatalf("首个候补序号应为 1，实际=%d", got.PositionNo)
	}
	if got.DanceType != eventbiz.DanceTypeFolk {
		t.Fatalf("舞种快照异常: %s", got.DanceType)
	}
	if got.Name != "张三" || got.Phone != "13800138000" {
		t.Fatalf("姓名/手机号应去除首尾空白: %q/%q", got.Name, got.Phone)
	}
	if got.Institution == nil || *got.Institution != "小天鹅" {
		t.Fatalf("机构应去除首尾空白: %v", got.Institution)
	}
}

func TestCreateWaitlist_Validation(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)

	cases := []struct {
		name string
		in   *Waitlist
	}{
		{name: "空姓名", in: &Waitlist{EventID: f.eventID, GroupID: f.groupID, Phone: "13800138000"}},
		{name: "空手机号", in: &Waitlist{EventID: f.eventID, GroupID: f.groupID, Name: "张三"}},
		{name: "缺赛事", in: &Waitlist{GroupID: f.groupID, Name: "张三", Phone: "13800138000"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.uc.CreateWaitlist(context.Background(), tc.in)
			requireWaitReason(t, err, waitlistv1.ErrorReason_INVALID_WAITLIST_PARAMETER.String())
		})
	}

	// 赛事不存在
	_, err := f.uc.CreateWaitlist(context.Background(), &Waitlist{EventID: uuid.New(), GroupID: f.groupID, Name: "张三", Phone: "13800138000"})
	requireWaitReason(t, err, eventbiz.ErrEventNotFound.Reason)

	// 组别不属于该赛事
	otherGroup := uuid.New()
	f.groups.items[otherGroup] = &eventbiz.EventGroup{ID: otherGroup, EventID: uuid.New(), Level: eventbiz.LevelU13, DanceType: eventbiz.DanceTypeClassical, Enabled: true}
	_, err = f.uc.CreateWaitlist(context.Background(), &Waitlist{EventID: f.eventID, GroupID: otherGroup, Name: "张三", Phone: "13800138000"})
	requireWaitReason(t, err, eventbiz.ErrEventGroupNotFound.Reason)

	// 组别关闭
	f.groups.items[f.groupID].Enabled = false
	_, err = f.uc.CreateWaitlist(context.Background(), &Waitlist{EventID: f.eventID, GroupID: f.groupID, Name: "张三", Phone: "13800138000"})
	requireWaitReason(t, err, eventbiz.ErrEventGroupDisabled.Reason)
	f.groups.items[f.groupID].Enabled = true

	// 选手不存在
	missing := uuid.New()
	_, err = f.uc.CreateWaitlist(context.Background(), &Waitlist{EventID: f.eventID, GroupID: f.groupID, PlayerID: &missing, Name: "张三", Phone: "13800138000"})
	requireWaitReason(t, err, playerbiz.ErrPlayerNotFound.Reason)
}

func TestCreateWaitlist_EventNotRegistering(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	f.events.items[f.eventID].Status = eventbiz.EventStatusOffline
	_, err := f.uc.CreateWaitlist(context.Background(), &Waitlist{EventID: f.eventID, GroupID: f.groupID, Name: "张三", Phone: "13800138000"})
	requireWaitReason(t, err, "INVALID_EVENT_STATUS")
}

func TestCreateWaitlist_QueueAndDuplicate(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	create := func(player *uuid.UUID, name string) *Waitlist {
		w, err := f.uc.CreateWaitlist(context.Background(), &Waitlist{
			EventID: f.eventID, GroupID: f.groupID, PlayerID: player, Name: name, Phone: "13800138000",
		})
		if err != nil {
			t.Fatalf("创建候补 %s 失败: %v", name, err)
		}
		return w
	}
	w1 := create(&f.player1, "张三")
	w2 := create(&f.player2, "李四")
	w3 := create(nil, "无证件")
	if w1.PositionNo != 1 || w2.PositionNo != 2 || w3.PositionNo != 3 {
		t.Fatalf("队列序号应为 1/2/3，实际=%d/%d/%d", w1.PositionNo, w2.PositionNo, w3.PositionNo)
	}
	// 同一选手同单位等待中重复
	_, err := f.uc.CreateWaitlist(context.Background(), &Waitlist{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: &f.player1, Name: "张三", Phone: "13800138000",
	})
	requireWaitReason(t, err, waitlistv1.ErrorReason_WAITLIST_ALREADY_EXISTS.String())

	// 移出后可重新排队
	if _, err := f.uc.RemoveWaitlist(context.Background(), w2.ID); err != nil {
		t.Fatal(err)
	}
	w4 := create(&f.player2, "李四")
	if w4.PositionNo != 4 {
		t.Fatalf("重新排队序号应为 4，实际=%d", w4.PositionNo)
	}
	// 无证件登记（player_id 为空）可重复创建
	create(nil, "无证件2")
}

func TestNotifyWaitlist(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	w, err := f.uc.CreateWaitlist(context.Background(), &Waitlist{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: &f.player1, Name: "张三", Phone: "13800138000",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.uc.NotifyWaitlist(context.Background(), w.ID)
	if err != nil {
		t.Fatalf("标记已通知失败: %v", err)
	}
	if got.Status != StatusNotified || got.NotifiedAt == nil {
		t.Fatalf("通知结果异常: status=%s notified=%v", got.Status, got.NotifiedAt)
	}
	// 重复通知被拒绝
	_, err = f.uc.NotifyWaitlist(context.Background(), w.ID)
	requireWaitReason(t, err, waitlistv1.ErrorReason_INVALID_WAITLIST_STATUS.String())
}

func TestRemoveAndGiveUpWaitlist(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	create := func() *Waitlist {
		w, err := f.uc.CreateWaitlist(context.Background(), &Waitlist{
			EventID: f.eventID, GroupID: f.groupID, Name: "张三", Phone: "13800138000",
		})
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	// waiting -> removed
	w1 := create()
	got, err := f.uc.RemoveWaitlist(context.Background(), w1.ID)
	if err != nil || got.Status != StatusRemoved || got.HandledAt == nil {
		t.Fatalf("移出队列异常: status=%s err=%v", got.Status, err)
	}
	// notified -> given_up
	w2 := create()
	if _, err := f.uc.NotifyWaitlist(context.Background(), w2.ID); err != nil {
		t.Fatal(err)
	}
	got, err = f.uc.GiveUpWaitlist(context.Background(), w2.ID)
	if err != nil || got.Status != StatusGivenUp || got.HandledAt == nil {
		t.Fatalf("放弃候补异常: status=%s err=%v", got.Status, err)
	}
	// 终态不可再操作
	_, err = f.uc.NotifyWaitlist(context.Background(), w1.ID)
	requireWaitReason(t, err, waitlistv1.ErrorReason_INVALID_WAITLIST_STATUS.String())
	_, err = f.uc.RemoveWaitlist(context.Background(), w2.ID)
	requireWaitReason(t, err, waitlistv1.ErrorReason_INVALID_WAITLIST_STATUS.String())
}

func TestConvertWaitlist(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	w, err := f.uc.CreateWaitlist(context.Background(), &Waitlist{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: &f.player1, Name: "张三", Phone: "13800138000",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.uc.NotifyWaitlist(context.Background(), w.ID); err != nil {
		t.Fatal(err)
	}
	regID := uuid.New()
	f.regs.items[regID] = &regbiz.Registration{
		ID: regID, EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1,
		Status: regbiz.StatusActive,
	}
	got, err := f.uc.ConvertWaitlist(context.Background(), w.ID, regID)
	if err != nil {
		t.Fatalf("关联报名失败: %v", err)
	}
	if got.Status != StatusConverted || got.ConvertedRegistrationID == nil || *got.ConvertedRegistrationID != regID || got.HandledAt == nil {
		t.Fatalf("转报名结果异常: %+v", got)
	}
	// 重复转报名被拒绝
	_, err = f.uc.ConvertWaitlist(context.Background(), w.ID, regID)
	requireWaitReason(t, err, waitlistv1.ErrorReason_INVALID_WAITLIST_STATUS.String())

	// 校验不匹配：报名不属于该赛事/报名单元/选手，或报名状态非进行中
	w2, _ := f.uc.CreateWaitlist(context.Background(), &Waitlist{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: &f.player2, Name: "李四", Phone: "13800138000",
	})
	// 报名不存在
	_, err = f.uc.ConvertWaitlist(context.Background(), w2.ID, uuid.New())
	requireWaitReason(t, err, regbiz.ErrRegistrationNotFound.Reason)
	// 选手不匹配
	wrongPlayer := uuid.New()
	f.regs.items[wrongPlayer] = &regbiz.Registration{
		ID: wrongPlayer, EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1, Status: regbiz.StatusActive,
	}
	_, err = f.uc.ConvertWaitlist(context.Background(), w2.ID, wrongPlayer)
	requireWaitReason(t, err, waitlistv1.ErrorReason_INVALID_WAITLIST_PARAMETER.String())
	// 状态不允许（已取消报名）
	canceled := uuid.New()
	f.regs.items[canceled] = &regbiz.Registration{
		ID: canceled, EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player2, Status: regbiz.StatusCanceled,
	}
	_, err = f.uc.ConvertWaitlist(context.Background(), w2.ID, canceled)
	requireWaitReason(t, err, waitlistv1.ErrorReason_INVALID_WAITLIST_PARAMETER.String())
}

func TestWaitlist_NotFound(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	_, err := f.uc.GetWaitlist(context.Background(), uuid.New())
	requireWaitReason(t, err, waitlistv1.ErrorReason_WAITLIST_NOT_FOUND.String())
	_, err = f.uc.NotifyWaitlist(context.Background(), uuid.New())
	requireWaitReason(t, err, waitlistv1.ErrorReason_WAITLIST_NOT_FOUND.String())
	_, err = f.uc.RemoveWaitlist(context.Background(), uuid.New())
	requireWaitReason(t, err, waitlistv1.ErrorReason_WAITLIST_NOT_FOUND.String())
	_, err = f.uc.GiveUpWaitlist(context.Background(), uuid.New())
	requireWaitReason(t, err, waitlistv1.ErrorReason_WAITLIST_NOT_FOUND.String())
	_, err = f.uc.ConvertWaitlist(context.Background(), uuid.New(), uuid.New())
	requireWaitReason(t, err, waitlistv1.ErrorReason_WAITLIST_NOT_FOUND.String())
}

func strPtr(s string) *string { return &s }

var _ WaitlistRepo = (*fakeWaitlistRepo)(nil)
