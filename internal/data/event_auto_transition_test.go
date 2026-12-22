package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
)

func TestEventAutoTransitionRepo_ListAndTransition(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewEventAutoTransitionRepo(d)

	now := time.Now().UTC()
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	registering := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	regClosed := newTestEvent(t, d, string(eventbiz.EventStatusRegClosed))
	ongoing := newTestEvent(t, d, string(eventbiz.EventStatusOngoing))
	if _, err := d.db.Event.UpdateOneID(registering).SetRegEndAt(past).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.Event.UpdateOneID(regClosed).SetStartAt(past).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.Event.UpdateOneID(ongoing).SetStartAt(past).Save(ctx); err != nil {
		t.Fatal(err)
	}
	// 未到期赛事与终止态赛事都不应被查出。
	notDue := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	if _, err := d.db.Event.UpdateOneID(notDue).SetRegEndAt(future).Save(ctx); err != nil {
		t.Fatal(err)
	}
	newTestEvent(t, d, string(eventbiz.EventStatusDraft))
	newTestEvent(t, d, string(eventbiz.EventStatusOffline))
	finished := newTestEvent(t, d, string(eventbiz.EventStatusFinished))

	list, err := repo.ListEventsForAutoTransition(ctx, now, 10)
	if err != nil {
		t.Fatalf("查询待流转赛事失败: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("应仅返回 3 个到期赛事，实际 %d", len(list))
	}
	gotIDs := map[uuid.UUID]bool{}
	for _, e := range list {
		gotIDs[e.ID] = true
	}
	for _, id := range []uuid.UUID{registering, regClosed, ongoing} {
		if !gotIDs[id] {
			t.Fatalf("缺少到期赛事 %s", id)
		}
	}
	if gotIDs[finished] || gotIDs[notDue] {
		t.Fatal("finished 与未到期赛事不应参与自动流转")
	}
	if limited, err := repo.ListEventsForAutoTransition(ctx, now, 1); err != nil || len(limited) != 1 {
		t.Fatalf("limit 应生效: len=%d err=%v", len(limited), err)
	}

	ok, err := repo.TransitionEventStatus(ctx, registering, eventbiz.EventStatusRegistering, eventbiz.EventStatusRegClosed, now)
	if err != nil || !ok {
		t.Fatalf("状态流转失败: ok=%v err=%v", ok, err)
	}
	po, err := d.db.Event.Get(ctx, registering)
	if err != nil {
		t.Fatal(err)
	}
	if po.Status != string(eventbiz.EventStatusRegClosed) {
		t.Fatalf("落库状态应为 reg_closed，实际 %s", po.Status)
	}
	// 条件不匹配（from 已过期）时幂等返回 false。
	ok, err = repo.TransitionEventStatus(ctx, registering, eventbiz.EventStatusRegistering, eventbiz.EventStatusRegClosed, now)
	if err != nil || ok {
		t.Fatalf("from 不匹配应返回 false: ok=%v err=%v", ok, err)
	}
}
