package event

import (
	"context"
	"testing"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
)

// fakeEventGroupRepo 是内存版 EventGroupRepo，用于隔离测试 biz 规则。
type fakeEventGroupRepo struct {
	items           map[uuid.UUID]*EventGroup
	createCalls     int
	deleteCalls     int
	reserveCalls    int
	releaseCalls    int
	nextID          uuid.UUID
	duplicateOnSave bool
}

func newFakeEventGroupRepo() *fakeEventGroupRepo {
	return &fakeEventGroupRepo{items: make(map[uuid.UUID]*EventGroup)}
}

func (r *fakeEventGroupRepo) FindEventGroupByID(_ context.Context, id uuid.UUID) (*EventGroup, error) {
	g, ok := r.items[id]
	if !ok {
		return nil, ErrEventGroupNotFound
	}
	cp := *g
	return &cp, nil
}

func (r *fakeEventGroupRepo) ListEventGroupsByEvent(_ context.Context, eventID uuid.UUID) ([]*EventGroup, error) {
	out := make([]*EventGroup, 0)
	for _, g := range r.items {
		if g.EventID != eventID {
			continue
		}
		cp := *g
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeEventGroupRepo) CreateEventGroup(_ context.Context, g *EventGroup) (*EventGroup, error) {
	r.createCalls++
	if r.duplicateOnSave {
		return nil, ErrEventGroupAlreadyExists
	}
	for _, existing := range r.items {
		if existing.EventID == g.EventID && existing.Level == g.Level && existing.DanceType == g.DanceType {
			return nil, ErrEventGroupAlreadyExists
		}
	}
	if g.ID == uuid.Nil {
		g.ID = uuid.New()
	}
	cp := *g
	r.items[g.ID] = &cp
	return g, nil
}

func (r *fakeEventGroupRepo) DeleteEventGroup(_ context.Context, id uuid.UUID) error {
	if _, ok := r.items[id]; !ok {
		return ErrEventGroupNotFound
	}
	r.deleteCalls++
	delete(r.items, id)
	return nil
}

func (r *fakeEventGroupRepo) UpdateEventGroupQuota(_ context.Context, id uuid.UUID, quota int) (*EventGroup, error) {
	g, ok := r.items[id]
	if !ok {
		return nil, ErrEventGroupNotFound
	}
	g.Quota = quota
	cp := *g
	return &cp, nil
}

func (r *fakeEventGroupRepo) SetEventGroupEnabled(_ context.Context, id uuid.UUID, enabled bool) (*EventGroup, error) {
	g, ok := r.items[id]
	if !ok {
		return nil, ErrEventGroupNotFound
	}
	g.Enabled = enabled
	cp := *g
	return &cp, nil
}

func (r *fakeEventGroupRepo) ReserveSeat(_ context.Context, id uuid.UUID) (*EventGroup, error) {
	g, ok := r.items[id]
	if !ok {
		return nil, ErrEventGroupNotFound
	}
	if !g.Enabled {
		return nil, ErrEventGroupDisabled
	}
	if g.Taken >= g.Quota {
		return nil, ErrEventGroupFull
	}
	r.reserveCalls++
	g.Taken++
	cp := *g
	return &cp, nil
}

func (r *fakeEventGroupRepo) ReleaseSeat(_ context.Context, id uuid.UUID) (*EventGroup, error) {
	g, ok := r.items[id]
	if !ok {
		return nil, ErrEventGroupNotFound
	}
	r.releaseCalls++
	if g.Taken > 0 {
		g.Taken--
	}
	cp := *g
	return &cp, nil
}

// requireGroupReason 断言错误存在且 reason 与预期一致。
func requireGroupReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func seedEvent(repo *fakeEventRepo, status EventStatus) uuid.UUID {
	id := uuid.New()
	repo.items[id] = &Event{ID: id, SeasonID: uuid.New(), Name: "测试赛事", Level: EventLevelGradeA, Status: status}
	return id
}

func newGroupUC() (*EventGroupUsecase, *fakeEventGroupRepo, *fakeEventRepo) {
	events := newFakeEventRepo()
	groups := newFakeEventGroupRepo()
	return NewEventGroupUsecase(groups, events, nil), groups, events
}

func TestCreateEventGroup_DerivesDefaultBirthYears(t *testing.T) {
	uc, groups, events := newGroupUC()
	eventID := seedEvent(events, EventStatusDraft)

	got, err := uc.CreateEventGroup(context.Background(), eventID, &EventGroup{
		Level:     LevelU11,
		DanceType: DanceTypeClassical,
		Quota:     40,
	})
	if err != nil {
		t.Fatalf("创建组别失败: %v", err)
	}
	if got.EventID != eventID {
		t.Fatalf("event_id 未写入: %v", got.EventID)
	}
	if got.BirthYearFrom != 2016 || got.BirthYearTo != 2018 {
		t.Fatalf("U11 默认出生年份应为 2016-2018，实际=%d-%d", got.BirthYearFrom, got.BirthYearTo)
	}
	if !got.Enabled {
		t.Fatal("新建组别默认应启用")
	}
	if got.Taken != 0 {
		t.Fatalf("新建组别 taken 应为 0，实际=%d", got.Taken)
	}
	if groups.createCalls != 1 {
		t.Fatalf("应调用一次仓储创建，实际=%d", groups.createCalls)
	}
}

func TestCreateEventGroup_Validation(t *testing.T) {
	uc, _, events := newGroupUC()
	eventID := seedEvent(events, EventStatusDraft)

	cases := []struct {
		name string
		in   *EventGroup
	}{
		{name: "非法组别", in: &EventGroup{Level: "U99", DanceType: DanceTypeClassical, Quota: 10}},
		{name: "非法舞种", in: &EventGroup{Level: LevelU11, DanceType: "ballet", Quota: 10}},
		{name: "名额为 0", in: &EventGroup{Level: LevelU11, DanceType: DanceTypeClassical, Quota: 0}},
		{name: "名额为负", in: &EventGroup{Level: LevelU11, DanceType: DanceTypeClassical, Quota: -1}},
		{
			name: "出生年份倒序",
			in:   &EventGroup{Level: LevelU11, DanceType: DanceTypeClassical, Quota: 10, BirthYearFrom: 2018, BirthYearTo: 2016},
		},
		{
			name: "只填了起始年份",
			in:   &EventGroup{Level: LevelU11, DanceType: DanceTypeClassical, Quota: 10, BirthYearFrom: 2016},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.CreateEventGroup(context.Background(), eventID, tc.in)
			requireGroupReason(t, err, eventv1.ErrorReason_INVALID_EVENT_GROUP_PARAMETER.String())
		})
	}
}

func TestCreateEventGroup_OnlyEditableEvent(t *testing.T) {
	uc, _, events := newGroupUC()
	for _, status := range []EventStatus{
		EventStatusRegistering, EventStatusRegClosed, EventStatusOngoing, EventStatusFinished, EventStatusOffline,
	} {
		eventID := seedEvent(events, status)
		_, err := uc.CreateEventGroup(context.Background(), eventID, &EventGroup{
			Level: LevelU13, DanceType: DanceTypeFolk, Quota: 10,
		})
		requireGroupReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())
	}
}

func TestCreateEventGroup_EventNotFound(t *testing.T) {
	uc, _, _ := newGroupUC()
	_, err := uc.CreateEventGroup(context.Background(), uuid.New(), &EventGroup{
		Level: LevelU11, DanceType: DanceTypeClassical, Quota: 10,
	})
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_NOT_FOUND.String())
}

func TestCreateEventGroup_Duplicate(t *testing.T) {
	uc, _, events := newGroupUC()
	eventID := seedEvent(events, EventStatusDraft)
	in := &EventGroup{Level: LevelU15, DanceType: DanceTypeFolk, Quota: 20}
	if _, err := uc.CreateEventGroup(context.Background(), eventID, in); err != nil {
		t.Fatalf("首次创建失败: %v", err)
	}
	_, err := uc.CreateEventGroup(context.Background(), eventID, &EventGroup{
		Level: LevelU15, DanceType: DanceTypeFolk, Quota: 30,
	})
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_GROUP_ALREADY_EXISTS.String())
}

func TestListAndGetEventGroup(t *testing.T) {
	uc, _, events := newGroupUC()
	eventID := seedEvent(events, EventStatusDraft)
	otherID := seedEvent(events, EventStatusDraft)

	g1, err := uc.CreateEventGroup(context.Background(), eventID, &EventGroup{Level: LevelU11, DanceType: DanceTypeClassical, Quota: 10})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.CreateEventGroup(context.Background(), eventID, &EventGroup{Level: LevelU13, DanceType: DanceTypeClassical, Quota: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.CreateEventGroup(context.Background(), otherID, &EventGroup{Level: LevelU11, DanceType: DanceTypeClassical, Quota: 10}); err != nil {
		t.Fatal(err)
	}

	list, err := uc.ListEventGroups(context.Background(), eventID)
	if err != nil {
		t.Fatalf("列表查询失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应返回 2 个组别，实际=%d", len(list))
	}
	got, err := uc.GetEventGroup(context.Background(), eventID, g1.ID)
	if err != nil {
		t.Fatalf("详情查询失败: %v", err)
	}
	if got.ID != g1.ID {
		t.Fatalf("返回组别 ID 不匹配: %s", got.ID)
	}
	// 组别不属于该赛事时应视为不存在
	_, err = uc.GetEventGroup(context.Background(), otherID, g1.ID)
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_GROUP_NOT_FOUND.String())
}

func TestUpdateEventGroupQuota(t *testing.T) {
	uc, groups, events := newGroupUC()
	eventID := seedEvent(events, EventStatusRegistering)
	g := &EventGroup{ID: uuid.New(), EventID: eventID, Level: LevelU11, DanceType: DanceTypeClassical, Quota: 40, Taken: 35, Enabled: true}
	groups.items[g.ID] = g

	// 只能调大
	_, err := uc.UpdateEventGroupQuota(context.Background(), eventID, g.ID, 30)
	requireGroupReason(t, err, eventv1.ErrorReason_INVALID_EVENT_GROUP_PARAMETER.String())

	// 不能小于已占用人数
	g.Quota = 30
	_, err = uc.UpdateEventGroupQuota(context.Background(), eventID, g.ID, 25)
	requireGroupReason(t, err, eventv1.ErrorReason_INVALID_EVENT_GROUP_PARAMETER.String())

	updated, err := uc.UpdateEventGroupQuota(context.Background(), eventID, g.ID, 50)
	if err != nil {
		t.Fatalf("调大名额失败: %v", err)
	}
	if updated.Quota != 50 || updated.Remaining() != 15 {
		t.Fatalf("名额更新结果异常: quota=%d taken=%d remaining=%d", updated.Quota, updated.Taken, updated.Remaining())
	}
}

func TestUpdateEventGroupQuota_RejectsTerminalEvent(t *testing.T) {
	uc, groups, events := newGroupUC()
	for _, status := range []EventStatus{EventStatusFinished, EventStatusOffline} {
		eventID := seedEvent(events, status)
		g := &EventGroup{ID: uuid.New(), EventID: eventID, Level: LevelU11, DanceType: DanceTypeClassical, Quota: 10, Enabled: true}
		groups.items[g.ID] = g
		_, err := uc.UpdateEventGroupQuota(context.Background(), eventID, g.ID, 20)
		requireGroupReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())
	}
}

func TestToggleEventGroup_Status(t *testing.T) {
	uc, groups, events := newGroupUC()
	eventID := seedEvent(events, EventStatusRegistering)
	g := &EventGroup{ID: uuid.New(), EventID: eventID, Level: LevelU11, DanceType: DanceTypeFolk, Quota: 10, Enabled: true}
	groups.items[g.ID] = g

	closed, err := uc.CloseEventGroup(context.Background(), eventID, g.ID)
	if err != nil {
		t.Fatalf("关闭组别失败: %v", err)
	}
	if closed.Enabled {
		t.Fatal("关闭后 enabled 应为 false")
	}
	// 重复关闭保持幂等
	if _, err := uc.CloseEventGroup(context.Background(), eventID, g.ID); err != nil {
		t.Fatalf("重复关闭应幂等: %v", err)
	}

	reopened, err := uc.ReopenEventGroup(context.Background(), eventID, g.ID)
	if err != nil {
		t.Fatalf("重新开放失败: %v", err)
	}
	if !reopened.Enabled {
		t.Fatal("重开后 enabled 应为 true")
	}

	finishedID := seedEvent(events, EventStatusFinished)
	fg := &EventGroup{ID: uuid.New(), EventID: finishedID, Level: LevelU11, DanceType: DanceTypeFolk, Quota: 10, Enabled: true}
	groups.items[fg.ID] = fg
	_, err = uc.CloseEventGroup(context.Background(), finishedID, fg.ID)
	requireGroupReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())
}

func TestDeleteEventGroup_OnlyDraftOrUnpublished(t *testing.T) {
	uc, groups, events := newGroupUC()
	draftID := seedEvent(events, EventStatusDraft)
	registeringID := seedEvent(events, EventStatusRegistering)

	dg := &EventGroup{ID: uuid.New(), EventID: draftID, Level: LevelU11, DanceType: DanceTypeClassical, Quota: 10, Enabled: true}
	rg := &EventGroup{ID: uuid.New(), EventID: registeringID, Level: LevelU11, DanceType: DanceTypeClassical, Quota: 10, Enabled: true}
	groups.items[dg.ID] = dg
	groups.items[rg.ID] = rg

	err := uc.DeleteEventGroup(context.Background(), registeringID, rg.ID)
	requireGroupReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())
	if groups.deleteCalls != 0 {
		t.Fatal("状态不允许时不应删除")
	}

	if err := uc.DeleteEventGroup(context.Background(), draftID, dg.ID); err != nil {
		t.Fatalf("删除草稿赛事组别失败: %v", err)
	}
	if groups.deleteCalls != 1 {
		t.Fatalf("应调用一次删除，实际=%d", groups.deleteCalls)
	}
}

func TestReserveAndReleaseSeat(t *testing.T) {
	uc, groups, _ := newGroupUC()
	groupID := uuid.New()
	groups.items[groupID] = &EventGroup{
		ID: groupID, EventID: uuid.New(), Level: LevelU11, DanceType: DanceTypeClassical,
		Quota: 2, Taken: 1, Enabled: true,
	}

	got, err := uc.ReserveSeat(context.Background(), groupID)
	if err != nil {
		t.Fatalf("占名额失败: %v", err)
	}
	if got.Taken != 2 || got.Remaining() != 0 {
		t.Fatalf("占名额后应满员: taken=%d remaining=%d", got.Taken, got.Remaining())
	}
	// 已满员
	_, err = uc.ReserveSeat(context.Background(), groupID)
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_GROUP_FULL.String())

	// 释放一个名额后可再占
	released, err := uc.ReleaseSeat(context.Background(), groupID)
	if err != nil {
		t.Fatalf("释放名额失败: %v", err)
	}
	if released.Taken != 1 {
		t.Fatalf("释放后 taken 应为 1，实际=%d", released.Taken)
	}
	if _, err := uc.ReserveSeat(context.Background(), groupID); err != nil {
		t.Fatalf("释放后占名额失败: %v", err)
	}

	// 关闭的组别不能占名额
	disabledID := uuid.New()
	groups.items[disabledID] = &EventGroup{
		ID: disabledID, EventID: uuid.New(), Level: LevelU11, DanceType: DanceTypeFolk,
		Quota: 5, Taken: 0, Enabled: false,
	}
	_, err = uc.ReserveSeat(context.Background(), disabledID)
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_GROUP_DISABLED.String())
}

func TestEventGroup_NotFound(t *testing.T) {
	uc, _, events := newGroupUC()
	eventID := seedEvent(events, EventStatusDraft)

	_, err := uc.GetEventGroup(context.Background(), eventID, uuid.New())
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_GROUP_NOT_FOUND.String())
	_, err = uc.UpdateEventGroupQuota(context.Background(), eventID, uuid.New(), 10)
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_GROUP_NOT_FOUND.String())
	_, err = uc.CloseEventGroup(context.Background(), eventID, uuid.New())
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_GROUP_NOT_FOUND.String())
	err = uc.DeleteEventGroup(context.Background(), eventID, uuid.New())
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_GROUP_NOT_FOUND.String())
	_, err = uc.ReserveSeat(context.Background(), uuid.New())
	requireGroupReason(t, err, eventv1.ErrorReason_EVENT_GROUP_NOT_FOUND.String())
}

// 确保 fakeEventGroupRepo 满足仓储接口（编译期约束）。
var _ EventGroupRepo = (*fakeEventGroupRepo)(nil)
