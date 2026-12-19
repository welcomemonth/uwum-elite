package data

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	audioreviewbiz "github.com/welcomemonth/uwum-elite/internal/biz/audioreview"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
)

func TestAudioReviewRepo_SessionAndItemsLifecycle(t *testing.T) {
	d := newTestData(t)
	uploadDir := t.TempDir()
	t.Setenv("UWUM_UPLOAD_DIR", uploadDir)
	ctx := context.Background()
	repo := NewAudioReviewRepo(d)

	token := "audioToken123456"
	created, err := repo.CreateSession(ctx, &audioreviewbiz.AudioReviewSession{
		LinkID:    uuid.New(),
		LinkToken: token,
		Title:     "2027 音频核对批次",
		Source:    audioreviewbiz.SourceUpload,
	})
	if err != nil {
		t.Fatalf("创建音频核对会话失败: %v", err)
	}
	if created.ID == uuid.Nil || created.LinkToken != token || created.LinkStatus != linkbiz.StatusActive {
		t.Fatalf("创建结果异常: %+v", created)
	}

	// 关联 public_links 落库校验
	linkPO, err := d.db.PublicLink.Get(ctx, created.LinkID)
	if err != nil {
		t.Fatalf("关联公共链接未创建: %v", err)
	}
	if linkPO.Kind != linkbiz.KindAudioReview || linkPO.AuthPolicy != linkbiz.AuthPolicyNone ||
		linkPO.Status != linkbiz.StatusActive || linkPO.Token != token {
		t.Fatalf("公共链接字段异常: %+v", linkPO)
	}

	got, err := repo.FindSessionByID(ctx, created.ID)
	if err != nil {
		t.Fatalf("按 ID 查询会话失败: %v", err)
	}
	if got.LinkToken != token || got.LinkStatus != linkbiz.StatusActive || got.ItemCount != 0 {
		t.Fatalf("查询结果异常: %+v", got)
	}
	byToken, err := repo.FindSessionByToken(ctx, token)
	if err != nil || byToken.ID != created.ID {
		t.Fatalf("按 token 查询异常: got=%+v err=%v", byToken, err)
	}
	list, err := repo.ListSessions(ctx)
	if err != nil || len(list) != 1 || list[0].LinkToken != token {
		t.Fatalf("会话列表异常: %+v err=%v", list, err)
	}

	// 上传条目：文件落盘 + 落库
	itemPath1 := "audio-review/" + created.ID.String() + "/audio_one.mp3"
	item1, err := repo.UploadItem(ctx, &audioreviewbiz.AudioReviewItem{
		SessionID:        created.ID,
		GroupName:        strPtr("U11"),
		EntryNo:          strPtr("A1"),
		PlayerName:       strPtr("张三"),
		ProgramName:      strPtr("节目一"),
		OriginalFilename: "U11-A1-张三-节目一.mp3",
		AudioPath:        itemPath1,
		SortOrder:        0,
	}, []byte("mp3-one"))
	if err != nil {
		t.Fatalf("上传条目失败: %v", err)
	}
	if item1.ID == uuid.Nil || item1.CreatedAt.IsZero() {
		t.Fatalf("条目创建结果异常: %+v", item1)
	}
	if data, err := os.ReadFile(filepath.Join(uploadDir, itemPath1)); err != nil || string(data) != "mp3-one" {
		t.Fatalf("条目文件未落盘: data=%q err=%v", data, err)
	}
	// 更新条目：清空 program_name，修改姓名
	item1.ProgramName = nil
	item1.PlayerName = strPtr("李四")
	updatedItem, err := repo.UpdateItem(ctx, item1)
	if err != nil {
		t.Fatalf("更新条目失败: %v", err)
	}
	if updatedItem.ProgramName != nil || updatedItem.PlayerName == nil || *updatedItem.PlayerName != "李四" {
		t.Fatalf("条目更新结果异常: %+v", updatedItem)
	}
	// 会话 item_count 动态统计
	got, err = repo.FindSessionByID(ctx, created.ID)
	if err != nil || got.ItemCount != 1 {
		t.Fatalf("item_count 应为 1: %+v err=%v", got, err)
	}
	if _, err := repo.FindItem(ctx, created.ID, uuid.New()); err != audioreviewbiz.ErrAudioReviewItemNotFound {
		t.Fatalf("不存在条目应返回 ErrAudioReviewItemNotFound，实际=%v", err)
	}

	// 上传第二条并删除第一条（含文件清理）
	itemPath2 := "audio-review/" + created.ID.String() + "/audio_two.mp3"
	item2, err := repo.UploadItem(ctx, &audioreviewbiz.AudioReviewItem{
		SessionID:        created.ID,
		PlayerName:       strPtr("王五"),
		OriginalFilename: "U11-A2-王五-节目二.mp3",
		AudioPath:        itemPath2,
		SortOrder:        1,
	}, []byte("mp3-two"))
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := repo.DeleteItems(ctx, created.ID, []uuid.UUID{item1.ID, uuid.New()})
	if err != nil {
		t.Fatalf("删除条目失败: %v", err)
	}
	if len(deleted) != 1 || deleted[0].ID != item1.ID {
		t.Fatalf("删除返回异常: %+v", deleted)
	}
	if _, err := os.Stat(filepath.Join(uploadDir, itemPath1)); !os.IsNotExist(err) {
		t.Fatalf("删除条目后文件应被清理: %v", err)
	}
	items, err := repo.ListItems(ctx, created.ID)
	if err != nil || len(items) != 1 || items[0].ID != item2.ID {
		t.Fatalf("剩余条目异常: %+v err=%v", items, err)
	}

	// 重新生成 token：旧 token 失效
	renewed, err := repo.UpdateSessionToken(ctx, created.ID, "audioToken654321")
	if err != nil {
		t.Fatalf("更新 token 失败: %v", err)
	}
	if renewed.LinkToken != "audioToken654321" {
		t.Fatalf("新 token 未返回: %+v", renewed)
	}
	if _, err := repo.FindSessionByToken(ctx, token); err != audioreviewbiz.ErrAudioReviewSessionNotFound {
		t.Fatalf("旧 token 应失效: %v", err)
	}
	if _, err := repo.FindSessionByToken(ctx, "audioToken654321"); err != nil {
		t.Fatalf("新 token 应可用: %v", err)
	}

	// token 冲突映射为公共链接冲突错误
	second, err := repo.CreateSession(ctx, &audioreviewbiz.AudioReviewSession{
		LinkID: uuid.New(), LinkToken: "audioToken777777", Title: "批次二", Source: audioreviewbiz.SourceUpload,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.UpdateSessionToken(ctx, second.ID, "audioToken654321"); err != linkbiz.ErrPublicLinkTokenConflict {
		t.Fatalf("重复 token 应返回 ErrPublicLinkTokenConflict，实际=%v", err)
	}

	// 删除会话：级联删除条目、会话、公共链接与目录
	if err := repo.DeleteSession(ctx, created.ID); err != nil {
		t.Fatalf("删除会话失败: %v", err)
	}
	if _, err := repo.FindSessionByID(ctx, created.ID); err != audioreviewbiz.ErrAudioReviewSessionNotFound {
		t.Fatalf("会话应已删除: %v", err)
	}
	if _, err := repo.FindSessionByToken(ctx, "audioToken654321"); err != audioreviewbiz.ErrAudioReviewSessionNotFound {
		t.Fatalf("关联 token 应失效: %v", err)
	}
	if _, err := d.db.PublicLink.Get(ctx, created.LinkID); err == nil {
		t.Fatal("关联 public_links 应已删除")
	}
	if _, err := os.Stat(filepath.Join(uploadDir, "audio-review", created.ID.String())); !os.IsNotExist(err) {
		t.Fatalf("会话音频目录应被删除: %v", err)
	}
	remaining, err := repo.ListItems(ctx, created.ID)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("会话条目应已清理: %+v err=%v", remaining, err)
	}
}

func TestAudioReviewRepo_RegistrationEntries(t *testing.T) {
	d := newTestData(t)
	uploadDir := t.TempDir()
	t.Setenv("UWUM_UPLOAD_DIR", uploadDir)
	ctx := context.Background()
	repo := NewAudioReviewRepo(d)
	materialRepo := NewMaterialRepo(d)

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	_, regID := setupPaidRegistrationOrder(t, d, eventID, groupID, "no90001", "20270101093000000901", "42000000901")
	regPO, err := d.db.Registration.Get(ctx, regID)
	if err != nil {
		t.Fatal(err)
	}

	t1 := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)
	t2 := t1.Add(time.Hour)
	t3 := t2.Add(time.Hour)
	if _, err := materialRepo.SaveMaterialText(ctx, regID, &materialbiz.RegistrationForm{
		RegistrationID: regID, ProgramName: strPtr("春闺梦"),
	}, false, nil, t1); err != nil {
		t.Fatal(err)
	}
	audioPath := "materials/" + eventID.String() + "/no90001/a.mp3"
	if _, err := materialRepo.ReplaceMaterial(ctx, &materialbiz.MaterialUpload{
		PlayerID: regPO.PlayerID,
		Material: &materialbiz.RegistrationMaterial{
			RegistrationID: regID, Kind: materialbiz.KindAudio, Path: audioPath,
			OriginalName: "a.mp3", SizeBytes: 5, MimeType: "audio/mpeg",
			Status: materialbiz.StatusActive, UploadedAt: t2,
		},
		Content: []byte("audio"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := materialRepo.CreateContact(ctx, &materialbiz.MaterialContact{
		RegistrationID: regID, Note: strPtr("催收"), CreatedAt: t3,
	}); err != nil {
		t.Fatal(err)
	}

	entries, err := repo.ListRegistrationEntries(ctx, eventID)
	if err != nil {
		t.Fatalf("查询赛事音频条目失败: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("应返回 1 条有效报名音频，实际=%d", len(entries))
	}
	e := entries[0]
	if e.PlayerName != "选手no90001" {
		t.Fatalf("选手姓名异常: %q", e.PlayerName)
	}
	if e.ProgramName == nil || *e.ProgramName != "春闺梦" {
		t.Fatalf("节目名异常: %v", e.ProgramName)
	}
	if e.AudioPath != audioPath {
		t.Fatalf("音频路径异常: %q", e.AudioPath)
	}
	if !e.UpdatedAt.Equal(t3) {
		t.Fatalf("updated_at 应取最新催收时间 %v，实际=%v", t3, e.UpdatedAt)
	}

	// 有有效报名但未上传音频：不返回
	player2 := newTestPlayer(t, d, "no90002")
	reg2 := newTestRegistrationRow(t, d, eventID, groupID, player2)
	if _, err := d.db.Registration.UpdateOneID(reg2).SetStatus("active").Save(ctx); err != nil {
		t.Fatal(err)
	}
	// 待支付报名即使有 active 音频也不返回
	player3 := newTestPlayer(t, d, "no90003")
	reg3 := newTestRegistrationRow(t, d, eventID, groupID, player3)
	if _, err := materialRepo.ReplaceMaterial(ctx, &materialbiz.MaterialUpload{
		PlayerID: player3,
		Material: &materialbiz.RegistrationMaterial{
			RegistrationID: reg3, Kind: materialbiz.KindAudio,
			Path:         "materials/" + eventID.String() + "/no90003/a.mp3",
			OriginalName: "a.mp3", SizeBytes: 5, MimeType: "audio/mpeg",
			Status: materialbiz.StatusActive, UploadedAt: t2,
		},
		Content: []byte("audio"),
	}); err != nil {
		t.Fatal(err)
	}
	entries, err = repo.ListRegistrationEntries(ctx, eventID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("无音频/非 active 报名不应返回: len=%d err=%v", len(entries), err)
	}
	// 其他赛事无条目
	otherEvent := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	entries, err = repo.ListRegistrationEntries(ctx, otherEvent)
	if err != nil || len(entries) != 0 {
		t.Fatalf("其他赛事应返回 0 条: len=%d err=%v", len(entries), err)
	}
}
