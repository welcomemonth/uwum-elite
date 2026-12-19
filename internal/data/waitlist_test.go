package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
)

func baseWaitlist(eventID, groupID uuid.UUID, playerID *uuid.UUID, name, phone string) *waitbiz.Waitlist {
	return &waitbiz.Waitlist{
		EventID:   eventID,
		GroupID:   groupID,
		PlayerID:  playerID,
		DanceType: eventbiz.DanceTypeClassical,
		Name:      name,
		Phone:     phone,
		Status:    waitbiz.StatusWaiting,
	}
}

func TestWaitlistRepo_CreateQueueOrderAndDuplicate(t *testing.T) {
	d := newTestData(t)
	repo := NewWaitlistRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 1)
	p1 := newTestPlayer(t, d, "no30001")
	p2 := newTestPlayer(t, d, "no30002")

	w1, err := repo.CreateWaitlist(ctx, baseWaitlist(eventID, groupID, &p1, "张三", "13800000001"))
	if err != nil {
		t.Fatalf("创建候补失败: %v", err)
	}
	if w1.PositionNo != 1 {
		t.Fatalf("首个候补序号应为 1，实际=%d", w1.PositionNo)
	}
	w2, err := repo.CreateWaitlist(ctx, baseWaitlist(eventID, groupID, &p2, "李四", "13800000002"))
	if err != nil || w2.PositionNo != 2 {
		t.Fatalf("第二个候补序号应为 2: w=%+v err=%v", w2, err)
	}
	w3, err := repo.CreateWaitlist(ctx, baseWaitlist(eventID, groupID, nil, "无证件", "13800000003"))
	if err != nil || w3.PositionNo != 3 {
		t.Fatalf("无选手候补应可创建: w=%+v err=%v", w3, err)
	}

	// 同一选手等待中重复：部分唯一约束（仅 waiting 且 player_id 非空）
	_, err = repo.CreateWaitlist(ctx, baseWaitlist(eventID, groupID, &p1, "张三", "13800000001"))
	if err != waitbiz.ErrWaitlistAlreadyExists {
		t.Fatalf("重复等待候补应返回 ErrWaitlistAlreadyExists，实际=%v", err)
	}

	// 移出 w2 后，序号继续递增（按 waiting/notified 最大序号 + 1）
	now := time.Now().UTC()
	w2.Status = waitbiz.StatusRemoved
	w2.HandledAt = &now
	if _, err := repo.UpdateWaitlist(ctx, w2); err != nil {
		t.Fatalf("移出候补失败: %v", err)
	}
	w4, err := repo.CreateWaitlist(ctx, baseWaitlist(eventID, groupID, &p2, "李四", "13800000002"))
	if err != nil {
		t.Fatalf("重新排队失败: %v", err)
	}
	if w4.PositionNo != 4 {
		t.Fatalf("重新排队序号应为 4，实际=%d", w4.PositionNo)
	}

	// w1 置为 notified 后，同选手可再建 waiting（部分唯一仅约束 waiting）
	w1.Status = waitbiz.StatusNotified
	w1.NotifiedAt = &now
	if _, err := repo.UpdateWaitlist(ctx, w1); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateWaitlist(ctx, baseWaitlist(eventID, groupID, &p1, "张三", "13800000001")); err != nil {
		t.Fatalf("notified 后同选手新建等待候补应允许: %v", err)
	}
}

func TestWaitlistRepo_UpdateFieldsPersist(t *testing.T) {
	d := newTestData(t)
	repo := NewWaitlistRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU13, eventbiz.DanceTypeFolk, 1)
	p1 := newTestPlayer(t, d, "no30010")

	w, err := repo.CreateWaitlist(ctx, baseWaitlist(eventID, groupID, &p1, "张三", "13800000001"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	regID := uuid.New()
	w.Status = waitbiz.StatusConverted
	w.ConvertedRegistrationID = &regID
	w.NotifiedAt = &now
	w.HandledAt = &now
	updated, err := repo.UpdateWaitlist(ctx, w)
	if err != nil {
		t.Fatalf("更新候补失败: %v", err)
	}
	if updated.Status != waitbiz.StatusConverted || updated.ConvertedRegistrationID == nil ||
		*updated.ConvertedRegistrationID != regID || updated.NotifiedAt == nil || updated.HandledAt == nil {
		t.Fatalf("更新字段未持久化: %+v", updated)
	}
	got, err := repo.FindByID(ctx, w.ID)
	if err != nil || got.Status != waitbiz.StatusConverted {
		t.Fatalf("重新读取异常: got=%+v err=%v", got, err)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); err != waitbiz.ErrWaitlistNotFound {
		t.Fatalf("不存在应返回 ErrWaitlistNotFound，实际=%v", err)
	}
}

func TestWaitlistRepo_ListPagination(t *testing.T) {
	d := newTestData(t)
	repo := NewWaitlistRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU15, eventbiz.DanceTypeClassical, 1)
	for i, no := range []string{"no40001", "no40002", "no40003"} {
		p := newTestPlayer(t, d, no)
		if _, err := repo.CreateWaitlist(ctx, baseWaitlist(eventID, groupID, &p, "候补"+no, "1380000000"+string(rune('1'+i)))); err != nil {
			t.Fatal(err)
		}
	}
	list, err := repo.ListWaitlists(ctx, biz.ListLimit(2))
	if err != nil || len(list) != 2 {
		t.Fatalf("分页异常: len=%d err=%v", len(list), err)
	}
	all, err := repo.ListWaitlists(ctx, biz.ListLimit(10))
	if err != nil || len(all) != 3 {
		t.Fatalf("列表异常: len=%d err=%v", len(all), err)
	}
}
