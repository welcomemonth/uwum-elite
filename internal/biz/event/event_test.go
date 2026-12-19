package event

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

// fakeEventRepo 是内存版 EventRepo，用于隔离测试 biz 逻辑。
type fakeEventRepo struct {
	items       map[uuid.UUID]*Event
	deleteCalls int
}

func newFakeEventRepo() *fakeEventRepo {
	return &fakeEventRepo{items: make(map[uuid.UUID]*Event)}
}

func (r *fakeEventRepo) FindByID(_ context.Context, id uuid.UUID) (*Event, error) {
	e, ok := r.items[id]
	if !ok {
		return nil, ErrEventNotFound
	}
	cp := *e
	return &cp, nil
}

func (r *fakeEventRepo) ListEvents(context.Context, ...biz.ListOption) ([]*Event, error) {
	out := make([]*Event, 0, len(r.items))
	for _, e := range r.items {
		cp := *e
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeEventRepo) CreateEvent(_ context.Context, e *Event) (*Event, error) {
	if e.ID == uuid.Nil {
		e.ID = uuid.New()
	}
	cp := *e
	r.items[e.ID] = &cp
	return e, nil
}

func (r *fakeEventRepo) UpdateEvent(_ context.Context, e *Event) (*Event, error) {
	if _, ok := r.items[e.ID]; !ok {
		return nil, ErrEventNotFound
	}
	cp := *e
	r.items[e.ID] = &cp
	return e, nil
}

func (r *fakeEventRepo) DeleteEvent(_ context.Context, id uuid.UUID) error {
	if _, ok := r.items[id]; !ok {
		return ErrEventNotFound
	}
	r.deleteCalls++
	delete(r.items, id)
	return nil
}

// requireEventReason 断言错误存在且 reason 与预期一致。
func requireEventReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestCreateEvent_DefaultsToDraft(t *testing.T) {
	repo := newFakeEventRepo()
	uc := NewEventUsecase(repo, nil)

	got, err := uc.CreateEvent(context.Background(), &Event{
		SeasonID: uuid.New(),
		Name:     "2027 国舞菁英",
		Level:    EventLevelGradeA,
		Status:   EventStatusRegistering,
	})
	if err != nil {
		t.Fatalf("创建赛事失败: %v", err)
	}
	if got.Status != EventStatusDraft {
		t.Fatalf("新建赛事状态应为 draft，实际=%s", got.Status)
	}
}

func TestCreateEvent_Validation(t *testing.T) {
	uc := NewEventUsecase(newFakeEventRepo(), nil)

	t1 := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		in   *Event
	}{
		{name: "空名称", in: &Event{Level: EventLevelSuper}},
		{name: "非法级别", in: &Event{Name: "x", Level: "unknown"}},
		{name: "负报名费", in: &Event{Name: "x", Level: EventLevelFinal, Fee: -1}},
		{
			name: "时间线倒序",
			in: &Event{
				Name:  "x",
				Level: EventLevelGradeA,
				Timeline: EventTimeline{
					RegStartAt: &t2,
					RegEndAt:   &t1,
				},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := uc.CreateEvent(context.Background(), tc.in)
			requireEventReason(t, err, eventv1.ErrorReason_INVALID_EVENT_PARAMETER.String())
		})
	}
}

func TestCreateEvent_TimelineOrderOK(t *testing.T) {
	uc := NewEventUsecase(newFakeEventRepo(), nil)
	d := func(day int) *time.Time {
		v := time.Date(2027, 1, day, 0, 0, 0, 0, time.UTC)
		return &v
	}
	_, err := uc.CreateEvent(context.Background(), &Event{
		SeasonID: uuid.New(),
		Name:     "2027 国舞菁英",
		Level:    EventLevelSuper,
		Timeline: EventTimeline{
			RegStartAt:      d(1),
			RegEndAt:        d(2),
			LotteryAt:       d(3),
			MaterialCheckAt: d(4),
			StartAt:         d(5),
		},
	})
	if err != nil {
		t.Fatalf("合法时间线应创建成功: %v", err)
	}
}

func TestUpdateEvent_StatusRules(t *testing.T) {
	repo := newFakeEventRepo()
	draftID := uuid.New()
	registeringID := uuid.New()
	repo.items[draftID] = &Event{ID: draftID, Name: "旧", Level: EventLevelGradeA, Status: EventStatusDraft}
	repo.items[registeringID] = &Event{
		ID: registeringID, Name: "旧", Level: EventLevelGradeA, Status: EventStatusRegistering,
	}
	uc := NewEventUsecase(repo, nil)

	// draft 可编辑，且状态不被客户端修改
	got, err := uc.UpdateEvent(context.Background(), &Event{
		ID: draftID, Name: "新", Level: EventLevelGradeA, Status: EventStatusOffline,
	})
	if err != nil {
		t.Fatalf("编辑 draft 赛事失败: %v", err)
	}
	if got.Name != "新" || got.Status != EventStatusDraft {
		t.Fatalf("更新结果异常: name=%s status=%s", got.Name, got.Status)
	}

	// registering 不可编辑
	_, err = uc.UpdateEvent(context.Background(), &Event{
		ID: registeringID, Name: "新", Level: EventLevelGradeA,
	})
	requireEventReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())
}

func TestPublishEvent(t *testing.T) {
	repo := newFakeEventRepo()
	draftID := uuid.New()
	repo.items[draftID] = &Event{
		ID: draftID, SeasonID: uuid.New(), Name: "赛事", Level: EventLevelFinal, Status: EventStatusDraft,
	}
	uc := NewEventUsecase(repo, nil)

	got, err := uc.PublishEvent(context.Background(), draftID)
	if err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if got.Status != EventStatusRegistering {
		t.Fatalf("发布后状态应为 registering，实际=%s", got.Status)
	}

	// 已发布赛事不可重复发布
	_, err = uc.PublishEvent(context.Background(), draftID)
	requireEventReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())
}

func TestOfflineEvent(t *testing.T) {
	repo := newFakeEventRepo()
	registeringID := uuid.New()
	draftID := uuid.New()
	repo.items[registeringID] = &Event{
		ID: registeringID, Name: "赛事", Level: EventLevelSuper, Status: EventStatusRegistering,
	}
	repo.items[draftID] = &Event{
		ID: draftID, Name: "草稿", Level: EventLevelSuper, Status: EventStatusDraft,
	}
	uc := NewEventUsecase(repo, nil)

	got, err := uc.OfflineEvent(context.Background(), registeringID)
	if err != nil {
		t.Fatalf("下架失败: %v", err)
	}
	if got.Status != EventStatusOffline {
		t.Fatalf("下架后状态应为 offline，实际=%s", got.Status)
	}

	// draft 不允许下架
	_, err = uc.OfflineEvent(context.Background(), draftID)
	requireEventReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())
}

func TestDeleteEvent_OnlyDraftOrUnpublished(t *testing.T) {
	repo := newFakeEventRepo()
	draftID := uuid.New()
	registeringID := uuid.New()
	repo.items[draftID] = &Event{ID: draftID, Status: EventStatusDraft}
	repo.items[registeringID] = &Event{ID: registeringID, Status: EventStatusRegistering}
	uc := NewEventUsecase(repo, nil)

	err := uc.DeleteEvent(context.Background(), registeringID)
	requireEventReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())
	if repo.deleteCalls != 0 {
		t.Fatal("删除被拒绝时不应调用仓储")
	}

	if err := uc.DeleteEvent(context.Background(), draftID); err != nil {
		t.Fatalf("删除 draft 赛事失败: %v", err)
	}
	if repo.deleteCalls != 1 {
		t.Fatalf("应调用一次仓储删除，实际=%d", repo.deleteCalls)
	}
}

func TestEventOperation_NotFound(t *testing.T) {
	uc := NewEventUsecase(newFakeEventRepo(), nil)
	_, err := uc.GetEvent(context.Background(), uuid.New())
	requireEventReason(t, err, eventv1.ErrorReason_EVENT_NOT_FOUND.String())
}
