package data

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
)

func strPtr(s string) *string { return &s }

func TestMaterialRepo_FormAndMaterialReplacement(t *testing.T) {
	d := newTestData(t)
	uploadDir := t.TempDir()
	t.Setenv("UWUM_UPLOAD_DIR", uploadDir)
	ctx := context.Background()

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	_, regID := setupPaidRegistrationOrder(t, d, eventID, groupID, "no80001", "20270101093000000801", "42000000801")
	regPO, err := d.db.Registration.Get(ctx, regID)
	if err != nil {
		t.Fatal(err)
	}
	repo := NewMaterialRepo(d)

	// 1. 保存文本资料：upsert 以 registration_id 为主键
	t1 := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	form, err := repo.SaveMaterialText(ctx, regID, &materialbiz.RegistrationForm{
		RegistrationID: regID,
		ProgramName:    strPtr("春闺梦"),
		TeacherName:    strPtr("王老师"),
		WorkIntro:      strPtr("作品说明"),
	}, false, nil, t1)
	if err != nil {
		t.Fatalf("保存文本资料失败: %v", err)
	}
	if form.RegistrationID != regID || form.ProgramName == nil || *form.ProgramName != "春闺梦" {
		t.Fatalf("保存结果异常: %+v", form)
	}
	// 校验数据库主键列名为 registration_id
	rows, err := d.db.QueryContext(ctx, `PRAGMA table_info("registration_forms")`)
	if err != nil {
		t.Fatal(err)
	}
	var pkCols []string
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		if pk == 1 {
			pkCols = append(pkCols, name)
		}
	}
	rows.Close()
	if len(pkCols) != 1 || pkCols[0] != "registration_id" {
		t.Fatalf("registration_forms 主键列应为 registration_id，实际=%v", pkCols)
	}

	// 2. 更新：清空部分可空字段，保留创建时间并刷新更新时间
	t2 := t1.Add(time.Minute)
	form2, err := repo.SaveMaterialText(ctx, regID, &materialbiz.RegistrationForm{
		RegistrationID: regID,
		TeacherName:    strPtr("李老师"),
		SpecialReq:     strPtr("需要道具"),
	}, false, nil, t2)
	if err != nil {
		t.Fatalf("更新文本资料失败: %v", err)
	}
	if form2.ProgramName != nil || form2.WorkIntro != nil {
		t.Fatalf("未提供的字段应清空: %+v", form2)
	}
	if form2.TeacherName == nil || *form2.TeacherName != "李老师" || form2.SpecialReq == nil || *form2.SpecialReq != "需要道具" {
		t.Fatalf("更新字段异常: %+v", form2)
	}
	if !form2.CreatedAt.Equal(form.CreatedAt) {
		t.Fatalf("created_at 应保持不变: before=%v after=%v", form.CreatedAt, form2.CreatedAt)
	}
	if !form2.UpdatedAt.After(form.UpdatedAt) {
		t.Fatalf("updated_at 应刷新: before=%v after=%v", form.UpdatedAt, form2.UpdatedAt)
	}
	// 单行 1:1 约束
	count, err := d.db.RegistrationForm.Query().Count(ctx)
	if err != nil || count != 1 {
		t.Fatalf("registration_forms 应只有 1 行，实际=%d err=%v", count, err)
	}

	// 3. 更新联系电话写入 registrations.contact_phone
	phone := "13900139000"
	if _, err := repo.SaveMaterialText(ctx, regID, form2, true, &phone, t2.Add(time.Second)); err != nil {
		t.Fatalf("更新联系电话失败: %v", err)
	}
	regPO, err = d.db.Registration.Get(ctx, regID)
	if err != nil {
		t.Fatal(err)
	}
	if regPO.ContactPhone == nil || *regPO.ContactPhone != "13900139000" {
		t.Fatalf("报名单联系电话未更新: %v", regPO.ContactPhone)
	}

	// 4. 上传照片：首行 active + 文件落盘 + 选手头像副本更新
	now := time.Now().UTC()
	photoPath1 := "materials/" + eventID.String() + "/no80001/p1.png"
	avatarPath1 := "avatars/no80001/a1.jpg"
	photo1, err := repo.ReplaceMaterial(ctx, &materialbiz.MaterialUpload{
		PlayerID: regPO.PlayerID,
		Material: &materialbiz.RegistrationMaterial{
			RegistrationID: regID,
			Kind:           materialbiz.KindPhoto,
			Path:           photoPath1,
			OriginalName:   "photo1.png",
			SizeBytes:      6,
			MimeType:       "image/png",
			Status:         materialbiz.StatusActive,
			UploadedAt:     now,
		},
		Content:       []byte("photo1"),
		AvatarContent: []byte("avatar1"),
		AvatarPath:    avatarPath1,
	})
	if err != nil {
		t.Fatalf("上传照片失败: %v", err)
	}
	if photo1.ID == uuid.Nil || photo1.Status != materialbiz.StatusActive {
		t.Fatalf("照片记录异常: %+v", photo1)
	}
	if data, err := os.ReadFile(filepath.Join(uploadDir, photoPath1)); err != nil || string(data) != "photo1" {
		t.Fatalf("照片文件未落盘: data=%q err=%v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(uploadDir, avatarPath1)); err != nil || string(data) != "avatar1" {
		t.Fatalf("头像文件未落盘: data=%q err=%v", data, err)
	}
	playerPO, err := d.db.Player.Get(ctx, regPO.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	if playerPO.AvatarPath == nil || *playerPO.AvatarPath != avatarPath1 {
		t.Fatalf("选手 avatar_path 未更新: %v", playerPO.AvatarPath)
	}

	// 5. 替换照片：旧行置 deleted + deleted_at，旧文件清理，仅保留一个 active
	photoPath2 := "materials/" + eventID.String() + "/no80001/p2.png"
	avatarPath2 := "avatars/no80001/a2.jpg"
	now2 := now.Add(time.Second)
	photo2, err := repo.ReplaceMaterial(ctx, &materialbiz.MaterialUpload{
		PlayerID: regPO.PlayerID,
		Material: &materialbiz.RegistrationMaterial{
			RegistrationID: regID,
			Kind:           materialbiz.KindPhoto,
			Path:           photoPath2,
			OriginalName:   "photo2.png",
			SizeBytes:      6,
			MimeType:       "image/png",
			Status:         materialbiz.StatusActive,
			UploadedAt:     now2,
		},
		Content:       []byte("photo2"),
		AvatarContent: []byte("avatar2"),
		AvatarPath:    avatarPath2,
	})
	if err != nil {
		t.Fatalf("替换照片失败: %v", err)
	}
	if photo2.ID == photo1.ID {
		t.Fatal("替换照片应生成新记录")
	}
	bundle, err := repo.GetMaterialBundle(ctx, regID)
	if err != nil {
		t.Fatalf("查询资料组合失败: %v", err)
	}
	if bundle.Photo == nil || bundle.Photo.ID != photo2.ID || bundle.Photo.Path != photoPath2 {
		t.Fatalf("应返回新 active 照片: %+v", bundle.Photo)
	}
	if bundle.Audio != nil {
		t.Fatalf("尚未上传音频不应返回: %+v", bundle.Audio)
	}
	oldPO, err := d.db.RegistrationMaterial.Get(ctx, photo1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if oldPO.Status != materialbiz.StatusDeleted || oldPO.DeletedAt == nil {
		t.Fatalf("旧照片行应置 deleted: %+v", oldPO)
	}
	if _, err := os.Stat(filepath.Join(uploadDir, photoPath1)); !os.IsNotExist(err) {
		t.Fatalf("旧照片文件应被清理: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(uploadDir, avatarPath1)); !os.IsNotExist(err) {
		t.Fatalf("旧头像文件应被清理: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(uploadDir, photoPath2)); err != nil {
		t.Fatalf("新照片文件应存在: %v", err)
	}
	playerPO, _ = d.db.Player.Get(ctx, regPO.PlayerID)
	if playerPO.AvatarPath == nil || *playerPO.AvatarPath != avatarPath2 {
		t.Fatalf("选手 avatar_path 未更新为新头像: %v", playerPO.AvatarPath)
	}

	// 6. 上传音频：独立 kind 不覆盖照片
	audioPath := "materials/" + eventID.String() + "/no80001/a1.mp3"
	audio, err := repo.ReplaceMaterial(ctx, &materialbiz.MaterialUpload{
		PlayerID: regPO.PlayerID,
		Material: &materialbiz.RegistrationMaterial{
			RegistrationID: regID,
			Kind:           materialbiz.KindAudio,
			Path:           audioPath,
			OriginalName:   "dance.mp3",
			SizeBytes:      5,
			MimeType:       "audio/mpeg",
			Status:         materialbiz.StatusActive,
			UploadedAt:     now2,
		},
		Content: []byte("audio"),
	})
	if err != nil {
		t.Fatalf("上传音频失败: %v", err)
	}
	bundle, err = repo.GetMaterialBundle(ctx, regID)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Audio == nil || bundle.Audio.ID != audio.ID || bundle.Photo == nil || bundle.Photo.ID != photo2.ID {
		t.Fatalf("音频上传后资料组合异常: audio=%+v photo=%+v", bundle.Audio, bundle.Photo)
	}
}

func TestMaterialRepo_ContactsAndCandidates(t *testing.T) {
	d := newTestData(t)
	t.Setenv("UWUM_UPLOAD_DIR", t.TempDir())
	ctx := context.Background()

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	deadline := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Microsecond)
	if _, err := d.db.Event.UpdateOneID(eventID).SetMaterialCheckAt(deadline).Save(ctx); err != nil {
		t.Fatal(err)
	}
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	orderNo := "20270101093000000802"
	orderID, regID := setupPaidRegistrationOrder(t, d, eventID, groupID, "no80002", orderNo, "42000000802")
	if orderID == uuid.Nil {
		t.Fatal("订单创建失败")
	}
	repo := NewMaterialRepo(d)

	// 文本资料 + 联系电话 + 照片 + 音频
	now := time.Now().UTC()
	form, err := repo.SaveMaterialText(ctx, regID, &materialbiz.RegistrationForm{
		RegistrationID: regID,
		ProgramName:    strPtr("羽衣霓裳"),
		TeacherName:    strPtr("张老师"),
	}, true, strPtr("13700137000"), now)
	if err != nil {
		t.Fatalf("保存文本资料失败: %v", err)
	}
	regPO, _ := d.db.Registration.Get(ctx, regID)
	photoPath := "materials/" + eventID.String() + "/no80002/p.png"
	photo, err := repo.ReplaceMaterial(ctx, &materialbiz.MaterialUpload{
		PlayerID: regPO.PlayerID,
		Material: &materialbiz.RegistrationMaterial{
			RegistrationID: regID, Kind: materialbiz.KindPhoto, Path: photoPath,
			OriginalName: "p.png", SizeBytes: 1, MimeType: "image/png",
			Status: materialbiz.StatusActive, UploadedAt: now,
		},
		Content: []byte("p"), AvatarContent: []byte("a"), AvatarPath: "avatars/no80002/a.jpg",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 催收记录：按时间倒序返回
	adminID := uuid.New()
	t1 := now.Add(-2 * time.Minute)
	t2 := now.Add(-1 * time.Minute)
	first, err := repo.CreateContact(ctx, &materialbiz.MaterialContact{
		RegistrationID: regID, Note: strPtr("第一次催收"), CreatedByAdminID: &adminID, CreatedAt: t1,
	})
	if err != nil {
		t.Fatalf("创建催收记录失败: %v", err)
	}
	second, err := repo.CreateContact(ctx, &materialbiz.MaterialContact{
		RegistrationID: regID, Note: strPtr("第二次催收"), CreatedByAdminID: &adminID, CreatedAt: t2,
	})
	if err != nil {
		t.Fatal(err)
	}
	contacts, err := repo.ListContacts(ctx, regID)
	if err != nil || len(contacts) != 2 {
		t.Fatalf("催收历史数量异常: len=%d err=%v", len(contacts), err)
	}
	if contacts[0].ID != second.ID || contacts[1].ID != first.ID {
		t.Fatalf("催收历史应按时间倒序: %+v", contacts)
	}

	// 候选列表：聚合赛事/选手/订单/资料/催收
	candidates, err := repo.ListCandidates(ctx, &materialbiz.CandidateFilter{EventID: &eventID})
	if err != nil {
		t.Fatalf("查询候选列表失败: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("候选列表应返回 1 条，实际=%d", len(candidates))
	}
	c := candidates[0]
	if c.RegistrationID != regID || c.EventID != eventID || c.EventName != "测试赛事" {
		t.Fatalf("赛事信息异常: %+v", c)
	}
	if c.GroupID != groupID || c.Level != eventbiz.LevelU11 || c.DanceType != eventbiz.DanceTypeClassical {
		t.Fatalf("组别信息异常: %+v", c)
	}
	if c.PlayerNo != "no80002" || c.PlayerName != "选手no80002" {
		t.Fatalf("选手信息异常: %+v", c)
	}
	if c.ContactPhone == nil || *c.ContactPhone != "13700137000" {
		t.Fatalf("联系电话异常: %v", c.ContactPhone)
	}
	if c.OrderNo == nil || *c.OrderNo != orderNo {
		t.Fatalf("订单号异常: %v", c.OrderNo)
	}
	if c.MaterialDeadline == nil || !c.MaterialDeadline.Equal(deadline) {
		t.Fatalf("资料截止时间异常: %v", c.MaterialDeadline)
	}
	if c.Form == nil || c.Form.ProgramName == nil || *c.Form.ProgramName != "羽衣霓裳" {
		t.Fatalf("文本资料未聚合: %+v", c.Form)
	}
	if c.Photo == nil || c.Photo.ID != photo.ID || c.Audio != nil {
		t.Fatalf("文件资料聚合异常: photo=%+v audio=%+v", c.Photo, c.Audio)
	}
	if c.LatestContactAt == nil || !c.LatestContactAt.Equal(t2) {
		t.Fatalf("最近催收时间异常: %v", c.LatestContactAt)
	}
	_ = form

	// 过滤不匹配应返回空
	otherEvent := uuid.New()
	none, err := repo.ListCandidates(ctx, &materialbiz.CandidateFilter{EventID: &otherEvent})
	if err != nil || len(none) != 0 {
		t.Fatalf("不匹配赛事应返回 0 条: len=%d err=%v", len(none), err)
	}
	none, err = repo.ListCandidates(ctx, &materialbiz.CandidateFilter{EventID: &eventID, Level: "U15"})
	if err != nil || len(none) != 0 {
		t.Fatalf("不匹配组别应返回 0 条: len=%d err=%v", len(none), err)
	}
}
