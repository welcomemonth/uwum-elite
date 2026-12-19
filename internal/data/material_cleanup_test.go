package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
)

func createCleanupMaterial(t *testing.T, d *Data, regID uuid.UUID, kind, path, status string) uuid.UUID {
	t.Helper()
	po, err := d.db.RegistrationMaterial.Create().
		SetRegistrationID(regID).
		SetKind(kind).
		SetPath(path).
		SetOriginalName(path).
		SetSizeBytes(10).
		SetMimeType("application/octet-stream").
		SetStatus(status).
		SetUploadedAt(time.Now().UTC()).
		Save(context.Background())
	if err != nil {
		t.Fatalf("创建资料行失败: %v", err)
	}
	return po.ID
}

func TestMaterialCleanupRepo_ListDueAndMarkCleaned(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewMaterialCleanupRepo(d)
	now := time.Now().UTC()
	old := now.Add(-100 * time.Hour)
	cutoff := now.Add(-72 * time.Hour)

	// 到期赛事：finished + updated_at 超窗 + 未清理
	eDue := newTestEvent(t, d, string(eventbiz.EventStatusFinished))
	if _, err := d.db.Event.UpdateOneID(eDue).SetUpdatedAt(old).Save(ctx); err != nil {
		t.Fatal(err)
	}
	// 未到期赛事：finished 但 updated_at 较新
	eRecent := newTestEvent(t, d, string(eventbiz.EventStatusFinished))
	if _, err := d.db.Event.UpdateOneID(eRecent).SetUpdatedAt(now).Save(ctx); err != nil {
		t.Fatal(err)
	}
	// 状态非 finished：即使很久也不清理
	eOngoing := newTestEvent(t, d, string(eventbiz.EventStatusOngoing))
	if _, err := d.db.Event.UpdateOneID(eOngoing).SetUpdatedAt(old).Save(ctx); err != nil {
		t.Fatal(err)
	}
	// 已清理赛事
	eCleaned := newTestEvent(t, d, string(eventbiz.EventStatusFinished))
	if _, err := d.db.Event.UpdateOneID(eCleaned).SetUpdatedAt(old).SetMaterialsCleanedAt(old.Add(time.Hour)).Save(ctx); err != nil {
		t.Fatal(err)
	}

	list, err := repo.ListDueMaterialCleanupEvents(ctx, cutoff, 10)
	if err != nil {
		t.Fatalf("查询到期清理赛事失败: %v", err)
	}
	if len(list) != 1 || list[0].ID != eDue {
		t.Fatalf("应仅返回到期未清理赛事 %s，实际=%+v", eDue, list)
	}
	limited, err := repo.ListDueMaterialCleanupEvents(ctx, cutoff, 1)
	if err != nil || len(limited) != 1 {
		t.Fatalf("limit 应生效: len=%d err=%v", len(limited), err)
	}

	// 为到期赛事准备报名单、资料文件行与文本资料
	regID := newTestRegistrationRow(t, d, eDue, newTestRegistrationGroup(t, d, eDue, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5), newTestPlayer(t, d, "no70301"))
	if _, err := d.db.RegistrationForm.Create().
		SetID(regID).
		SetProgramName("春闺梦").
		SetTeacherName("王老师").
		Save(ctx); err != nil {
		t.Fatalf("创建文本资料失败: %v", err)
	}
	activePhoto := createCleanupMaterial(t, d, regID, materialbiz.KindPhoto, "materials/"+eDue.String()+"/p/photo.png", materialbiz.StatusActive)
	deletedAudio := createCleanupMaterial(t, d, regID, materialbiz.KindAudio, "materials/"+eDue.String()+"/p/audio.mp3", materialbiz.StatusDeleted)

	cleaned, updated, err := repo.MarkMaterialsCleaned(ctx, eDue, now)
	if err != nil || !updated || cleaned != 2 {
		t.Fatalf("MarkMaterialsCleaned 结果异常: cleaned=%d updated=%v err=%v", cleaned, updated, err)
	}
	gotEvent, err := d.db.Event.Get(ctx, eDue)
	if err != nil || gotEvent.MaterialsCleanedAt == nil {
		t.Fatalf("应写入 events.materials_cleaned_at: %+v err=%v", gotEvent, err)
	}
	rows, err := d.db.RegistrationMaterial.Query().All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[uuid.UUID]*ent.RegistrationMaterial{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	for _, id := range []uuid.UUID{activePhoto, deletedAudio} {
		r := byID[id]
		if r.Status != materialbiz.StatusCleaned || r.CleanedAt == nil {
			t.Fatalf("资料行应置 cleaned/cleaned_at: %+v", r)
		}
	}
	// 文本资料保留
	form, err := d.db.RegistrationForm.Get(ctx, regID)
	if err != nil || form.ProgramName == nil || *form.ProgramName != "春闺梦" || form.TeacherName == nil || *form.TeacherName != "王老师" {
		t.Fatalf("文本资料应保留: %+v err=%v", form, err)
	}
	// 再次清理幂等
	cleaned2, updated2, err := repo.MarkMaterialsCleaned(ctx, eDue, now.Add(time.Minute))
	if err != nil || updated2 || cleaned2 != 0 {
		t.Fatalf("重复清理应幂等: cleaned=%d updated=%v err=%v", cleaned2, updated2, err)
	}
	// 非 finished 赛事不可清理
	if _, updated3, err := repo.MarkMaterialsCleaned(ctx, eOngoing, now); err != nil || updated3 {
		t.Fatalf("非 finished 赛事不应清理: updated=%v err=%v", updated3, err)
	}
	// 不存在的赛事
	if _, _, err := repo.MarkMaterialsCleaned(ctx, uuid.New(), now); err != eventbiz.ErrEventNotFound {
		t.Fatalf("不存在赛事应返回 ErrEventNotFound，实际=%v", err)
	}
}
