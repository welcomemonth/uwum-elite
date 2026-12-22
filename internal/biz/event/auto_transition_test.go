package event

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

func tp(t time.Time) *time.Time { return &t }

func TestEventFinishedAt(t *testing.T) {
	cst := time.FixedZone("CST", 8*60*60)
	// 仅比赛日期：次日 00:00（+08:00）
	eventDate := time.Date(2027, 1, 1, 0, 0, 0, 0, cst)
	got := EventFinishedAt(&eventDate, nil)
	want := time.Date(2027, 1, 2, 0, 0, 0, 0, cst)
	if got == nil || !got.Equal(want) {
		t.Fatalf("EventFinishedAt = %v, want %v", got, want)
	}
	// 开始比赛时间更晚：取较晚一天的次日 00:00
	startAt := time.Date(2027, 1, 3, 9, 30, 0, 0, cst)
	got = EventFinishedAt(&eventDate, &startAt)
	want = time.Date(2027, 1, 4, 0, 0, 0, 0, cst)
	if got == nil || !got.Equal(want) {
		t.Fatalf("EventFinishedAt(较晚 start_at) = %v, want %v", got, want)
	}
	// 比赛日期更晚
	laterDate := time.Date(2027, 1, 5, 0, 0, 0, 0, cst)
	got = EventFinishedAt(&laterDate, &startAt)
	want = time.Date(2027, 1, 6, 0, 0, 0, 0, cst)
	if got == nil || !got.Equal(want) {
		t.Fatalf("EventFinishedAt(较晚 event_date) = %v, want %v", got, want)
	}
	if EventFinishedAt(nil, nil) != nil {
		t.Fatal("两者均为空应返回 nil")
	}
}

func TestAutoTransitionStatus(t *testing.T) {
	cst := time.FixedZone("CST", 8*60*60)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, cst)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	eventDate := time.Date(2027, 1, 1, 0, 0, 0, 0, cst)

	cases := []struct {
		name string
		e    *Event
		want EventStatus
		chg  bool
	}{
		{name: "报名中未到截止时间不流转", e: &Event{Status: EventStatusRegistering, Timeline: EventTimeline{RegEndAt: &future}}, want: EventStatusRegistering},
		{name: "报名截止时间已到", e: &Event{Status: EventStatusRegistering, Timeline: EventTimeline{RegEndAt: &past}}, want: EventStatusRegClosed, chg: true},
		{name: "报名截止未到开始比赛时间", e: &Event{Status: EventStatusRegClosed, Timeline: EventTimeline{StartAt: &future}}, want: EventStatusRegClosed},
		{name: "开始比赛时间已到", e: &Event{Status: EventStatusRegClosed, Timeline: EventTimeline{StartAt: &past}}, want: EventStatusOngoing, chg: true},
		{name: "比赛中未到结束时间", e: &Event{Status: EventStatusOngoing, EventDate: &eventDate, Timeline: EventTimeline{StartAt: &past}}, want: EventStatusOngoing},
		{name: "比赛日期次日零点后结束", e: &Event{Status: EventStatusOngoing, EventDate: tp(time.Date(2027, 1, 1, 0, 0, 0, 0, cst))}, want: EventStatusFinished, chg: true},
		{name: "进行态已过结束时间直接结束", e: &Event{Status: EventStatusRegistering, EventDate: &eventDate, Timeline: EventTimeline{RegEndAt: &past}}, want: EventStatusFinished, chg: true},
		{name: "草稿不流转", e: &Event{Status: EventStatusDraft, Timeline: EventTimeline{RegEndAt: &past}}, want: EventStatusDraft},
		{name: "已下架不流转", e: &Event{Status: EventStatusOffline, Timeline: EventTimeline{RegEndAt: &past}}, want: EventStatusOffline},
		{name: "已结束不流转", e: &Event{Status: EventStatusFinished, EventDate: &eventDate}, want: EventStatusFinished},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, chg := AutoTransitionStatus(tc.e, now)
			if got != tc.want || chg != tc.chg {
				t.Fatalf("AutoTransitionStatus = (%q,%v), want (%q,%v)", got, chg, tc.want, tc.chg)
			}
		})
	}
}

type fakeAutoTransitionRepo struct {
	events  []*Event
	updated []EventStatus
	failIDs map[uuid.UUID]bool
}

func (r *fakeAutoTransitionRepo) ListEventsForAutoTransition(_ context.Context, _ time.Time, _ int) ([]*Event, error) {
	return r.events, nil
}

func (r *fakeAutoTransitionRepo) TransitionEventStatus(
	_ context.Context,
	eventID uuid.UUID,
	from, to EventStatus,
	_ time.Time,
) (bool, error) {
	if r.failIDs[eventID] {
		return false, context.DeadlineExceeded
	}
	for _, e := range r.events {
		if e.ID == eventID && e.Status == from {
			e.Status = to
			r.updated = append(r.updated, to)
			return true, nil
		}
	}
	return false, nil
}

type transitionAuditRecorder struct {
	entries []audit.Entry
}

func (r *transitionAuditRecorder) Record(_ context.Context, e audit.Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

func TestEventAutoTransitionUsecase_RunAndAudit(t *testing.T) {
	ctx := context.Background()
	cst := time.FixedZone("CST", 8*60*60)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, cst)
	past := now.Add(-time.Hour)
	id := uuid.New()
	repo := &fakeAutoTransitionRepo{
		events: []*Event{
			{ID: id, Name: "截止赛事", Status: EventStatusRegistering, Timeline: EventTimeline{RegEndAt: &past}},
			{ID: uuid.New(), Name: "未截止赛事", Status: EventStatusRegistering, Timeline: EventTimeline{RegEndAt: tp(now.Add(time.Hour))}},
		},
	}
	recorder := &transitionAuditRecorder{}
	uc := NewEventAutoTransitionUsecase(repo, recorder)

	res, err := uc.RunEventAutoTransition(ctx, now, 10)
	if err != nil {
		t.Fatalf("执行失败: %v", err)
	}
	if res.Checked != 2 || res.Transitioned != 1 || res.Failed != 0 {
		t.Fatalf("统计异常: %+v", res)
	}
	if repo.events[0].Status != EventStatusRegClosed {
		t.Fatalf("赛事状态应更新为 reg_closed: %s", repo.events[0].Status)
	}
	if len(recorder.entries) != 1 {
		t.Fatalf("应写 1 条审计: %+v", recorder.entries)
	}
	e := recorder.entries[0]
	if e.Action != audit.ActionEventAutoTransition || e.AdminID != nil || e.TargetType != "event" || e.TargetID != id.String() {
		t.Fatalf("审计条目异常: %+v", e)
	}

	// 再次执行：状态已流转，未截止赛事仍不变，幂等。
	res2, err := uc.RunEventAutoTransition(ctx, now, 10)
	if err != nil || res2.Transitioned != 0 || len(recorder.entries) != 1 {
		t.Fatalf("重复执行应幂等: res=%+v err=%v audit=%d", res2, err, len(recorder.entries))
	}
}
