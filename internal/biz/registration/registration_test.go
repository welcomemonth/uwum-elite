package registration

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	registrationv1 "github.com/welcomemonth/uwum-elite/api/registration/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
)

// ---- 测试替身：赛事 / 组别 / 选手 / 报名仓储 ----

type fakeEventRepo struct {
	items map[uuid.UUID]*eventbiz.Event
}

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

type fakeEventGroupRepo struct {
	items map[uuid.UUID]*eventbiz.EventGroup
}

func (r *fakeEventGroupRepo) FindEventGroupByID(_ context.Context, id uuid.UUID) (*eventbiz.EventGroup, error) {
	g, ok := r.items[id]
	if !ok {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	cp := *g
	return &cp, nil
}
func (r *fakeEventGroupRepo) ListEventGroupsByEvent(context.Context, uuid.UUID) ([]*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeEventGroupRepo) CreateEventGroup(context.Context, *eventbiz.EventGroup) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeEventGroupRepo) DeleteEventGroup(context.Context, uuid.UUID) error { return nil }
func (r *fakeEventGroupRepo) UpdateEventGroupQuota(context.Context, uuid.UUID, int) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeEventGroupRepo) SetEventGroupEnabled(context.Context, uuid.UUID, bool) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeEventGroupRepo) ReserveSeat(context.Context, uuid.UUID) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeEventGroupRepo) ReleaseSeat(context.Context, uuid.UUID) (*eventbiz.EventGroup, error) {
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

type fakeRegistrationRepo struct {
	items         map[uuid.UUID]*Registration
	groups        *fakeEventGroupRepo
	confirmCalls  int
	cancelCalls   int
	withdrawCalls int
	createCalls   int
}

func (r *fakeRegistrationRepo) FindByID(_ context.Context, id uuid.UUID) (*Registration, error) {
	reg, ok := r.items[id]
	if !ok {
		return nil, ErrRegistrationNotFound
	}
	cp := *reg
	return &cp, nil
}
func (r *fakeRegistrationRepo) ListRegistrations(context.Context, ...biz.ListOption) ([]*Registration, error) {
	out := make([]*Registration, 0, len(r.items))
	for _, reg := range r.items {
		cp := *reg
		out = append(out, &cp)
	}
	return out, nil
}
func (r *fakeRegistrationRepo) CreateRegistration(_ context.Context, reg *Registration) (*Registration, error) {
	r.createCalls++
	for _, existing := range r.items {
		if !existing.Status.inFlight() {
			continue
		}
		if existing.EventID == reg.EventID && existing.PlayerID == reg.PlayerID && existing.GroupID == reg.GroupID {
			return nil, ErrRegistrationGroupConflict
		}
		if existing.EventID == reg.EventID && existing.PlayerID == reg.PlayerID && existing.Level == reg.Level {
			return nil, ErrRegistrationLevelConflict
		}
	}
	g, ok := r.groups.items[reg.GroupID]
	if !ok {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	if !g.Enabled {
		return nil, eventbiz.ErrEventGroupDisabled
	}
	if g.Taken >= g.Quota {
		return nil, eventbiz.ErrEventGroupFull
	}
	g.Taken++
	if reg.ID == uuid.Nil {
		reg.ID = uuid.New()
	}
	cp := *reg
	r.items[reg.ID] = &cp
	return reg, nil
}
func (r *fakeRegistrationRepo) ConfirmRegistration(_ context.Context, id uuid.UUID, now time.Time) (*Registration, error) {
	r.confirmCalls++
	reg, ok := r.items[id]
	if !ok {
		return nil, ErrRegistrationNotFound
	}
	reg.Status = StatusActive
	reg.ConfirmedAt = &now
	cp := *reg
	return &cp, nil
}
func (r *fakeRegistrationRepo) CancelRegistration(_ context.Context, id uuid.UUID, now time.Time) (*Registration, bool, error) {
	r.cancelCalls++
	reg, ok := r.items[id]
	if !ok {
		return nil, false, ErrRegistrationNotFound
	}
	released := reg.Status.inFlight()
	if released {
		if g, ok := r.groups.items[reg.GroupID]; ok && g.Taken > 0 {
			g.Taken--
		}
	}
	reg.Status = StatusCanceled
	reg.CanceledAt = &now
	cp := *reg
	return &cp, released, nil
}
func (r *fakeRegistrationRepo) WithdrawRegistration(_ context.Context, id uuid.UUID, now time.Time) (*Registration, bool, error) {
	r.withdrawCalls++
	reg, ok := r.items[id]
	if !ok {
		return nil, false, ErrRegistrationNotFound
	}
	if g, ok := r.groups.items[reg.GroupID]; ok && g.Taken > 0 {
		g.Taken--
	}
	reg.Status = StatusWithdrawn
	reg.WithdrawnAt = &now
	cp := *reg
	return &cp, true, nil
}

type fixture struct {
	events  *fakeEventRepo
	groups  *fakeEventGroupRepo
	players *fakePlayerRepo
	regs    *fakeRegistrationRepo
	uc      *RegistrationUsecase
	eventID uuid.UUID
	groupID uuid.UUID
	player1 uuid.UUID
	player2 uuid.UUID
}

func newFixture(eventStatus eventbiz.EventStatus) *fixture {
	f := &fixture{
		events:  &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{}},
		groups:  &fakeEventGroupRepo{items: map[uuid.UUID]*eventbiz.EventGroup{}},
		players: &fakePlayerRepo{items: map[uuid.UUID]*playerbiz.Player{}},
	}
	f.eventID = uuid.New()
	f.events.items[f.eventID] = &eventbiz.Event{ID: f.eventID, Name: "赛事", Status: eventStatus}
	f.groupID = uuid.New()
	f.groups.items[f.groupID] = &eventbiz.EventGroup{
		ID: f.groupID, EventID: f.eventID, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical,
		Quota: 2, Taken: 0, Enabled: true,
	}
	f.player1 = uuid.New()
	f.player2 = uuid.New()
	f.players.items[f.player1] = &playerbiz.Player{ID: f.player1, PlayerNo: "no00001", Name: "张三"}
	f.players.items[f.player2] = &playerbiz.Player{ID: f.player2, PlayerNo: "no00002", Name: "李四"}
	f.regs = &fakeRegistrationRepo{items: map[uuid.UUID]*Registration{}, groups: f.groups}
	f.uc = NewRegistrationUsecase(f.regs, f.events, f.groups, f.players, nil)
	return f
}

func requireRegReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestCreateRegistration_Success(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	adminID := uuid.New()
	phone := " 13800138000 "
	got, err := f.uc.CreateRegistration(context.Background(), &Registration{
		EventID:          f.eventID,
		GroupID:          f.groupID,
		PlayerID:         f.player1,
		ContactPhone:     &phone,
		Source:           SourceManual,
		CreatedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("创建报名失败: %v", err)
	}
	if got.Status != StatusPendingPayment {
		t.Fatalf("新建报名状态应为 pending_payment，实际=%s", got.Status)
	}
	if got.Level != eventbiz.LevelU11 || got.DanceType != eventbiz.DanceTypeClassical {
		t.Fatalf("组别/舞种快照异常: %s/%s", got.Level, got.DanceType)
	}
	if got.ContactPhone == nil || *got.ContactPhone != "13800138000" {
		t.Fatalf("联系电话应去除首尾空白: %v", got.ContactPhone)
	}
	if got.SubmittedAt.IsZero() {
		t.Fatal("submitted_at 应有值")
	}
	if got.Source != SourceManual || got.CreatedByAdminID == nil || *got.CreatedByAdminID != adminID {
		t.Fatalf("来源/创建人异常: source=%s admin=%v", got.Source, got.CreatedByAdminID)
	}
	if f.groups.items[f.groupID].Taken != 1 {
		t.Fatalf("创建成功后应占用 1 个名额，实际=%d", f.groups.items[f.groupID].Taken)
	}
}

func TestCreateRegistration_DefaultsSourceMiniapp(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	got, err := f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != SourceMiniapp {
		t.Fatalf("未传 source 应默认 miniapp，实际=%s", got.Source)
	}
}

func TestCreateRegistration_Validation(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)

	// 非法来源
	_, err := f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1, Source: "web",
	})
	requireRegReason(t, err, registrationv1.ErrorReason_INVALID_REGISTRATION_PARAMETER.String())

	// 赛事不存在
	_, err = f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: uuid.New(), GroupID: f.groupID, PlayerID: f.player1,
	})
	requireRegReason(t, err, eventbiz.ErrEventNotFound.Reason)

	// 组别不属于该赛事
	otherGroup := uuid.New()
	f.groups.items[otherGroup] = &eventbiz.EventGroup{
		ID: otherGroup, EventID: uuid.New(), Level: eventbiz.LevelU13, DanceType: eventbiz.DanceTypeFolk,
		Quota: 5, Enabled: true,
	}
	_, err = f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: otherGroup, PlayerID: f.player1,
	})
	requireRegReason(t, err, eventbiz.ErrEventGroupNotFound.Reason)

	// 选手不存在
	_, err = f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: uuid.New(),
	})
	requireRegReason(t, err, playerbiz.ErrPlayerNotFound.Reason)
}

func TestCreateRegistration_EventNotRegistering(t *testing.T) {
	for _, status := range []eventbiz.EventStatus{eventbiz.EventStatusDraft, eventbiz.EventStatusRegClosed, eventbiz.EventStatusOffline} {
		f := newFixture(status)
		_, err := f.uc.CreateRegistration(context.Background(), &Registration{
			EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1,
		})
		requireRegReason(t, err, "INVALID_EVENT_STATUS")
		if f.groups.items[f.groupID].Taken != 0 {
			t.Fatal("拒绝报名时不应占用名额")
		}
	}
}

func TestCreateRegistration_GroupState(t *testing.T) {
	// 已关闭组别
	f := newFixture(eventbiz.EventStatusRegistering)
	f.groups.items[f.groupID].Enabled = false
	_, err := f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1,
	})
	requireRegReason(t, err, eventbiz.ErrEventGroupDisabled.Reason)

	// 名额已满
	f2 := newFixture(eventbiz.EventStatusRegistering)
	f2.groups.items[f2.groupID].Taken = 2
	_, err = f2.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f2.eventID, GroupID: f2.groupID, PlayerID: f2.player1,
	})
	requireRegReason(t, err, eventbiz.ErrEventGroupFull.Reason)
}

func TestCreateRegistration_Conflicts(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	in := func(player uuid.UUID, group uuid.UUID) *Registration {
		return &Registration{EventID: f.eventID, GroupID: group, PlayerID: player}
	}
	if _, err := f.uc.CreateRegistration(context.Background(), in(f.player1, f.groupID)); err != nil {
		t.Fatal(err)
	}

	// 同报名单元重复
	_, err := f.uc.CreateRegistration(context.Background(), in(f.player1, f.groupID))
	requireRegReason(t, err, registrationv1.ErrorReason_REGISTRATION_GROUP_CONFLICT.String())
	if f.groups.items[f.groupID].Taken != 1 {
		t.Fatalf("冲突时不应占用名额，实际 taken=%d", f.groups.items[f.groupID].Taken)
	}

	// 同赛事同选手同组别级别（不同舞种）重复
	folkGroup := uuid.New()
	f.groups.items[folkGroup] = &eventbiz.EventGroup{
		ID: folkGroup, EventID: f.eventID, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeFolk,
		Quota: 5, Enabled: true,
	}
	_, err = f.uc.CreateRegistration(context.Background(), in(f.player1, folkGroup))
	requireRegReason(t, err, registrationv1.ErrorReason_REGISTRATION_LEVEL_CONFLICT.String())

	// 另一名选手可正常报名
	if _, err := f.uc.CreateRegistration(context.Background(), in(f.player2, f.groupID)); err != nil {
		t.Fatalf("另一名选手报名失败: %v", err)
	}
}

func TestConfirmRegistration(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	reg, err := f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.uc.ConfirmRegistration(context.Background(), reg.ID)
	if err != nil {
		t.Fatalf("确认报名失败: %v", err)
	}
	if got.Status != StatusActive || got.ConfirmedAt == nil {
		t.Fatalf("确认后状态异常: status=%s confirmed=%v", got.Status, got.ConfirmedAt)
	}
	if f.regs.confirmCalls != 1 {
		t.Fatalf("应调用一次确认，实际=%d", f.regs.confirmCalls)
	}
	// 重复确认被拒绝
	_, err = f.uc.ConfirmRegistration(context.Background(), reg.ID)
	requireRegReason(t, err, registrationv1.ErrorReason_INVALID_REGISTRATION_STATUS.String())
	if f.regs.confirmCalls != 1 {
		t.Fatal("状态不允许时不应调用仓储")
	}
}

func TestCancelRegistration(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	reg, err := f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1,
	})
	if err != nil {
		t.Fatal(err)
	}
	got, released, err := f.uc.CancelRegistration(context.Background(), reg.ID)
	if err != nil {
		t.Fatalf("取消报名失败: %v", err)
	}
	if got.Status != StatusCanceled || got.CanceledAt == nil || !released {
		t.Fatalf("取消结果异常: status=%s released=%v", got.Status, released)
	}
	if f.groups.items[f.groupID].Taken != 0 {
		t.Fatalf("取消后应释放名额，实际 taken=%d", f.groups.items[f.groupID].Taken)
	}
	// 重复取消幂等：不再释放名额
	got, released, err = f.uc.CancelRegistration(context.Background(), reg.ID)
	if err != nil {
		t.Fatalf("重复取消应幂等: %v", err)
	}
	if released || got.Status != StatusCanceled {
		t.Fatalf("重复取消结果异常: released=%v status=%s", released, got.Status)
	}
	if f.regs.cancelCalls != 1 {
		t.Fatalf("重复取消不应再次调用仓储，实际=%d", f.regs.cancelCalls)
	}

	// 已退赛不可取消
	f2 := newFixture(eventbiz.EventStatusRegistering)
	reg2, _ := f2.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f2.eventID, GroupID: f2.groupID, PlayerID: f2.player1,
	})
	if _, err := f2.uc.ConfirmRegistration(context.Background(), reg2.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f2.uc.WithdrawRegistration(context.Background(), reg2.ID); err != nil {
		t.Fatal(err)
	}
	_, _, err = f2.uc.CancelRegistration(context.Background(), reg2.ID)
	requireRegReason(t, err, registrationv1.ErrorReason_INVALID_REGISTRATION_STATUS.String())
}

func TestWithdrawRegistration(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	reg, err := f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 待支付状态不可退赛
	_, _, err = f.uc.WithdrawRegistration(context.Background(), reg.ID)
	requireRegReason(t, err, registrationv1.ErrorReason_INVALID_REGISTRATION_STATUS.String())

	if _, err := f.uc.ConfirmRegistration(context.Background(), reg.ID); err != nil {
		t.Fatal(err)
	}
	got, released, err := f.uc.WithdrawRegistration(context.Background(), reg.ID)
	if err != nil {
		t.Fatalf("退赛失败: %v", err)
	}
	if got.Status != StatusWithdrawn || got.WithdrawnAt == nil || !released {
		t.Fatalf("退赛结果异常: status=%s released=%v", got.Status, released)
	}
	if f.groups.items[f.groupID].Taken != 0 {
		t.Fatalf("退赛后应释放名额，实际 taken=%d", f.groups.items[f.groupID].Taken)
	}
	// 重复退赛幂等
	_, released, err = f.uc.WithdrawRegistration(context.Background(), reg.ID)
	if err != nil {
		t.Fatalf("重复退赛应幂等: %v", err)
	}
	if released {
		t.Fatal("重复退赛 released 应为 false")
	}
	if f.regs.withdrawCalls != 1 {
		t.Fatalf("重复退赛不应再次调用仓储，实际=%d", f.regs.withdrawCalls)
	}
}

func TestCancelThenRecreateAllowed(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	first, err := f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.uc.CancelRegistration(context.Background(), first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.uc.CreateRegistration(context.Background(), &Registration{
		EventID: f.eventID, GroupID: f.groupID, PlayerID: f.player1,
	}); err != nil {
		t.Fatalf("取消后重新报名应允许: %v", err)
	}
}

func TestRegistration_NotFound(t *testing.T) {
	f := newFixture(eventbiz.EventStatusRegistering)
	_, err := f.uc.GetRegistration(context.Background(), uuid.New())
	requireRegReason(t, err, registrationv1.ErrorReason_REGISTRATION_NOT_FOUND.String())
	_, err = f.uc.ConfirmRegistration(context.Background(), uuid.New())
	requireRegReason(t, err, registrationv1.ErrorReason_REGISTRATION_NOT_FOUND.String())
	_, _, err = f.uc.CancelRegistration(context.Background(), uuid.New())
	requireRegReason(t, err, registrationv1.ErrorReason_REGISTRATION_NOT_FOUND.String())
	_, _, err = f.uc.WithdrawRegistration(context.Background(), uuid.New())
	requireRegReason(t, err, registrationv1.ErrorReason_REGISTRATION_NOT_FOUND.String())
}

var _ RegistrationRepo = (*fakeRegistrationRepo)(nil)
