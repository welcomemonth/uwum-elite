package material

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	materialv1 "github.com/welcomemonth/uwum-elite/api/material/v1"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

// newOwnedMaterialTestEnv 构造一个绑定到指定用户的资料测试环境。
func newOwnedMaterialTestEnv(t *testing.T, status regbiz.RegistrationStatus, deadline *time.Time) (*materialTestEnv, uuid.UUID) {
	t.Helper()
	env := newMaterialTestEnv(t, status, deadline)
	userID := uuid.New()
	env.regs.items[env.regID].UserID = &userID
	return env, userID
}

// TestMiniappMaterial_OwnershipIsolation 校验小程序本人读写隔离：
// 非本人 / 人工报名（user_id 为空）/ 不存在的报名均按不存在处理，不泄露存在性。
func TestMiniappMaterial_OwnershipIsolation(t *testing.T) {
	env, ownerID := newOwnedMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()
	otherID := uuid.New()

	// 本人可读
	snap, err := env.uc.GetMyMaterialSnapshot(ctx, env.regID, ownerID)
	if err != nil {
		t.Fatalf("本人读取资料快照失败: %v", err)
	}
	if snap.RegistrationID != env.regID || snap.Status.Total != 8 {
		t.Fatalf("快照内容异常: %+v", snap)
	}

	// 非本人只读/写全部按不存在处理
	if _, err := env.uc.GetMyMaterialSnapshot(ctx, env.regID, otherID); err == nil ||
		errors.Reason(err) != errors.Reason(regbiz.ErrRegistrationNotFound) {
		t.Fatalf("非本人读取应返回报名不存在，实际=%v", err)
	}
	if _, err := env.uc.UpdateMyMaterialText(ctx, env.regID, otherID, &TextUpdate{ProgramName: strPtr("越权节目")}); err == nil ||
		errors.Reason(err) != errors.Reason(regbiz.ErrRegistrationNotFound) {
		t.Fatalf("非本人更新应返回报名不存在，实际=%v", err)
	}
	if _, err := env.uc.UploadMyMaterial(ctx, env.regID, otherID, KindPhoto, "a.png", testPNG(t, 10, 10)); err == nil ||
		errors.Reason(err) != errors.Reason(regbiz.ErrRegistrationNotFound) {
		t.Fatalf("非本人上传应返回报名不存在，实际=%v", err)
	}
	if env.repo.saveCalls != 0 || env.repo.replaceCalls != 0 {
		t.Fatalf("越权请求不应写库: save=%d replace=%d", env.repo.saveCalls, env.repo.replaceCalls)
	}

	// 人工报名 user_id 为空，任何用户都不视为本人
	env.regs.items[env.regID].UserID = nil
	if _, err := env.uc.GetMyMaterialSnapshot(ctx, env.regID, ownerID); errors.Reason(err) != errors.Reason(regbiz.ErrRegistrationNotFound) {
		t.Fatalf("无归属报名应返回不存在，实际=%v", err)
	}

	// 不存在的报名
	if _, err := env.uc.UpdateMyMaterialText(ctx, uuid.New(), ownerID, &TextUpdate{ProgramName: strPtr("x")}); errors.Reason(err) != errors.Reason(regbiz.ErrRegistrationNotFound) {
		t.Fatalf("不存在报名应返回不存在，实际=%v", err)
	}

	// 本人上传非法类型
	if _, err := env.uc.UploadMyMaterial(ctx, env.regID, ownerID, "video", "a.mp4", []byte("x")); errors.Reason(err) != materialv1.ErrorReason_INVALID_MATERIAL_KIND.String() {
		t.Fatalf("非法资料类型应返回 INVALID_MATERIAL_KIND，实际=%v", err)
	}
}

// TestMiniappMaterial_StatusAndDeadline 校验仅 active 报名可修改、截止后只读拒绝，
// 且归属校验优先于状态/截止校验（不泄露他人报名状态）。
func TestMiniappMaterial_StatusAndDeadline(t *testing.T) {
	ctx := context.Background()

	for _, status := range []regbiz.RegistrationStatus{
		regbiz.StatusPendingPayment, regbiz.StatusCanceled, regbiz.StatusWithdrawn,
	} {
		env, userID := newOwnedMaterialTestEnv(t, status, nil)
		_, err := env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{ProgramName: strPtr("节目")})
		requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_STATUS.String())
		_, err = env.uc.UploadMyMaterial(ctx, env.regID, userID, KindPhoto, "a.png", testPNG(t, 10, 10))
		requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_STATUS.String())
		if env.repo.saveCalls != 0 || env.repo.replaceCalls != 0 {
			t.Fatalf("状态 %s 不应写入资料", status)
		}
		// 非有效状态仍允许只读查询（只读标记由截止时间决定）
		if _, err := env.uc.GetMyMaterialSnapshot(ctx, env.regID, userID); err != nil {
			t.Fatalf("状态 %s 读取快照应允许: %v", status, err)
		}
	}

	// 已过截止时间：读写允许读取但修改/上传拒绝
	past := time.Now().Add(-time.Minute).UTC()
	env, userID := newOwnedMaterialTestEnv(t, regbiz.StatusActive, &past)
	_, err := env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{ProgramName: strPtr("节目")})
	requireMaterialReason(t, err, materialv1.ErrorReason_MATERIAL_DEADLINE_PASSED.String())
	_, err = env.uc.UploadMyMaterial(ctx, env.regID, userID, KindPhoto, "a.png", testPNG(t, 10, 10))
	requireMaterialReason(t, err, materialv1.ErrorReason_MATERIAL_DEADLINE_PASSED.String())
	if env.repo.saveCalls != 0 || env.repo.replaceCalls != 0 {
		t.Fatal("截止后不应写入资料")
	}
	snap, err := env.uc.GetMyMaterialSnapshot(ctx, env.regID, userID)
	if err != nil {
		t.Fatalf("截止后读取快照应允许: %v", err)
	}
	if !snap.Readonly {
		t.Fatal("截止后快照应标记只读")
	}

	// 非本人访问已截止报名仍返回不存在，而不是截止错误
	_, err = env.uc.UpdateMyMaterialText(ctx, env.regID, uuid.New(), &TextUpdate{ProgramName: strPtr("节目")})
	requireMaterialReason(t, err, errors.Reason(regbiz.ErrRegistrationNotFound))
	_, err = env.uc.UploadMyMaterial(ctx, env.regID, uuid.New(), KindPhoto, "a.png", testPNG(t, 10, 10))
	requireMaterialReason(t, err, errors.Reason(regbiz.ErrRegistrationNotFound))
}

// TestMiniappMaterial_TextUpdateAndCompletion 校验本人文本资料局部更新、清空、
// 完成度计算、参数校验与敏感词过滤。
func TestMiniappMaterial_TextUpdateAndCompletion(t *testing.T) {
	env, userID := newOwnedMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()

	// 初始：仅联系电话已填（1/8）
	snap, err := env.uc.GetMyMaterialSnapshot(ctx, env.regID, userID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Status.Completed != 1 {
		t.Fatalf("初始完成度应为 1，实际=%+v", snap.Status)
	}

	// 局部更新：去空白并保留未提交字段
	snap, err = env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{
		ProgramName: strPtr(" 春闺梦 "),
		TeacherName: strPtr("王老师"),
	})
	if err != nil {
		t.Fatalf("本人更新文本失败: %v", err)
	}
	if snap.ProgramName == nil || *snap.ProgramName != "春闺梦" || snap.TeacherName == nil || *snap.TeacherName != "王老师" {
		t.Fatalf("文本字段归一化异常: %+v", snap)
	}
	if snap.Status.Completed != 3 {
		t.Fatalf("完成度应为 3，实际=%+v", snap.Status)
	}
	firstUpdated := *snap.UpdatedAt

	// 再提交其他字段并清空 teacher_name
	snap, err = env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{
		TeacherName:    strPtr(""),
		ExpressAddress: strPtr("上海市徐汇区"),
		WorkIntro:      strPtr("作品说明"),
		SpecialReq:     strPtr("需要道具"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if snap.TeacherName != nil {
		t.Fatalf("空串应清空 teacher_name: %v", *snap.TeacherName)
	}
	if snap.ProgramName == nil || *snap.ProgramName != "春闺梦" {
		t.Fatalf("未提交字段不应变化: %v", snap.ProgramName)
	}
	if snap.ExpressAddress == nil || snap.WorkIntro == nil || snap.SpecialReq == nil {
		t.Fatalf("其他文本字段未保存: %+v", snap)
	}
	if snap.Status.Completed != 5 {
		t.Fatalf("完成度应为 5，实际=%+v", snap.Status)
	}
	if !snap.UpdatedAt.After(firstUpdated) {
		t.Fatal("更新后 updated_at 应刷新")
	}

	// 更新联系电话
	snap, err = env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{ContactPhone: strPtr("13900139000")})
	if err != nil {
		t.Fatal(err)
	}
	if snap.ContactPhone == nil || *snap.ContactPhone != "13900139000" {
		t.Fatalf("联系电话未更新: %v", snap.ContactPhone)
	}

	// 空更新不写库、不刷新 updated_at
	saveBefore := env.repo.saveCalls
	updatedBefore := *snap.UpdatedAt
	snap, err = env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{})
	if err != nil {
		t.Fatal(err)
	}
	if env.repo.saveCalls != saveBefore {
		t.Fatal("空更新不应写库")
	}
	if snap.UpdatedAt == nil || !snap.UpdatedAt.Equal(updatedBefore) {
		t.Fatalf("空更新不应刷新 updated_at: before=%v after=%v", updatedBefore, snap.UpdatedAt)
	}

	// 文本参数校验
	longProgram := ""
	for i := 0; i < 51; i++ {
		longProgram += "字"
	}
	_, err = env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{ProgramName: &longProgram})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_PARAMETER.String())
	_, err = env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{ContactPhone: strPtr("12345")})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_PARAMETER.String())

	// 敏感词过滤命中拦截且不落库
	settings := newFakeSensitiveSettingRepo()
	settings.setSensitiveWords(`["禁词","banned"]`)
	env.uc.settings = settings
	saveBefore = env.repo.saveCalls
	_, err = env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{ProgramName: strPtr("这是禁词节目")})
	requireMaterialReason(t, err, materialv1.ErrorReason_MATERIAL_CONTAINS_SENSITIVE_WORD.String())
	_, err = env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{WorkIntro: strPtr("BANNED 内容")})
	requireMaterialReason(t, err, materialv1.ErrorReason_MATERIAL_CONTAINS_SENSITIVE_WORD.String())
	if env.repo.saveCalls != saveBefore {
		t.Fatal("命中敏感词不应写入资料")
	}
	// 未命中正常保存
	if _, err := env.uc.UpdateMyMaterialText(ctx, env.regID, userID, &TextUpdate{ProgramName: strPtr("春闺梦")}); err != nil {
		t.Fatalf("未命中敏感词应允许保存: %v", err)
	}
}

// TestMiniappMaterial_UploadReplaceAndCompletion 校验本人照片/音频上传、替换、
// uploaded_by_user_id 归属记录与完成度变化。
func TestMiniappMaterial_UploadReplaceAndCompletion(t *testing.T) {
	env, userID := newOwnedMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()

	// 上传照片
	png1 := testPNG(t, 64, 48)
	snap, err := env.uc.UploadMyMaterial(ctx, env.regID, userID, KindPhoto, "id1.png", png1)
	if err != nil {
		t.Fatalf("本人上传照片失败: %v", err)
	}
	up := env.repo.lastUpload
	if up == nil || up.Material.UploadedByUserID == nil || *up.Material.UploadedByUserID != userID {
		t.Fatalf("应记录上传用户: %+v", up)
	}
	if up.Material.UploadedByAdminID != nil {
		t.Fatalf("小程序上传不应记录管理员: %+v", up.Material.UploadedByAdminID)
	}
	if snap.Photo == nil || snap.Status.Completed != 2 {
		t.Fatalf("上传照片后快照异常: photo=%v status=%+v", snap.Photo, snap.Status)
	}
	firstPath := snap.Photo.Path

	// 再次上传照片：旧 active 置 deleted，新 active 生效
	snap, err = env.uc.UploadMyMaterial(ctx, env.regID, userID, KindPhoto, "id2.png", testPNG(t, 80, 60))
	if err != nil {
		t.Fatalf("替换照片失败: %v", err)
	}
	if snap.Photo == nil || snap.Photo.Path == firstPath {
		t.Fatalf("替换后应产生新路径: %+v", snap.Photo)
	}
	activePhotos := 0
	deletedPhotos := 0
	for _, m := range env.repo.materials[env.regID] {
		if m.Kind != KindPhoto {
			continue
		}
		switch m.Status {
		case StatusActive:
			activePhotos++
			if m.UploadedByUserID == nil || *m.UploadedByUserID != userID {
				t.Fatalf("active 照片归属异常: %+v", m)
			}
		case StatusDeleted:
			deletedPhotos++
		}
	}
	if activePhotos != 1 || deletedPhotos != 1 {
		t.Fatalf("替换后照片状态数量异常: active=%d deleted=%d", activePhotos, deletedPhotos)
	}

	// 上传音频：不影响照片
	mp3 := testMP3(2)
	snap, err = env.uc.UploadMyMaterial(ctx, env.regID, userID, KindAudio, "dance.mp3", mp3)
	if err != nil {
		t.Fatalf("本人上传音频失败: %v", err)
	}
	up = env.repo.lastUpload
	if up.Material.UploadedByUserID == nil || *up.Material.UploadedByUserID != userID {
		t.Fatalf("音频应记录上传用户: %+v", up.Material)
	}
	if up.Material.UploadedByAdminID != nil || up.AvatarContent != nil {
		t.Fatalf("音频上传不应记录管理员或生成头像: %+v", up.Material)
	}
	if snap.Audio == nil || snap.Audio.MimeType != "audio/mpeg" || snap.Photo == nil {
		t.Fatalf("上传音频后快照异常: %+v", snap)
	}
	if snap.Status.Completed != 3 {
		t.Fatalf("完成度应为 3（电话+照片+音频），实际=%+v", snap.Status)
	}

	// 上传校验失败不产生新写入
	replaceBefore := env.repo.replaceCalls
	_, err = env.uc.UploadMyMaterial(ctx, env.regID, userID, KindPhoto, "bad.jpg", png1)
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_FILE.String())
	_, err = env.uc.UploadMyMaterial(ctx, env.regID, userID, KindAudio, "bad.mp3", []byte("not mp3"))
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_FILE.String())
	if env.repo.replaceCalls != replaceBefore {
		t.Fatal("校验失败不应替换资料")
	}
}
