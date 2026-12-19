package data

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	materialv1 "github.com/welcomemonth/uwum-elite/api/material/v1"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registrationform"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registrationmaterial"
)

// makeTestPNG 生成一张合法 PNG 图片字节。
func makeTestPNG(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("生成测试 PNG 失败: %v", err)
	}
	return buf.Bytes()
}

// makeTestMP3 生成指定帧数的合法 MPEG1 Layer III 帧数据。
func makeTestMP3(frames int) []byte {
	frame := make([]byte, 417)
	frame[0], frame[1], frame[2], frame[3] = 0xFF, 0xFB, 0x90, 0x00
	out := make([]byte, 0, len(frame)*frames)
	for i := 0; i < frames; i++ {
		out = append(out, frame...)
	}
	return out
}

// newOwnedMaterialTestEnv 在临时 SQLite 中创建赛事/组别/选手/用户/报名单。
func newOwnedMaterialTestEnv(t *testing.T, d *Data, deadline time.Time, regStatus string, suffix string) (eventID, regID, userID uuid.UUID, playerNo string) {
	t.Helper()
	ctx := context.Background()
	eventID = newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	if _, err := d.db.Event.UpdateOneID(eventID).SetMaterialCheckAt(deadline).Save(ctx); err != nil {
		t.Fatalf("设置资料截止时间失败: %v", err)
	}
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	playerNo = "mp" + suffix
	playerID := newTestPlayer(t, d, playerNo)
	userPO, err := d.db.User.Create().SetNickname("小程序用户" + suffix).Save(ctx)
	if err != nil {
		t.Fatalf("创建测试用户失败: %v", err)
	}
	userID = userPO.ID
	phone := "13900001111"
	regPO, err := d.db.Registration.Create().
		SetEventID(eventID).
		SetGroupID(groupID).
		SetPlayerID(playerID).
		SetUserID(userID).
		SetLevel(eventbiz.LevelU11).
		SetDanceType(eventbiz.DanceTypeClassical).
		SetNillableContactPhone(&phone).
		SetStatus(regStatus).
		SetSource(regbiz.SourceMiniapp).
		SetSubmittedAt(time.Now().UTC()).
		Save(ctx)
	if err != nil {
		t.Fatalf("创建测试报名单失败: %v", err)
	}
	return eventID, regPO.ID, userID, playerNo
}

func TestMaterialRepo_MiniappOwnedFormUpsertAndUploadReplace(t *testing.T) {
	d := newTestData(t)
	uploadDir := t.TempDir()
	t.Setenv("UWUM_UPLOAD_DIR", uploadDir)
	ctx := context.Background()
	deadline := time.Now().UTC().Add(24 * time.Hour)
	eventID, regID, userID, playerNo := newOwnedMaterialTestEnv(t, d, deadline, string(regbiz.StatusActive), "01")

	repo := NewMaterialRepo(d)
	uc := materialbiz.NewMaterialUsecase(repo, NewRegistrationRepo(d), NewEventRepo(d), NewPlayerRepo(d), nil, nil)

	// 1. registration_forms upsert：首次写入与二次更新同一行，主键为 registration_id
	program := "春闺梦"
	teacher := "王老师"
	snap, err := uc.UpdateMyMaterialText(ctx, regID, userID, &materialbiz.TextUpdate{
		ProgramName: &program,
		TeacherName: &teacher,
	})
	if err != nil {
		t.Fatalf("本人更新文本资料失败: %v", err)
	}
	if snap.ProgramName == nil || *snap.ProgramName != "春闺梦" || snap.Status.Completed != 3 {
		t.Fatalf("首次更新快照异常: %+v", snap)
	}
	form1, err := d.db.RegistrationForm.Query().Where(registrationform.IDEQ(regID)).Only(ctx)
	if err != nil {
		t.Fatalf("查询 registration_forms 失败: %v", err)
	}
	createdAt := form1.CreatedAt

	empty := ""
	address := "上海市徐汇区"
	snap, err = uc.UpdateMyMaterialText(ctx, regID, userID, &materialbiz.TextUpdate{
		ProgramName:    &empty,
		ExpressAddress: &address,
	})
	if err != nil {
		t.Fatalf("二次更新文本资料失败: %v", err)
	}
	if snap.ProgramName != nil || snap.TeacherName == nil || *snap.TeacherName != "王老师" {
		t.Fatalf("局部更新/清空异常: %+v", snap)
	}
	count, err := d.db.RegistrationForm.Query().Where(registrationform.IDEQ(regID)).Count(ctx)
	if err != nil || count != 1 {
		t.Fatalf("registration_forms 应 upsert 为 1 行: count=%d err=%v", count, err)
	}
	form2, err := d.db.RegistrationForm.Query().Where(registrationform.IDEQ(regID)).Only(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if form2.ProgramName != nil || form2.ExpressAddress == nil || *form2.ExpressAddress != "上海市徐汇区" {
		t.Fatalf("upsert 字段异常: %+v", form2)
	}
	if !form2.CreatedAt.Equal(createdAt) {
		t.Fatalf("created_at 应保持不变: before=%v after=%v", createdAt, form2.CreatedAt)
	}
	if !form2.UpdatedAt.After(form1.UpdatedAt) {
		t.Fatalf("updated_at 应刷新: before=%v after=%v", form1.UpdatedAt, form2.UpdatedAt)
	}

	// 2. 上传照片：uploaded_by_user_id 落库、active 记录、头像副本与文件落盘
	photo1 := makeTestPNG(t, 64, 48, color.RGBA{R: 200, G: 30, B: 30, A: 255})
	snap, err = uc.UploadMyMaterial(ctx, regID, userID, materialbiz.KindPhoto, "id1.png", photo1)
	if err != nil {
		t.Fatalf("本人上传照片失败: %v", err)
	}
	if snap.Photo == nil || snap.Photo.UploadedByUserID == nil || *snap.Photo.UploadedByUserID != userID {
		t.Fatalf("照片应记录 uploaded_by_user_id: %+v", snap.Photo)
	}
	if snap.Photo.UploadedByAdminID != nil || snap.Photo.Status != materialbiz.StatusActive {
		t.Fatalf("照片状态/来源异常: %+v", snap.Photo)
	}
	photo1Path := snap.Photo.Path
	if _, err := os.Stat(filepath.Join(uploadDir, photo1Path)); err != nil {
		t.Fatalf("照片文件未落盘: %v", err)
	}
	if !bytes.HasPrefix([]byte(photo1Path), []byte("materials/"+eventID.String()+"/"+playerNo+"/")) {
		t.Fatalf("照片路径不符合约定: %s", photo1Path)
	}
	regPO, err := d.db.Registration.Get(ctx, regID)
	if err != nil {
		t.Fatal(err)
	}
	playerPO, err := d.db.Player.Get(ctx, regPO.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	if playerPO.AvatarPath == nil || *playerPO.AvatarPath == "" {
		t.Fatal("照片上传后应更新选手 avatar_path")
	}
	if _, err := os.Stat(filepath.Join(uploadDir, *playerPO.AvatarPath)); err != nil {
		t.Fatalf("头像副本未落盘: %v", err)
	}

	// 3. 替换照片：旧行置 deleted + deleted_at，新行 active，旧文件清理
	photo2 := makeTestPNG(t, 80, 60, color.RGBA{R: 30, G: 30, B: 200, A: 255})
	snap, err = uc.UploadMyMaterial(ctx, regID, userID, materialbiz.KindPhoto, "id2.png", photo2)
	if err != nil {
		t.Fatalf("本人替换照片失败: %v", err)
	}
	photo2Path := snap.Photo.Path
	if photo2Path == photo1Path {
		t.Fatal("替换照片应生成新路径")
	}
	photoRows, err := d.db.RegistrationMaterial.Query().
		Where(registrationmaterial.RegistrationIDEQ(regID), registrationmaterial.KindEQ(materialbiz.KindPhoto)).
		Order(registrationmaterial.ByUploadedAt()).
		All(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(photoRows) != 2 {
		t.Fatalf("照片记录应为 2 行（1 deleted + 1 active），实际=%d", len(photoRows))
	}
	if photoRows[0].Status != materialbiz.StatusDeleted || photoRows[0].DeletedAt == nil {
		t.Fatalf("旧照片行应置 deleted: %+v", photoRows[0])
	}
	if photoRows[1].Status != materialbiz.StatusActive || photoRows[1].UploadedByUserID == nil || *photoRows[1].UploadedByUserID != userID {
		t.Fatalf("新照片行异常: %+v", photoRows[1])
	}
	if photoRows[1].UploadedByAdminID != nil {
		t.Fatalf("小程序上传不应记录后台管理员: %+v", photoRows[1].UploadedByAdminID)
	}
	if _, err := os.Stat(filepath.Join(uploadDir, photo1Path)); !os.IsNotExist(err) {
		t.Fatalf("旧照片文件应被清理: %v", err)
	}
	if _, err := os.Stat(filepath.Join(uploadDir, photo2Path)); err != nil {
		t.Fatalf("新照片文件应存在: %v", err)
	}

	// 4. 上传音频：独立 kind active，不覆盖照片，记录 uploaded_by_user_id
	snap, err = uc.UploadMyMaterial(ctx, regID, userID, materialbiz.KindAudio, "dance.mp3", makeTestMP3(2))
	if err != nil {
		t.Fatalf("本人上传音频失败: %v", err)
	}
	if snap.Audio == nil || snap.Audio.UploadedByUserID == nil || *snap.Audio.UploadedByUserID != userID {
		t.Fatalf("音频应记录 uploaded_by_user_id: %+v", snap.Audio)
	}
	if snap.Photo == nil || snap.Photo.Path != photo2Path {
		t.Fatalf("音频上传不应影响照片: %+v", snap.Photo)
	}
	if snap.Status.Completed != 5 {
		t.Fatalf("完成度应为 5（电话+教师+地址+照片+音频），实际=%+v", snap.Status)
	}
	activeCount, err := d.db.RegistrationMaterial.Query().
		Where(
			registrationmaterial.RegistrationIDEQ(regID),
			registrationmaterial.StatusEQ(materialbiz.StatusActive),
		).
		Count(ctx)
	if err != nil || activeCount != 2 {
		t.Fatalf("有效资料应为 2 条（照片+音频）: count=%d err=%v", activeCount, err)
	}
}

func TestMaterialUsecase_MiniappDeadlineAndStatusConstraints(t *testing.T) {
	ctx := context.Background()

	// 1. 截止后：文本/上传均拒绝且不落库
	d1 := newTestData(t)
	t.Setenv("UWUM_UPLOAD_DIR", t.TempDir())
	_, regExpired, userExpired, _ := newOwnedMaterialTestEnv(t, d1, time.Now().UTC().Add(-time.Hour), string(regbiz.StatusActive), "02")
	ucExpired := materialbiz.NewMaterialUsecase(NewMaterialRepo(d1), NewRegistrationRepo(d1), NewEventRepo(d1), NewPlayerRepo(d1), nil, nil)
	program := "节目"
	_, err := ucExpired.UpdateMyMaterialText(ctx, regExpired, userExpired, &materialbiz.TextUpdate{ProgramName: &program})
	if errors.Reason(err) != materialv1.ErrorReason_MATERIAL_DEADLINE_PASSED.String() {
		t.Fatalf("截止后更新文本应返回 MATERIAL_DEADLINE_PASSED，实际=%v", err)
	}
	_, err = ucExpired.UploadMyMaterial(ctx, regExpired, userExpired, materialbiz.KindPhoto, "id.png", makeTestPNG(t, 10, 10, color.RGBA{R: 1, A: 255}))
	if errors.Reason(err) != materialv1.ErrorReason_MATERIAL_DEADLINE_PASSED.String() {
		t.Fatalf("截止后上传应返回 MATERIAL_DEADLINE_PASSED，实际=%v", err)
	}
	if n, _ := d1.db.RegistrationForm.Query().Count(ctx); n != 0 {
		t.Fatalf("截止后不应写入 registration_forms，实际=%d", n)
	}
	if n, _ := d1.db.RegistrationMaterial.Query().Count(ctx); n != 0 {
		t.Fatalf("截止后不应写入 registration_materials，实际=%d", n)
	}

	// 2. 非有效状态（已退款/已取消对应的 canceled/withdrawn）：拒绝且不落库
	d2 := newTestData(t)
	t.Setenv("UWUM_UPLOAD_DIR", t.TempDir())
	_, regCanceled, userCanceled, _ := newOwnedMaterialTestEnv(t, d2, time.Now().UTC().Add(time.Hour), string(regbiz.StatusCanceled), "03")
	ucCanceled := materialbiz.NewMaterialUsecase(NewMaterialRepo(d2), NewRegistrationRepo(d2), NewEventRepo(d2), NewPlayerRepo(d2), nil, nil)
	_, err = ucCanceled.UpdateMyMaterialText(ctx, regCanceled, userCanceled, &materialbiz.TextUpdate{ProgramName: &program})
	if errors.Reason(err) != materialv1.ErrorReason_INVALID_MATERIAL_STATUS.String() {
		t.Fatalf("非有效状态更新文本应返回 INVALID_MATERIAL_STATUS，实际=%v", err)
	}
	_, err = ucCanceled.UploadMyMaterial(ctx, regCanceled, userCanceled, materialbiz.KindAudio, "a.mp3", makeTestMP3(1))
	if errors.Reason(err) != materialv1.ErrorReason_INVALID_MATERIAL_STATUS.String() {
		t.Fatalf("非有效状态上传应返回 INVALID_MATERIAL_STATUS，实际=%v", err)
	}
	if n, _ := d2.db.RegistrationMaterial.Query().Count(ctx); n != 0 {
		t.Fatalf("非有效状态不应写入 registration_materials，实际=%d", n)
	}

	// 3. 非本人越权：不改动他人数据
	d3 := newTestData(t)
	t.Setenv("UWUM_UPLOAD_DIR", t.TempDir())
	_, regOwned, _, _ := newOwnedMaterialTestEnv(t, d3, time.Now().UTC().Add(time.Hour), string(regbiz.StatusActive), "04")
	ucOwned := materialbiz.NewMaterialUsecase(NewMaterialRepo(d3), NewRegistrationRepo(d3), NewEventRepo(d3), NewPlayerRepo(d3), nil, nil)
	otherUser := uuid.New()
	_, err = ucOwned.UpdateMyMaterialText(ctx, regOwned, otherUser, &materialbiz.TextUpdate{ProgramName: &program})
	if errors.Reason(err) != errors.Reason(regbiz.ErrRegistrationNotFound) {
		t.Fatalf("非本人更新应返回报名不存在，实际=%v", err)
	}
	_, err = ucOwned.UploadMyMaterial(ctx, regOwned, otherUser, materialbiz.KindPhoto, "id.png", makeTestPNG(t, 10, 10, color.RGBA{R: 1, A: 255}))
	if errors.Reason(err) != errors.Reason(regbiz.ErrRegistrationNotFound) {
		t.Fatalf("非本人上传应返回报名不存在，实际=%v", err)
	}
	if n, _ := d3.db.RegistrationForm.Query().Count(ctx); n != 0 {
		t.Fatalf("越权不应写入 registration_forms，实际=%d", n)
	}
}
