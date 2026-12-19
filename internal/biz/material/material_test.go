package material

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"sort"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	materialv1 "github.com/welcomemonth/uwum-elite/api/material/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

// ---- 测试替身：赛事 / 选手 / 报名 / 资料仓储 ----

type fakeEventRepo struct {
	items map[uuid.UUID]*eventbiz.Event
}

func (r *fakeEventRepo) FindByID(_ context.Context, id uuid.UUID) (*eventbiz.Event, error) {
	e, ok := r.items[id]
	if !ok {
		return nil, eventbiz.ErrEventNotFound
	}
	cp := *e
	return &cp, nil
}
func (r *fakeEventRepo) ListEvents(context.Context, ...biz.ListOption) ([]*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) CreateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) UpdateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) DeleteEvent(context.Context, uuid.UUID) error { return nil }

type fakePlayerRepo struct {
	items map[uuid.UUID]*playerbiz.Player
}

func (r *fakePlayerRepo) FindByID(_ context.Context, id uuid.UUID) (*playerbiz.Player, error) {
	p, ok := r.items[id]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	cp := *p
	return &cp, nil
}
func (r *fakePlayerRepo) FindByPlayerNo(context.Context, string) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakePlayerRepo) FindByIDCardHash(context.Context, string) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakePlayerRepo) ListPlayers(context.Context, ...biz.ListOption) ([]*playerbiz.Player, error) {
	return nil, nil
}
func (r *fakePlayerRepo) CreatePlayer(context.Context, *playerbiz.Player) (*playerbiz.Player, error) {
	return nil, nil
}
func (r *fakePlayerRepo) UpdatePlayer(context.Context, *playerbiz.Player) (*playerbiz.Player, error) {
	return nil, nil
}

type fakeRegistrationRepo struct {
	items map[uuid.UUID]*regbiz.Registration
}

func (r *fakeRegistrationRepo) FindByID(_ context.Context, id uuid.UUID) (*regbiz.Registration, error) {
	reg, ok := r.items[id]
	if !ok {
		return nil, regbiz.ErrRegistrationNotFound
	}
	cp := *reg
	return &cp, nil
}
func (r *fakeRegistrationRepo) ListRegistrations(context.Context, ...biz.ListOption) ([]*regbiz.Registration, error) {
	return nil, nil
}
func (r *fakeRegistrationRepo) CreateRegistration(context.Context, *regbiz.Registration) (*regbiz.Registration, error) {
	return nil, nil
}
func (r *fakeRegistrationRepo) ConfirmRegistration(context.Context, uuid.UUID, time.Time) (*regbiz.Registration, error) {
	return nil, nil
}
func (r *fakeRegistrationRepo) CancelRegistration(context.Context, uuid.UUID, time.Time) (*regbiz.Registration, bool, error) {
	return nil, false, nil
}
func (r *fakeRegistrationRepo) WithdrawRegistration(context.Context, uuid.UUID, time.Time) (*regbiz.Registration, bool, error) {
	return nil, false, nil
}

type fakeMaterialRepo struct {
	forms         map[uuid.UUID]*RegistrationForm
	materials     map[uuid.UUID][]*RegistrationMaterial
	contacts      map[uuid.UUID][]*MaterialContact
	candidates    []*MissingCandidate
	replaceCalls  int
	saveCalls     int
	createContact int
	lastUpload    *MaterialUpload
	phoneWriter   func(uuid.UUID, *string)
}

func newFakeMaterialRepo() *fakeMaterialRepo {
	return &fakeMaterialRepo{
		forms:     make(map[uuid.UUID]*RegistrationForm),
		materials: make(map[uuid.UUID][]*RegistrationMaterial),
		contacts:  make(map[uuid.UUID][]*MaterialContact),
	}
}

func (r *fakeMaterialRepo) GetMaterialBundle(_ context.Context, regID uuid.UUID) (*MaterialBundle, error) {
	b := &MaterialBundle{}
	if f, ok := r.forms[regID]; ok {
		cp := *f
		b.Form = &cp
	}
	for _, m := range r.materials[regID] {
		if m.Status != StatusActive {
			continue
		}
		cp := *m
		switch m.Kind {
		case KindPhoto:
			b.Photo = &cp
		case KindAudio:
			b.Audio = &cp
		}
	}
	b.Contacts = append([]*MaterialContact(nil), r.contacts[regID]...)
	return b, nil
}

func (r *fakeMaterialRepo) SaveMaterialText(_ context.Context, regID uuid.UUID, form *RegistrationForm, setContactPhone bool, contactPhone *string, now time.Time) (*RegistrationForm, error) {
	r.saveCalls++
	if setContactPhone && r.phoneWriter != nil {
		r.phoneWriter(regID, contactPhone)
	}
	existing, ok := r.forms[regID]
	cp := *form
	cp.RegistrationID = regID
	cp.UpdatedAt = now
	if ok {
		cp.CreatedAt = existing.CreatedAt
	} else {
		cp.CreatedAt = now
	}
	r.forms[regID] = &cp
	out := cp
	return &out, nil
}

func (r *fakeMaterialRepo) ReplaceMaterial(_ context.Context, input *MaterialUpload) (*RegistrationMaterial, error) {
	r.replaceCalls++
	r.lastUpload = input
	now := time.Now().UTC()
	for _, m := range r.materials[input.Material.RegistrationID] {
		if m.Kind == input.Material.Kind && m.Status == StatusActive {
			m.Status = StatusDeleted
			m.DeletedAt = &now
		}
	}
	created := *input.Material
	if created.ID == uuid.Nil {
		created.ID = uuid.New()
	}
	if created.UploadedAt.IsZero() {
		created.UploadedAt = now
	}
	r.materials[created.RegistrationID] = append(r.materials[created.RegistrationID], &created)
	out := created
	return &out, nil
}

func (r *fakeMaterialRepo) ListContacts(_ context.Context, regID uuid.UUID) ([]*MaterialContact, error) {
	return append([]*MaterialContact(nil), r.contacts[regID]...), nil
}

func (r *fakeMaterialRepo) CreateContact(_ context.Context, contact *MaterialContact) (*MaterialContact, error) {
	r.createContact++
	created := *contact
	if created.ID == uuid.Nil {
		created.ID = uuid.New()
	}
	r.contacts[contact.RegistrationID] = append([]*MaterialContact{&created}, r.contacts[contact.RegistrationID]...)
	out := created
	return &out, nil
}

func (r *fakeMaterialRepo) ListCandidates(_ context.Context, filter *CandidateFilter) ([]*MissingCandidate, error) {
	out := make([]*MissingCandidate, 0, len(r.candidates))
	for _, c := range r.candidates {
		if filter != nil {
			if filter.EventID != nil && *filter.EventID != c.EventID {
				continue
			}
			if filter.Level != "" && filter.Level != c.Level {
				continue
			}
			if filter.DanceType != "" && filter.DanceType != c.DanceType {
				continue
			}
		}
		cp := *c
		out = append(out, &cp)
	}
	return out, nil
}

func requireMaterialReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }

// testPNG 生成一张指定尺寸的合法 PNG 图片。
func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("生成测试 PNG 失败: %v", err)
	}
	return buf.Bytes()
}

// testMP3 生成 frames 帧合法 MPEG1 Layer III 128kbps 44100Hz 静音帧。
func testMP3(frames int) []byte {
	// 帧头 FF FB 90 00：MPEG1、Layer III、128kbps、44100Hz、无填充，帧长 417 字节
	frame := make([]byte, 417)
	frame[0], frame[1], frame[2], frame[3] = 0xFF, 0xFB, 0x90, 0x00
	out := make([]byte, 0, len(frame)*frames)
	for i := 0; i < frames; i++ {
		out = append(out, frame...)
	}
	return out
}

// newMaterialTestEnv 构造一套完整的测试环境：赛事（可指定截止时间）+ 报名单 + 选手。
type materialTestEnv struct {
	uc      *MaterialUsecase
	repo    *fakeMaterialRepo
	regs    *fakeRegistrationRepo
	regID   uuid.UUID
	eventID uuid.UUID
	player  uuid.UUID
	adminID uuid.UUID
}

func newMaterialTestEnv(t *testing.T, status regbiz.RegistrationStatus, deadline *time.Time) *materialTestEnv {
	t.Helper()
	eventID := uuid.New()
	playerID := uuid.New()
	playerNo := "ab12CD34"
	regID := uuid.New()
	adminID := uuid.New()
	phone := "13800138000"

	events := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{
		eventID: {ID: eventID, Name: "2027 资料测试赛", Timeline: eventbiz.EventTimeline{MaterialCheckAt: deadline}},
	}}
	players := &fakePlayerRepo{items: map[uuid.UUID]*playerbiz.Player{
		playerID: {ID: playerID, PlayerNo: playerNo, Name: "选手甲"},
	}}
	regs := &fakeRegistrationRepo{items: map[uuid.UUID]*regbiz.Registration{
		regID: {ID: regID, EventID: eventID, PlayerID: playerID, Status: status, ContactPhone: &phone},
	}}
	repo := newFakeMaterialRepo()
	repo.phoneWriter = func(id uuid.UUID, phone *string) {
		if reg, ok := regs.items[id]; ok {
			reg.ContactPhone = phone
		}
	}
	uc := NewMaterialUsecase(repo, regs, events, players, nil, nil)
	return &materialTestEnv{
		uc: uc, repo: repo, regs: regs,
		regID: regID, eventID: eventID, player: playerID, adminID: adminID,
	}
}

func TestGetMaterialSnapshot_StatusAndReadonly(t *testing.T) {
	future := time.Now().Add(24 * time.Hour).UTC()
	env := newMaterialTestEnv(t, regbiz.StatusActive, &future)
	ctx := context.Background()

	// 初始：仅联系电话已填
	snap, err := env.uc.GetMaterialSnapshot(ctx, env.regID)
	if err != nil {
		t.Fatalf("查询资料快照失败: %v", err)
	}
	if snap.Status.Total != 8 || snap.Status.Completed != 1 {
		t.Fatalf("初始完成度异常: %+v", snap.Status)
	}
	wantMissing := []string{"photo", "audio", "program_name", "teacher_name", "express_address", "work_intro", "special_req"}
	if len(snap.Status.Missing) != len(wantMissing) || snap.Status.Missing[0] != "photo" {
		t.Fatalf("初始缺失项异常: %v", snap.Status.Missing)
	}
	if snap.Readonly {
		t.Fatal("未到截止时间不应只读")
	}
	if snap.MaterialDeadline == nil || !snap.MaterialDeadline.Equal(future) {
		t.Fatalf("截止时间未返回: %v", snap.MaterialDeadline)
	}

	// 补齐文本 + 文件
	env.repo.forms[env.regID] = &RegistrationForm{
		RegistrationID: env.regID,
		ProgramName:    strPtr("春闺梦"),
		TeacherName:    strPtr("王老师"),
		CreatedAt:      time.Now().UTC(),
		UpdatedAt:      time.Now().UTC(),
	}
	now := time.Now().UTC()
	env.repo.materials[env.regID] = []*RegistrationMaterial{
		{ID: uuid.New(), RegistrationID: env.regID, Kind: KindPhoto, Path: "materials/e/p/a.png", Status: StatusActive, UploadedAt: now},
		{ID: uuid.New(), RegistrationID: env.regID, Kind: KindAudio, Path: "materials/e/p/a.mp3", Status: StatusActive, UploadedAt: now},
		// 历史记录不计入
		{ID: uuid.New(), RegistrationID: env.regID, Kind: KindPhoto, Path: "materials/e/p/old.png", Status: StatusDeleted, UploadedAt: now},
	}
	snap, err = env.uc.GetMaterialSnapshot(ctx, env.regID)
	if err != nil {
		t.Fatalf("查询资料快照失败: %v", err)
	}
	if snap.Status.Completed != 5 || len(snap.Status.Missing) != 3 {
		t.Fatalf("完成度异常: %+v", snap.Status)
	}
	if snap.Photo == nil || snap.Photo.Path != "materials/e/p/a.png" {
		t.Fatalf("有效照片未返回: %+v", snap.Photo)
	}
	if snap.Audio == nil || snap.Audio.Path != "materials/e/p/a.mp3" {
		t.Fatalf("有效音频未返回: %+v", snap.Audio)
	}
	if snap.UpdatedAt == nil || snap.UpdatedAt.Before(now.Add(-time.Second)) {
		t.Fatalf("资料更新时间异常: %v", snap.UpdatedAt)
	}

	// 超过截止时间后只读
	past := time.Now().Add(-time.Hour).UTC()
	env2 := newMaterialTestEnv(t, regbiz.StatusActive, &past)
	env2.repo.forms[env2.regID] = &RegistrationForm{RegistrationID: env2.regID, ProgramName: strPtr("节目"), CreatedAt: now, UpdatedAt: now}
	snap2, err := env2.uc.GetMaterialSnapshot(ctx, env2.regID)
	if err != nil {
		t.Fatal(err)
	}
	if !snap2.Readonly {
		t.Fatal("超过截止时间应返回只读")
	}
}

func TestGetMaterialSnapshot_NotFound(t *testing.T) {
	env := newMaterialTestEnv(t, regbiz.StatusActive, nil)
	_, err := env.uc.GetMaterialSnapshot(context.Background(), uuid.New())
	requireMaterialReason(t, err, errors.Reason(regbiz.ErrRegistrationNotFound))
}

func TestUpdateMaterialText_PartialAndClear(t *testing.T) {
	env := newMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()

	// 第一次保存：仅提交 program_name、teacher_name，去除首尾空白
	snap, err := env.uc.UpdateMaterialText(ctx, env.regID, &TextUpdate{
		ProgramName: strPtr(" 春闺梦 "),
		TeacherName: strPtr("王老师"),
	})
	if err != nil {
		t.Fatalf("更新文本资料失败: %v", err)
	}
	if snap.ProgramName == nil || *snap.ProgramName != "春闺梦" {
		t.Fatalf("节目名未保存/去空白: %v", snap.ProgramName)
	}
	if snap.TeacherName == nil || *snap.TeacherName != "王老师" {
		t.Fatalf("指导教师未保存: %v", snap.TeacherName)
	}
	if snap.ContactPhone == nil || *snap.ContactPhone != "13800138000" {
		t.Fatalf("未提交的联系电话不应变化: %v", snap.ContactPhone)
	}
	if snap.Status.Completed != 3 {
		t.Fatalf("完成度应为 3（电话+节目+教师），实际=%+v", snap.Status)
	}
	if snap.UpdatedAt == nil {
		t.Fatal("应有资料更新时间")
	}
	firstUpdated := *snap.UpdatedAt

	// 再更新 work_intro 并清空 program_name（空串 -> NULL），teacher_name 保持不变
	snap, err = env.uc.UpdateMaterialText(ctx, env.regID, &TextUpdate{
		ProgramName: strPtr("   "),
		WorkIntro:   strPtr("作品说明"),
	})
	if err != nil {
		t.Fatalf("更新文本资料失败: %v", err)
	}
	if snap.ProgramName != nil {
		t.Fatalf("空串应清空 program_name: %v", *snap.ProgramName)
	}
	if snap.TeacherName == nil || *snap.TeacherName != "王老师" {
		t.Fatalf("未提交字段不应被清空: %v", snap.TeacherName)
	}
	if snap.WorkIntro == nil || *snap.WorkIntro != "作品说明" {
		t.Fatalf("work_intro 未保存: %v", snap.WorkIntro)
	}
	if !snap.UpdatedAt.After(firstUpdated) {
		t.Fatal("更新后 updated_at 应刷新")
	}
	secondUpdated := *snap.UpdatedAt

	// 全部字段都不传：不写库、不刷新 updated_at
	saveBefore := env.repo.saveCalls
	snap, err = env.uc.UpdateMaterialText(ctx, env.regID, &TextUpdate{})
	if err != nil {
		t.Fatalf("空更新失败: %v", err)
	}
	if env.repo.saveCalls != saveBefore {
		t.Fatal("空更新不应写库")
	}
	if snap.UpdatedAt == nil || !snap.UpdatedAt.Equal(secondUpdated) {
		t.Fatalf("空更新不应刷新 updated_at: before=%v after=%v", secondUpdated, snap.UpdatedAt)
	}

	// 更新联系电话：合法手机号写入报名单
	snap, err = env.uc.UpdateMaterialText(ctx, env.regID, &TextUpdate{ContactPhone: strPtr("13900139000")})
	if err != nil {
		t.Fatalf("更新联系电话失败: %v", err)
	}
	if snap.ContactPhone == nil || *snap.ContactPhone != "13900139000" {
		t.Fatalf("联系电话未更新: %v", snap.ContactPhone)
	}
	// 空串清空联系电话
	snap, err = env.uc.UpdateMaterialText(ctx, env.regID, &TextUpdate{ContactPhone: strPtr("")})
	if err != nil {
		t.Fatalf("清空联系电话失败: %v", err)
	}
	if snap.ContactPhone != nil {
		t.Fatalf("联系电话应被清空: %v", *snap.ContactPhone)
	}
}

func TestUpdateMaterialText_Validation(t *testing.T) {
	env := newMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()
	longProgram := ""
	for i := 0; i < 51; i++ {
		longProgram += "字"
	}
	cases := []struct {
		name string
		in   *TextUpdate
	}{
		{name: "节目名超长", in: &TextUpdate{ProgramName: &longProgram}},
		{name: "教师名超长", in: &TextUpdate{TeacherName: strPtr("1234567890123456789012345678901")}},
		{name: "地址超长", in: &TextUpdate{ExpressAddress: strPtr(string(bytes.Repeat([]byte("a"), 121)))}},
		{name: "作品说明超长", in: &TextUpdate{WorkIntro: strPtr(string(bytes.Repeat([]byte("a"), 501)))}},
		{name: "特殊要求超长", in: &TextUpdate{SpecialReq: strPtr(string(bytes.Repeat([]byte("a"), 201)))}},
		{name: "手机号格式错误", in: &TextUpdate{ContactPhone: strPtr("12345")}},
		{name: "手机号前缀错误", in: &TextUpdate{ContactPhone: strPtr("12800138000")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.uc.UpdateMaterialText(ctx, env.regID, tc.in)
			requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_PARAMETER.String())
		})
	}

	// 报名状态不允许
	pending := newMaterialTestEnv(t, regbiz.StatusPendingPayment, nil)
	_, err := pending.uc.UpdateMaterialText(ctx, pending.regID, &TextUpdate{ProgramName: strPtr("节目")})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_STATUS.String())

	// 已过截止时间
	past := time.Now().Add(-time.Hour).UTC()
	expired := newMaterialTestEnv(t, regbiz.StatusActive, &past)
	_, err = expired.uc.UpdateMaterialText(ctx, expired.regID, &TextUpdate{ProgramName: strPtr("节目")})
	requireMaterialReason(t, err, materialv1.ErrorReason_MATERIAL_DEADLINE_PASSED.String())

	// 报名不存在
	_, err = env.uc.UpdateMaterialText(ctx, uuid.New(), &TextUpdate{ProgramName: strPtr("节目")})
	requireMaterialReason(t, err, errors.Reason(regbiz.ErrRegistrationNotFound))
}

func TestUploadMaterial_PhotoAndAudio(t *testing.T) {
	env := newMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()
	adminID := env.adminID

	// 上传 PNG 照片
	pngData := testPNG(t, 800, 600)
	snap, err := env.uc.UploadMaterial(ctx, &UploadInput{
		RegistrationID:    env.regID,
		Kind:              KindPhoto,
		OriginalName:      "id_photo.png",
		Data:              pngData,
		UploadedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("上传照片失败: %v", err)
	}
	if env.repo.lastUpload == nil {
		t.Fatal("应调用仓储替换资料")
	}
	up := env.repo.lastUpload
	if up.Material.Kind != KindPhoto || up.Material.MimeType != "image/png" {
		t.Fatalf("照片类型/MIME 异常: %+v", up.Material)
	}
	if up.Material.SizeBytes != int64(len(pngData)) || up.Material.OriginalName != "id_photo.png" {
		t.Fatalf("照片大小/原文件名异常: %+v", up.Material)
	}
	if up.Material.UploadedByAdminID == nil || *up.Material.UploadedByAdminID != adminID {
		t.Fatalf("未记录上传管理员: %+v", up.Material)
	}
	wantPrefix := "materials/" + env.eventID.String() + "/ab12CD34/"
	if len(up.Material.Path) <= len(wantPrefix) || up.Material.Path[:len(wantPrefix)] != wantPrefix {
		t.Fatalf("照片路径应以 %s 开头，实际=%s", wantPrefix, up.Material.Path)
	}
	if up.Material.Path[len(up.Material.Path)-4:] != ".png" {
		t.Fatalf("照片路径扩展名应为 .png: %s", up.Material.Path)
	}
	if len(up.AvatarContent) == 0 || up.AvatarPath == "" {
		t.Fatalf("应生成头像副本: avatarLen=%d path=%q", len(up.AvatarContent), up.AvatarPath)
	}
	avatarPrefix := "avatars/ab12CD34/"
	if len(up.AvatarPath) <= len(avatarPrefix) || up.AvatarPath[:len(avatarPrefix)] != avatarPrefix {
		t.Fatalf("头像路径应以 %s 开头，实际=%s", avatarPrefix, up.AvatarPath)
	}
	if up.PlayerID != env.player {
		t.Fatalf("应携带选手 ID 以更新 avatar_path: %s", up.PlayerID)
	}
	if snap.Photo == nil || snap.Status.Completed != 2 {
		t.Fatalf("上传后快照异常: photo=%v status=%+v", snap.Photo, snap.Status)
	}

	// 上传有效 mp3 音频（1 帧，约 26ms）
	mp3Data := testMP3(1)
	snap, err = env.uc.UploadMaterial(ctx, &UploadInput{
		RegistrationID: env.regID,
		Kind:           KindAudio,
		OriginalName:   "dance.mp3",
		Data:           mp3Data,
	})
	if err != nil {
		t.Fatalf("上传音频失败: %v", err)
	}
	up = env.repo.lastUpload
	if up.Material.MimeType != "audio/mpeg" || up.Material.Path[len(up.Material.Path)-4:] != ".mp3" {
		t.Fatalf("音频 MIME/路径异常: %+v", up.Material)
	}
	if up.AvatarContent != nil {
		t.Fatalf("音频不应生成头像: len=%d", len(up.AvatarContent))
	}
	if snap.Audio == nil || snap.Status.Completed != 3 {
		t.Fatalf("上传音频后快照异常: audio=%v status=%+v", snap.Audio, snap.Status)
	}
}

func TestUploadMaterial_Validation(t *testing.T) {
	env := newMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()

	pngData := testPNG(t, 10, 10)
	// 扩展名非 png/jpg
	_, err := env.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: env.regID, Kind: KindPhoto, OriginalName: "a.gif", Data: pngData})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_FILE.String())
	// 扩展名与内容不一致
	_, err = env.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: env.regID, Kind: KindPhoto, OriginalName: "a.jpg", Data: pngData})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_FILE.String())
	// 伪造图片内容
	_, err = env.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: env.regID, Kind: KindPhoto, OriginalName: "a.png", Data: []byte("not an image")})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_FILE.String())
	// 空文件
	_, err = env.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: env.regID, Kind: KindPhoto, OriginalName: "a.png", Data: nil})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_FILE.String())
	// 音频扩展名错误
	_, err = env.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: env.regID, Kind: KindAudio, OriginalName: "a.wav", Data: testMP3(1)})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_FILE.String())
	// 无法解析的音频
	_, err = env.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: env.regID, Kind: KindAudio, OriginalName: "a.mp3", Data: []byte("not mp3")})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_FILE.String())
	// 时长超过 4 分钟（9300 帧 ≈ 243 秒）
	_, err = env.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: env.regID, Kind: KindAudio, OriginalName: "long.mp3", Data: testMP3(9300)})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_FILE.String())
	// 非法资料类型
	_, err = env.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: env.regID, Kind: "video", OriginalName: "a.mp4", Data: pngData})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_KIND.String())

	// 报名状态 / 截止时间校验
	pending := newMaterialTestEnv(t, regbiz.StatusWithdrawn, nil)
	_, err = pending.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: pending.regID, Kind: KindPhoto, OriginalName: "a.png", Data: pngData})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_STATUS.String())
	past := time.Now().Add(-time.Minute).UTC()
	expired := newMaterialTestEnv(t, regbiz.StatusActive, &past)
	_, err = expired.uc.UploadMaterial(ctx, &UploadInput{RegistrationID: expired.regID, Kind: KindPhoto, OriginalName: "a.png", Data: pngData})
	requireMaterialReason(t, err, materialv1.ErrorReason_MATERIAL_DEADLINE_PASSED.String())

	if env.repo.replaceCalls != 0 {
		t.Fatalf("校验失败不应写入资料，replaceCalls=%d", env.repo.replaceCalls)
	}
}

func TestMaterialContacts_AddListAndValidation(t *testing.T) {
	env := newMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()

	first, err := env.uc.AddContact(ctx, env.regID, strPtr(" 已电话提醒，3 天内传 "), &env.adminID)
	if err != nil {
		t.Fatalf("添加催收记录失败: %v", err)
	}
	if first.Note == nil || *first.Note != "已电话提醒，3 天内传" {
		t.Fatalf("备注未去空白: %v", first.Note)
	}
	if first.CreatedByAdminID == nil || *first.CreatedByAdminID != env.adminID {
		t.Fatalf("未记录操作管理员: %+v", first)
	}
	if first.CreatedAt.IsZero() {
		t.Fatal("催收时间未写入")
	}
	// 空备注允许
	if _, err := env.uc.AddContact(ctx, env.regID, nil, &env.adminID); err != nil {
		t.Fatalf("空备注应允许: %v", err)
	}
	list, err := env.uc.ListContacts(ctx, env.regID)
	if err != nil || len(list) != 2 {
		t.Fatalf("催收历史数量异常: len=%d err=%v", len(list), err)
	}

	// 备注超长
	tooLong := ""
	for i := 0; i < 201; i++ {
		tooLong += "字"
	}
	_, err = env.uc.AddContact(ctx, env.regID, &tooLong, &env.adminID)
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_PARAMETER.String())
	// 报名不存在
	_, err = env.uc.ListContacts(ctx, uuid.New())
	requireMaterialReason(t, err, errors.Reason(regbiz.ErrRegistrationNotFound))
	// 非有效状态
	pending := newMaterialTestEnv(t, regbiz.StatusPendingPayment, nil)
	_, err = pending.uc.AddContact(ctx, pending.regID, strPtr("备注"), nil)
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_STATUS.String())
	// 已截止不可标记
	past := time.Now().Add(-time.Minute).UTC()
	expired := newMaterialTestEnv(t, regbiz.StatusActive, &past)
	_, err = expired.uc.AddContact(ctx, expired.regID, strPtr("备注"), nil)
	requireMaterialReason(t, err, materialv1.ErrorReason_MATERIAL_DEADLINE_PASSED.String())
}

func TestListMissingMaterials_FiltersAndPagination(t *testing.T) {
	env := newMaterialTestEnv(t, regbiz.StatusActive, nil)
	ctx := context.Background()
	now := time.Now().UTC()
	openDeadline := now.Add(48 * time.Hour)
	closedDeadline := now.Add(-1 * time.Hour)

	// 报名1：只有电话，缺 7 项（open）
	env.repo.forms[env.regID] = &RegistrationForm{RegistrationID: env.regID, ProgramName: strPtr("节目1"), TeacherName: strPtr("教师1"), CreatedAt: now, UpdatedAt: now}
	env.repo.materials[env.regID] = []*RegistrationMaterial{
		{ID: uuid.New(), RegistrationID: env.regID, Kind: KindAudio, Status: StatusActive, UploadedAt: now},
	}
	contactedAt := now.Add(time.Minute)
	env.repo.contacts[env.regID] = []*MaterialContact{{ID: uuid.New(), RegistrationID: env.regID, CreatedAt: contactedAt}}

	// 报名2：资料齐全（photo+audio+5文本+电话） -> 不应出现在名单里
	reg2 := uuid.New()
	phone2 := "13900139000"
	env.regs.items[reg2] = &regbiz.Registration{ID: reg2, EventID: env.eventID, PlayerID: env.player, Status: regbiz.StatusActive, ContactPhone: &phone2}
	env.repo.forms[reg2] = &RegistrationForm{
		RegistrationID: reg2,
		ProgramName:    strPtr("p"), TeacherName: strPtr("t"), ExpressAddress: strPtr("a"),
		WorkIntro: strPtr("w"), SpecialReq: strPtr("s"), CreatedAt: now, UpdatedAt: now,
	}
	env.repo.materials[reg2] = []*RegistrationMaterial{
		{ID: uuid.New(), RegistrationID: reg2, Kind: KindPhoto, Status: StatusActive, UploadedAt: now},
		{ID: uuid.New(), RegistrationID: reg2, Kind: KindAudio, Status: StatusActive, UploadedAt: now},
	}

	// 报名3：缺 photo（已截止）
	reg3 := uuid.New()
	phone3 := "13700137000"
	env.regs.items[reg3] = &regbiz.Registration{ID: reg3, EventID: env.eventID, PlayerID: env.player, Status: regbiz.StatusActive, ContactPhone: &phone3}
	env.repo.forms[reg3] = &RegistrationForm{RegistrationID: reg3, ProgramName: strPtr("p"), TeacherName: strPtr("t"), ExpressAddress: strPtr("a"), WorkIntro: strPtr("w"), SpecialReq: strPtr("s"), CreatedAt: now, UpdatedAt: now}
	env.repo.materials[reg3] = []*RegistrationMaterial{
		{ID: uuid.New(), RegistrationID: reg3, Kind: KindAudio, Status: StatusActive, UploadedAt: now},
	}

	env.repo.candidates = []*MissingCandidate{
		{
			RegistrationID: env.regID, EventID: env.eventID, EventName: "2027 资料测试赛", GroupID: uuid.New(),
			Level: "U11", DanceType: "classical", PlayerNo: "ab12CD34", PlayerName: "选手甲",
			ContactPhone: strPtr("13800138000"), OrderNo: strPtr("20270101093000000001"),
			Form: env.repo.forms[env.regID], Audio: env.repo.materials[env.regID][0],
			MaterialDeadline: &openDeadline, LatestContactAt: &contactedAt,
		},
		{
			RegistrationID: reg2, EventID: env.eventID, EventName: "2027 资料测试赛", GroupID: uuid.New(),
			Level: "U11", DanceType: "classical", PlayerNo: "ab12CD34", PlayerName: "选手乙",
			ContactPhone: &phone2, Form: env.repo.forms[reg2],
			Photo: env.repo.materials[reg2][0], Audio: env.repo.materials[reg2][1],
			MaterialDeadline: &openDeadline,
		},
		{
			RegistrationID: reg3, EventID: uuid.New(), EventName: "2027 截止测试赛", GroupID: uuid.New(),
			Level: "U13", DanceType: "folk", PlayerNo: "ef56GH78", PlayerName: "选手丙",
			ContactPhone: &phone3, Form: env.repo.forms[reg3], Audio: env.repo.materials[reg3][0],
			MaterialDeadline: &closedDeadline,
		},
	}

	// 默认查询：只含缺 photo/audio/program_name 的 active 报名（报名1、报名3），不含资料齐全的报名2
	items, total, err := env.uc.ListMissingMaterials(ctx, &MissingQuery{Offset: 0, Limit: 10, Now: now})
	if err != nil {
		t.Fatalf("查询未传齐名单失败: %v", err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("未传齐名单数量异常: total=%d len=%d", total, len(items))
	}
	item1 := items[0]
	if item1.RegistrationID != env.regID {
		t.Fatalf("排序异常，首条应为报名1: %s", item1.RegistrationID)
	}
	if item1.Completed != 4 || item1.Total != 8 {
		t.Fatalf("报名1完成度异常: completed=%d total=%d", item1.Completed, item1.Total)
	}
	// 缺失：photo/contact? 电话已填；program/teacher 已填；audio 已传；缺 photo、express_address、work_intro、special_req
	wantMissing := []string{"photo", "express_address", "work_intro", "special_req"}
	if len(item1.MissingItems) != len(wantMissing) {
		t.Fatalf("报名1缺失项异常: %v", item1.MissingItems)
	}
	for i, want := range wantMissing {
		if item1.MissingItems[i] != want {
			t.Fatalf("报名1缺失项顺序异常: %v", item1.MissingItems)
		}
	}
	if !item1.Contacted || item1.ContactedAt == nil || !item1.ContactedAt.Equal(contactedAt) {
		t.Fatalf("报名1催收状态异常: contacted=%v at=%v", item1.Contacted, item1.ContactedAt)
	}
	if item1.OrderNo == nil || *item1.OrderNo != "20270101093000000001" {
		t.Fatalf("报名1订单号异常: %v", item1.OrderNo)
	}
	if item1.MaterialUpdatedAt == nil || !item1.MaterialUpdatedAt.Equal(contactedAt) {
		t.Fatalf("报名1最后更新时间应取较晚的催收时间: %v", item1.MaterialUpdatedAt)
	}

	// 按缺失项筛选
	items, total, err = env.uc.ListMissingMaterials(ctx, &MissingQuery{MissingItem: "photo", Offset: 0, Limit: 10, Now: now})
	if err != nil || total != 2 {
		t.Fatalf("missing_item=photo 应返回 2 条: total=%d err=%v", total, err)
	}
	items, total, err = env.uc.ListMissingMaterials(ctx, &MissingQuery{MissingItem: "audio", Offset: 0, Limit: 10, Now: now})
	if err != nil || total != 0 || len(items) != 0 {
		t.Fatalf("missing_item=audio 应返回 0 条: total=%d err=%v", total, err)
	}
	items, total, err = env.uc.ListMissingMaterials(ctx, &MissingQuery{MissingItem: "work_intro", Offset: 0, Limit: 10, Now: now})
	if err != nil || total != 1 || items[0].RegistrationID != env.regID {
		t.Fatalf("missing_item=work_intro 应只返回报名1: total=%d err=%v", total, err)
	}

	// deadline_state 筛选
	items, total, err = env.uc.ListMissingMaterials(ctx, &MissingQuery{DeadlineState: "closed", Offset: 0, Limit: 10, Now: now})
	if err != nil || total != 1 || items[0].RegistrationID != reg3 {
		t.Fatalf("closed 应只返回报名3: total=%d err=%v", total, err)
	}
	_, total, err = env.uc.ListMissingMaterials(ctx, &MissingQuery{DeadlineState: "open", Offset: 0, Limit: 10, Now: now})
	if err != nil || total != 1 {
		t.Fatalf("open 应只返回报名1: total=%d err=%v", total, err)
	}

	// 分页
	page1, total, err := env.uc.ListMissingMaterials(ctx, &MissingQuery{Offset: 0, Limit: 1, Now: now})
	if err != nil || total != 2 || len(page1) != 1 {
		t.Fatalf("分页异常: len=%d total=%d err=%v", len(page1), total, err)
	}
	page2, total, err := env.uc.ListMissingMaterials(ctx, &MissingQuery{Offset: 1, Limit: 1, Now: now})
	if err != nil || total != 2 || len(page2) != 1 || page2[0].RegistrationID == page1[0].RegistrationID {
		t.Fatalf("分页第二页异常: %+v total=%d err=%v", page2, total, err)
	}

	// 筛选参数校验
	_, _, err = env.uc.ListMissingMaterials(ctx, &MissingQuery{MissingItem: "unknown", Offset: 0, Limit: 10, Now: now})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_PARAMETER.String())
	_, _, err = env.uc.ListMissingMaterials(ctx, &MissingQuery{DeadlineState: "late", Offset: 0, Limit: 10, Now: now})
	requireMaterialReason(t, err, materialv1.ErrorReason_INVALID_MATERIAL_PARAMETER.String())
}

// 保证 fakeMaterialRepo 实现接口（避免后续接口变更漏改）。
var _ MaterialRepo = (*fakeMaterialRepo)(nil)

// sortStrings 仅用于测试断言辅助。
func sortStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
