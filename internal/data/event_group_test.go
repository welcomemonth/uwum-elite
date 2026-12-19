package data

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/internal/conf"
)

// newTestData 创建基于临时 SQLite 文件的 Data，并自动迁移表结构。
func newTestData(t *testing.T) *Data {
	t.Helper()
	src := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)",
		filepath.Join(t.TempDir(), "test.db"))
	d, cleanup, err := NewData(&conf.Data{
		Database: &conf.Data_Database{
			Driver:      "sqlite",
			Source:      src,
			AutoMigrate: true,
		},
	})
	if err != nil {
		t.Fatalf("创建测试数据库失败: %v", err)
	}
	t.Cleanup(cleanup)
	return d
}

// newTestEvent 在测试库中创建一场赛事并返回其 ID。
func newTestEvent(t *testing.T, d *Data, status string) uuid.UUID {
	t.Helper()
	po, err := d.db.Event.Create().
		SetSeasonID(uuid.New()).
		SetName("测试赛事").
		SetLevel("grade_a").
		SetStatus(status).
		Save(context.Background())
	if err != nil {
		t.Fatalf("创建测试赛事失败: %v", err)
	}
	return po.ID
}

func TestEventGroupRepo_CRUD(t *testing.T) {
	d := newTestData(t)
	repo := NewEventGroupRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusDraft))

	created, err := repo.CreateEventGroup(ctx, &eventbiz.EventGroup{
		EventID:       eventID,
		Level:         eventbiz.LevelU11,
		DanceType:     eventbiz.DanceTypeClassical,
		BirthYearFrom: 2016,
		BirthYearTo:   2018,
		Quota:         40,
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("创建组别失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Taken != 0 || !created.Enabled {
		t.Fatalf("创建结果异常: %+v", created)
	}

	// 唯一约束：同一赛事同组别同舞种不可重复
	_, err = repo.CreateEventGroup(ctx, &eventbiz.EventGroup{
		EventID:       eventID,
		Level:         eventbiz.LevelU11,
		DanceType:     eventbiz.DanceTypeClassical,
		BirthYearFrom: 2016,
		BirthYearTo:   2018,
		Quota:         50,
		Enabled:       true,
	})
	if err != eventbiz.ErrEventGroupAlreadyExists {
		t.Fatalf("重复组别应返回 ErrEventGroupAlreadyExists，实际=%v", err)
	}

	// 不同赛事可配置相同组别
	otherEvent := newTestEvent(t, d, string(eventbiz.EventStatusDraft))
	if _, err := repo.CreateEventGroup(ctx, &eventbiz.EventGroup{
		EventID:       otherEvent,
		Level:         eventbiz.LevelU11,
		DanceType:     eventbiz.DanceTypeClassical,
		BirthYearFrom: 2016,
		BirthYearTo:   2018,
		Quota:         30,
		Enabled:       true,
	}); err != nil {
		t.Fatalf("其他赛事创建同组别失败: %v", err)
	}

	got, err := repo.FindEventGroupByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("查询组别失败: %v", err)
	}
	if got.Level != eventbiz.LevelU11 || got.Quota != 40 {
		t.Fatalf("查询结果异常: %+v", got)
	}

	list, err := repo.ListEventGroupsByEvent(ctx, eventID)
	if err != nil {
		t.Fatalf("列表查询失败: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("列表结果异常: %+v", list)
	}

	updated, err := repo.UpdateEventGroupQuota(ctx, created.ID, 60)
	if err != nil || updated.Quota != 60 {
		t.Fatalf("调整名额失败: group=%+v err=%v", updated, err)
	}
	disabled, err := repo.SetEventGroupEnabled(ctx, created.ID, false)
	if err != nil || disabled.Enabled {
		t.Fatalf("关闭组别失败: group=%+v err=%v", disabled, err)
	}

	if err := repo.DeleteEventGroup(ctx, created.ID); err != nil {
		t.Fatalf("删除组别失败: %v", err)
	}
	if _, err := repo.FindEventGroupByID(ctx, created.ID); err != eventbiz.ErrEventGroupNotFound {
		t.Fatalf("删除后应不存在，实际=%v", err)
	}
	if err := repo.DeleteEventGroup(ctx, created.ID); err != eventbiz.ErrEventGroupNotFound {
		t.Fatalf("重复删除应返回 NotFound，实际=%v", err)
	}
}

func TestEventGroupRepo_SeatAtomic(t *testing.T) {
	d := newTestData(t)
	repo := NewEventGroupRepo(d)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))

	g, err := repo.CreateEventGroup(ctx, &eventbiz.EventGroup{
		EventID:       eventID,
		Level:         eventbiz.LevelU13,
		DanceType:     eventbiz.DanceTypeFolk,
		BirthYearFrom: 2014,
		BirthYearTo:   2015,
		Quota:         5,
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("创建组别失败: %v", err)
	}

	// 并发抢名额，成功次数不得超过 quota，且 taken 最终等于成功次数
	const workers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := repo.ReserveSeat(ctx, g.ID); err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if success != 5 {
		t.Fatalf("并发占名额成功数应为 5，实际=%d", success)
	}
	after, err := repo.FindEventGroupByID(ctx, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Taken != 5 || after.Remaining() != 0 {
		t.Fatalf("占满后 taken/remaining 异常: %d/%d", after.Taken, after.Remaining())
	}
	if _, err := repo.ReserveSeat(ctx, g.ID); err != eventbiz.ErrEventGroupFull {
		t.Fatalf("满员后应返回 ErrEventGroupFull，实际=%v", err)
	}

	// 释放一个名额
	after, err = repo.ReleaseSeat(ctx, g.ID)
	if err != nil || after.Taken != 4 {
		t.Fatalf("释放名额失败: taken=%d err=%v", after.Taken, err)
	}

	// 关闭后不可占名额
	if _, err := repo.SetEventGroupEnabled(ctx, g.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ReserveSeat(ctx, g.ID); err != eventbiz.ErrEventGroupDisabled {
		t.Fatalf("关闭后占名额应返回 ErrEventGroupDisabled，实际=%v", err)
	}
}
