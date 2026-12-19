package audioreview

import (
	"bytes"
	"context"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	audioreviewv1 "github.com/welcomemonth/uwum-elite/api/audioreview/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
)

// ---- 测试替身 ----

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

type fakeAudioReviewRepo struct {
	sessions       map[uuid.UUID]*AudioReviewSession
	tokenToSession map[string]uuid.UUID
	items          map[uuid.UUID][]*AudioReviewItem
	itemContents   map[uuid.UUID][]byte
	regEntries     map[uuid.UUID][]*RegistrationEntry

	createCalls          int
	updateTokenCalls     int
	deleteSessionCalls   int
	failCreateTokenOnce  bool
	failUpdateTokenOnce  bool
	deleteFilesRequested []string
}

func newFakeAudioReviewRepo() *fakeAudioReviewRepo {
	return &fakeAudioReviewRepo{
		sessions:       make(map[uuid.UUID]*AudioReviewSession),
		tokenToSession: make(map[string]uuid.UUID),
		items:          make(map[uuid.UUID][]*AudioReviewItem),
		itemContents:   make(map[uuid.UUID][]byte),
		regEntries:     make(map[uuid.UUID][]*RegistrationEntry),
	}
}

func (r *fakeAudioReviewRepo) FindSessionByID(_ context.Context, id uuid.UUID) (*AudioReviewSession, error) {
	s, ok := r.sessions[id]
	if !ok {
		return nil, ErrAudioReviewSessionNotFound
	}
	cp := *s
	cp.ItemCount = len(r.items[id])
	return &cp, nil
}

func (r *fakeAudioReviewRepo) FindSessionByToken(_ context.Context, token string) (*AudioReviewSession, error) {
	id, ok := r.tokenToSession[token]
	if !ok {
		return nil, ErrAudioReviewSessionNotFound
	}
	s, ok := r.sessions[id]
	if !ok {
		return nil, ErrAudioReviewSessionNotFound
	}
	cp := *s
	cp.ItemCount = len(r.items[id])
	return &cp, nil
}

func (r *fakeAudioReviewRepo) ListSessions(context.Context, ...biz.ListOption) ([]*AudioReviewSession, error) {
	out := make([]*AudioReviewSession, 0, len(r.sessions))
	for _, s := range r.sessions {
		cp := *s
		cp.ItemCount = len(r.items[s.ID])
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeAudioReviewRepo) CreateSession(_ context.Context, s *AudioReviewSession) (*AudioReviewSession, error) {
	r.createCalls++
	if r.failCreateTokenOnce {
		r.failCreateTokenOnce = false
		return nil, linkbiz.ErrPublicLinkTokenConflict
	}
	for _, existing := range r.sessions {
		if existing.LinkToken == s.LinkToken {
			return nil, linkbiz.ErrPublicLinkTokenConflict
		}
	}
	created := *s
	if created.ID == uuid.Nil {
		created.ID = uuid.New()
	}
	if created.LinkID == uuid.Nil {
		created.LinkID = uuid.New()
	}
	if created.LinkStatus == "" {
		created.LinkStatus = linkbiz.StatusActive
	}
	r.sessions[created.ID] = &created
	r.tokenToSession[created.LinkToken] = created.ID
	out := created
	return &out, nil
}

func (r *fakeAudioReviewRepo) UpdateSessionToken(_ context.Context, id uuid.UUID, token string) (*AudioReviewSession, error) {
	r.updateTokenCalls++
	if r.failUpdateTokenOnce {
		r.failUpdateTokenOnce = false
		return nil, linkbiz.ErrPublicLinkTokenConflict
	}
	s, ok := r.sessions[id]
	if !ok {
		return nil, ErrAudioReviewSessionNotFound
	}
	for _, existing := range r.sessions {
		if existing.ID != id && existing.LinkToken == token {
			return nil, linkbiz.ErrPublicLinkTokenConflict
		}
	}
	delete(r.tokenToSession, s.LinkToken)
	s.LinkToken = token
	r.tokenToSession[token] = id
	cp := *s
	cp.ItemCount = len(r.items[id])
	return &cp, nil
}

func (r *fakeAudioReviewRepo) DeleteSession(_ context.Context, id uuid.UUID) error {
	r.deleteSessionCalls++
	s, ok := r.sessions[id]
	if !ok {
		return ErrAudioReviewSessionNotFound
	}
	delete(r.tokenToSession, s.LinkToken)
	for _, it := range r.items[id] {
		r.deleteFilesRequested = append(r.deleteFilesRequested, it.AudioPath)
	}
	delete(r.items, id)
	delete(r.sessions, id)
	return nil
}

func (r *fakeAudioReviewRepo) ListItems(_ context.Context, sessionID uuid.UUID) ([]*AudioReviewItem, error) {
	out := append([]*AudioReviewItem(nil), r.items[sessionID]...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, nil
}

func (r *fakeAudioReviewRepo) FindItem(_ context.Context, sessionID, itemID uuid.UUID) (*AudioReviewItem, error) {
	for _, it := range r.items[sessionID] {
		if it.ID == itemID {
			cp := *it
			return &cp, nil
		}
	}
	return nil, ErrAudioReviewItemNotFound
}

func (r *fakeAudioReviewRepo) UploadItem(_ context.Context, item *AudioReviewItem, content []byte) (*AudioReviewItem, error) {
	created := *item
	if created.ID == uuid.Nil {
		created.ID = uuid.New()
	}
	if created.CreatedAt.IsZero() {
		created.CreatedAt = time.Now().UTC()
	}
	r.items[created.SessionID] = append(r.items[created.SessionID], &created)
	r.itemContents[created.ID] = append([]byte(nil), content...)
	out := created
	return &out, nil
}

func (r *fakeAudioReviewRepo) UpdateItem(_ context.Context, item *AudioReviewItem) (*AudioReviewItem, error) {
	list := r.items[item.SessionID]
	for i, existing := range list {
		if existing.ID == item.ID {
			cp := *item
			list[i] = &cp
			out := cp
			return &out, nil
		}
	}
	return nil, ErrAudioReviewItemNotFound
}

func (r *fakeAudioReviewRepo) DeleteItems(_ context.Context, sessionID uuid.UUID, ids []uuid.UUID) ([]*AudioReviewItem, error) {
	idSet := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		idSet[id] = true
	}
	var deleted []*AudioReviewItem
	kept := make([]*AudioReviewItem, 0)
	for _, it := range r.items[sessionID] {
		if idSet[it.ID] {
			cp := *it
			deleted = append(deleted, &cp)
			r.deleteFilesRequested = append(r.deleteFilesRequested, it.AudioPath)
			continue
		}
		kept = append(kept, it)
	}
	r.items[sessionID] = kept
	return deleted, nil
}

func (r *fakeAudioReviewRepo) ListRegistrationEntries(_ context.Context, eventID uuid.UUID) ([]*RegistrationEntry, error) {
	out := make([]*RegistrationEntry, 0, len(r.regEntries[eventID]))
	for _, e := range r.regEntries[eventID] {
		cp := *e
		out = append(out, &cp)
	}
	return out, nil
}

func requireAudioReviewReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }

// testMP3 生成 frames 帧合法 MPEG1 Layer III 128kbps 44100Hz 静音帧。
func testMP3(frames int) []byte {
	frame := make([]byte, 417)
	frame[0], frame[1], frame[2], frame[3] = 0xFF, 0xFB, 0x90, 0x00
	out := make([]byte, 0, len(frame)*frames)
	for i := 0; i < frames; i++ {
		out = append(out, frame...)
	}
	return out
}

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9]{16,}$`)

type audioEnv struct {
	uc      *AudioReviewUsecase
	repo    *fakeAudioReviewRepo
	events  *fakeEventRepo
	eventID uuid.UUID
	adminID uuid.UUID
}

func newAudioEnv() *audioEnv {
	eventID := uuid.New()
	adminID := uuid.New()
	events := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{
		eventID: {ID: eventID, Name: "2027 音频核对赛事"},
	}}
	repo := newFakeAudioReviewRepo()
	return &audioEnv{
		uc:      NewAudioReviewUsecase(repo, events, nil),
		repo:    repo,
		events:  events,
		eventID: eventID,
		adminID: adminID,
	}
}

func (e *audioEnv) createUploadSession(t *testing.T) *AudioReviewSession {
	t.Helper()
	s, err := e.uc.CreateSession(context.Background(), &AudioReviewSession{
		Title:            "2027 音频核对批次",
		CreatedByAdminID: &e.adminID,
	})
	if err != nil {
		t.Fatalf("创建上传批次失败: %v", err)
	}
	return s
}

func (e *audioEnv) createRegistrationSession(t *testing.T) *AudioReviewSession {
	t.Helper()
	s, err := e.uc.CreateSession(context.Background(), &AudioReviewSession{
		Title:            "2027 赛事音频核对",
		Source:           SourceRegistration,
		EventID:          &e.eventID,
		CreatedByAdminID: &e.adminID,
	})
	if err != nil {
		t.Fatalf("创建赛事来源批次失败: %v", err)
	}
	return s
}

func TestCreateSession_ValidationAndTokenRetry(t *testing.T) {
	env := newAudioEnv()
	ctx := context.Background()

	// 默认 upload 来源，标题去空白，首次 token 冲突自动重试
	env.repo.failCreateTokenOnce = true
	cover := "  covers/a.png "
	s, err := env.uc.CreateSession(ctx, &AudioReviewSession{
		Title: " 2027 音频核对批次 ", CoverImagePath: &cover, CreatedByAdminID: &env.adminID,
	})
	if err != nil {
		t.Fatalf("创建批次失败: %v", err)
	}
	if s.Title != "2027 音频核对批次" {
		t.Fatalf("标题未去空白: %q", s.Title)
	}
	if s.Source != SourceUpload {
		t.Fatalf("来源应默认 upload，实际=%s", s.Source)
	}
	if s.CoverImagePath == nil || *s.CoverImagePath != "covers/a.png" {
		t.Fatalf("封面路径未归一化: %v", s.CoverImagePath)
	}
	if s.LinkID == uuid.Nil || !tokenPattern.MatchString(s.LinkToken) || s.LinkStatus != linkbiz.StatusActive {
		t.Fatalf("关联链接异常: %+v", s)
	}
	if env.repo.createCalls != 2 {
		t.Fatalf("token 冲突应重试一次，createCalls=%d", env.repo.createCalls)
	}

	// registration 来源必须提供存在的赛事
	_, err = env.uc.CreateSession(ctx, &AudioReviewSession{Title: "赛事核对", Source: SourceRegistration})
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_PARAMETER.String())
	_, err = env.uc.CreateSession(ctx, &AudioReviewSession{
		Title: "赛事核对", Source: SourceRegistration, EventID: ptrUUID(uuid.New()),
	})
	requireAudioReviewReason(t, err, errors.Reason(eventbiz.ErrEventNotFound))

	regSess, err := env.uc.CreateSession(ctx, &AudioReviewSession{
		Title: "赛事核对", Source: SourceRegistration, EventID: &env.eventID,
	})
	if err != nil {
		t.Fatalf("创建赛事来源会话失败: %v", err)
	}
	if regSess.Source != SourceRegistration || regSess.EventID == nil || *regSess.EventID != env.eventID {
		t.Fatalf("赛事来源会话异常: %+v", regSess)
	}

	// upload 来源可选关联赛事，但赛事必须存在
	uploadWithEvent, err := env.uc.CreateSession(ctx, &AudioReviewSession{
		Title: "关联赛事批次", EventID: &env.eventID,
	})
	if err != nil || uploadWithEvent.Source != SourceUpload || uploadWithEvent.EventID == nil {
		t.Fatalf("upload 来源关联赛事失败: %+v err=%v", uploadWithEvent, err)
	}
	_, err = env.uc.CreateSession(ctx, &AudioReviewSession{Title: "x", EventID: ptrUUID(uuid.New())})
	requireAudioReviewReason(t, err, errors.Reason(eventbiz.ErrEventNotFound))

	// 参数校验
	for _, tc := range []struct {
		name string
		in   *AudioReviewSession
	}{
		{name: "空请求", in: nil},
		{name: "空标题", in: &AudioReviewSession{Title: "  "}},
		{name: "非法来源", in: &AudioReviewSession{Title: "批次", Source: "other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.uc.CreateSession(ctx, tc.in)
			requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_PARAMETER.String())
		})
	}
}

func ptrUUID(id uuid.UUID) *uuid.UUID { return &id }

func TestParseAudioFilename(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		group   string
		entryNo string
		player  string
		program string
	}{
		{
			name: "标准四段", in: "U11-A5-刘子涵-《卜卦》.mp3",
			group: "U11", entryNo: "A5", player: "刘子涵", program: "卜卦",
		},
		{
			name: "全角连字符与节目名含连字符", in: "U11－A5－刘子涵－《卜卦-下》.MP3",
			group: "U11", entryNo: "A5", player: "刘子涵", program: "卜卦-下",
		},
		{
			name: "长破折号与多余空白", in: " U13 — B2 — 李四 — 《节目》 .mp3",
			group: "U13", entryNo: "B2", player: "李四", program: "节目",
		},
		{
			name: "段数不足四段整段作为姓名", in: "07-张三.mp3",
			group: "", entryNo: "", player: "07-张三", program: "",
		},
		{
			name: "无分隔符文件名", in: "  春闺梦.mp3 ",
			group: "", entryNo: "", player: "春闺梦", program: "",
		},
		{
			name: "空节目名", in: "U11-A1-张三-.mp3",
			group: "U11", entryNo: "A1", player: "张三", program: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			group, entryNo, player, program := parseAudioFilename(tc.in)
			got := []string{deref(group), deref(entryNo), deref(player), deref(program)}
			want := []string{tc.group, tc.entryNo, tc.player, tc.program}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("解析 %q 第 %d 段期望 %q，实际 %q（all=%v）", tc.in, i, want[i], got[i], got)
				}
			}
		})
	}
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func TestUploadItem_ParseSortAndValidation(t *testing.T) {
	env := newAudioEnv()
	ctx := context.Background()
	sess := env.createUploadSession(t)
	mp3 := testMP3(2)

	first, err := env.uc.UploadItem(ctx, &UploadItemInput{
		SessionID: sess.ID, OriginalName: "U11-A5-刘子涵-《卜卦》.mp3", Data: mp3,
	})
	if err != nil {
		t.Fatalf("上传条目失败: %v", err)
	}
	if first.SessionID != sess.ID || first.OriginalFilename != "U11-A5-刘子涵-《卜卦》.mp3" {
		t.Fatalf("条目基本信息异常: %+v", first)
	}
	if deref(first.GroupName) != "U11" || deref(first.EntryNo) != "A5" ||
		deref(first.PlayerName) != "刘子涵" || deref(first.ProgramName) != "卜卦" {
		t.Fatalf("条目解析字段异常: %+v", first)
	}
	if first.SortOrder != 0 {
		t.Fatalf("首个条目 sort_order 应为 0，实际=%d", first.SortOrder)
	}
	wantPrefix := "audio-review/" + sess.ID.String() + "/"
	if !strings.HasPrefix(first.AudioPath, wantPrefix) || !strings.HasSuffix(first.AudioPath, ".mp3") {
		t.Fatalf("音频路径异常: %s（期望前缀 %s）", first.AudioPath, wantPrefix)
	}
	if !bytes.Equal(env.repo.itemContents[first.ID], mp3) {
		t.Fatal("落盘内容与原文件不一致")
	}

	second, err := env.uc.UploadItem(ctx, &UploadItemInput{
		SessionID: sess.ID, OriginalName: "../../evil/U11-A6-王五-《节目》.mp3", Data: mp3,
	})
	if err != nil {
		t.Fatalf("上传第二个条目失败: %v", err)
	}
	if second.SortOrder != 1 {
		t.Fatalf("第二个条目 sort_order 应为 1，实际=%d", second.SortOrder)
	}
	if strings.Contains(second.OriginalFilename, "/") || second.OriginalFilename != "U11-A6-王五-《节目》.mp3" {
		t.Fatalf("原始文件名未做 basename 清理: %q", second.OriginalFilename)
	}

	// 文件校验
	invalidCases := []struct {
		name string
		in   *UploadItemInput
	}{
		{name: "空输入", in: nil},
		{name: "非法内容", in: &UploadItemInput{SessionID: sess.ID, OriginalName: "a.mp3", Data: []byte("not mp3")}},
		{name: "扩展名错误", in: &UploadItemInput{SessionID: sess.ID, OriginalName: "a.wav", Data: mp3}},
		{name: "超过四分钟", in: &UploadItemInput{SessionID: sess.ID, OriginalName: "long.mp3", Data: testMP3(9300)}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.uc.UploadItem(ctx, tc.in)
			if tc.in == nil {
				requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_PARAMETER.String())
				return
			}
			requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_FILE.String())
		})
	}

	// 会话不存在
	_, err = env.uc.UploadItem(ctx, &UploadItemInput{SessionID: uuid.New(), OriginalName: "a.mp3", Data: mp3})
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())

	// registration 来源不允许写条目
	regSess := env.createRegistrationSession(t)
	_, err = env.uc.UploadItem(ctx, &UploadItemInput{SessionID: regSess.ID, OriginalName: "a.mp3", Data: mp3})
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_ITEMS_NOT_SUPPORTED.String())
}

func TestUpdateDeleteAndBatchDeleteItems(t *testing.T) {
	env := newAudioEnv()
	ctx := context.Background()
	sess := env.createUploadSession(t)
	items := make([]*AudioReviewItem, 0, 4)
	for i := 0; i < 4; i++ {
		it, err := env.uc.UploadItem(ctx, &UploadItemInput{
			SessionID: sess.ID, OriginalName: "U11-A" + string(rune('1'+i)) + "-选手" + string(rune('一'+i)) + "-节目.mp3", Data: testMP3(1),
		})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, it)
	}

	// 局部更新：仅更新姓名并清空节目名，其余字段保持不变
	updated, err := env.uc.UpdateItem(ctx, sess.ID, items[0].ID, &ItemUpdate{
		PlayerName:  strPtr(" 新姓名 "),
		ProgramName: strPtr(""),
	})
	if err != nil {
		t.Fatalf("更新条目失败: %v", err)
	}
	if deref(updated.PlayerName) != "新姓名" || updated.ProgramName != nil {
		t.Fatalf("更新字段异常: %+v", updated)
	}
	if deref(updated.GroupName) != "U11" || updated.EntryNo == nil || updated.OriginalFilename != items[0].OriginalFilename {
		t.Fatalf("未提交字段不应变化: %+v", updated)
	}
	_, err = env.uc.UpdateItem(ctx, sess.ID, uuid.New(), &ItemUpdate{PlayerName: strPtr("x")})
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_ITEM_NOT_FOUND.String())
	_, err = env.uc.UpdateItem(ctx, uuid.New(), items[0].ID, &ItemUpdate{PlayerName: strPtr("x")})
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())

	regSess := env.createRegistrationSession(t)
	_, err = env.uc.UpdateItem(ctx, regSess.ID, items[0].ID, &ItemUpdate{PlayerName: strPtr("x")})
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_ITEMS_NOT_SUPPORTED.String())

	// 单条删除
	if err := env.uc.DeleteItem(ctx, sess.ID, items[0].ID); err != nil {
		t.Fatalf("删除条目失败: %v", err)
	}
	if _, err := env.repo.FindItem(ctx, sess.ID, items[0].ID); err != ErrAudioReviewItemNotFound {
		t.Fatalf("删除后条目应不存在: %v", err)
	}
	err = env.uc.DeleteItem(ctx, sess.ID, items[0].ID)
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_ITEM_NOT_FOUND.String())

	// 批量删除校验与执行
	_, err = env.uc.BatchDeleteItems(ctx, sess.ID, nil)
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_PARAMETER.String())
	tooMany := make([]uuid.UUID, 501)
	for i := range tooMany {
		tooMany[i] = uuid.New()
	}
	_, err = env.uc.BatchDeleteItems(ctx, sess.ID, tooMany)
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_INVALID_AUDIO_REVIEW_PARAMETER.String())
	_, err = env.uc.BatchDeleteItems(ctx, uuid.New(), []uuid.UUID{items[1].ID})
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())

	deleted, err := env.uc.BatchDeleteItems(ctx, sess.ID, []uuid.UUID{items[1].ID, items[2].ID, uuid.New()})
	if err != nil {
		t.Fatalf("批量删除失败: %v", err)
	}
	if deleted != 2 {
		t.Fatalf("批量删除应删除 2 条，实际=%d", deleted)
	}
	left, err := env.uc.ListItems(ctx, sess.ID)
	if err != nil || len(left) != 1 || left[0].ID != items[3].ID {
		t.Fatalf("剩余条目异常: %+v err=%v", left, err)
	}
}

func TestRegenerateTokenAndDeleteSession(t *testing.T) {
	env := newAudioEnv()
	ctx := context.Background()
	sess := env.createUploadSession(t)
	oldToken := sess.LinkToken

	env.repo.failUpdateTokenOnce = true
	updated, err := env.uc.RegenerateToken(ctx, sess.ID)
	if err != nil {
		t.Fatalf("重新生成 token 失败: %v", err)
	}
	if updated.LinkToken == oldToken || !tokenPattern.MatchString(updated.LinkToken) {
		t.Fatalf("新 token 异常: %q", updated.LinkToken)
	}
	if env.repo.updateTokenCalls != 2 {
		t.Fatalf("token 冲突应重试一次，updateTokenCalls=%d", env.repo.updateTokenCalls)
	}
	_, err = env.uc.GetH5AudioReview(ctx, oldToken, "")
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())
	if _, err := env.uc.GetH5AudioReview(ctx, updated.LinkToken, ""); err != nil {
		t.Fatalf("新 token 应可访问: %v", err)
	}

	_, err = env.uc.RegenerateToken(ctx, uuid.New())
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())

	if err := env.uc.DeleteSession(ctx, sess.ID); err != nil {
		t.Fatalf("删除会话失败: %v", err)
	}
	_, err = env.uc.GetSession(ctx, sess.ID)
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())
	_, err = env.uc.GetH5AudioReview(ctx, updated.LinkToken, "")
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())
	err = env.uc.DeleteSession(ctx, sess.ID)
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())
}

func TestH5AudioReview_UploadSource(t *testing.T) {
	env := newAudioEnv()
	ctx := context.Background()
	sess := env.createUploadSession(t)
	for _, name := range []string{
		"U11-A10-王五-《节目十》.mp3",
		"U11-A2-李四-《节目二》.mp3",
		"U11-A1-张三-《节目一》.mp3",
		"U13-B1-赵六-《节目三》.mp3",
	} {
		if _, err := env.uc.UploadItem(ctx, &UploadItemInput{
			SessionID: sess.ID, OriginalName: name, Data: testMP3(1),
		}); err != nil {
			t.Fatalf("上传 %s 失败: %v", name, err)
		}
	}

	res, err := env.uc.GetH5AudioReview(ctx, sess.LinkToken, "")
	if err != nil {
		t.Fatalf("H5 列表查询失败: %v", err)
	}
	if res.EventName != "2027 音频核对批次" {
		t.Fatalf("event_name 异常: %q", res.EventName)
	}
	if len(res.Entries) != 4 {
		t.Fatalf("条目数应为 4，实际=%d", len(res.Entries))
	}
	wantOrder := []string{
		"U11-A1-张三-《节目一》.mp3",
		"U11-A2-李四-《节目二》.mp3",
		"U11-A10-王五-《节目十》.mp3",
		"U13-B1-赵六-《节目三》.mp3",
	}
	for i, want := range wantOrder {
		if res.Entries[i].OriginalFilename != want {
			t.Fatalf("自然排序第 %d 位期望 %q，实际 %q", i, want, res.Entries[i].OriginalFilename)
		}
	}
	if res.Entries[0].PlayerName != "张三" || res.Entries[0].ProgramName != "节目一" {
		t.Fatalf("条目字段异常: %+v", res.Entries[0])
	}
	if !strings.HasPrefix(res.Entries[0].AudioURL, "/static/audio-review/"+sess.ID.String()+"/") {
		t.Fatalf("音频 URL 异常: %s", res.Entries[0].AudioURL)
	}
	if res.Entries[0].UpdatedAt.IsZero() {
		t.Fatal("条目更新时间未返回")
	}

	// keyword 匹配姓名、节目名、原始文件名
	for _, tc := range []struct {
		keyword string
		want    int
		name    string
	}{
		{keyword: "节目十", want: 1, name: "匹配节目名"},
		{keyword: "王五", want: 1, name: "匹配姓名"},
		{keyword: "U11-A10", want: 1, name: "匹配原始文件名"},
		{keyword: "不存在", want: 0, name: "无匹配"},
	} {
		res, err := env.uc.GetH5AudioReview(ctx, sess.LinkToken, tc.keyword)
		if err != nil {
			t.Fatalf("%s 查询失败: %v", tc.name, err)
		}
		if len(res.Entries) != tc.want {
			t.Fatalf("%s：期望 %d 条，实际 %d", tc.name, tc.want, len(res.Entries))
		}
	}

	// 链接停用
	env.repo.sessions[sess.ID].LinkStatus = linkbiz.StatusDisabled
	_, err = env.uc.GetH5AudioReview(ctx, sess.LinkToken, "")
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_LINK_DISABLED.String())

	// token 不存在 / 空 token
	_, err = env.uc.GetH5AudioReview(ctx, "missingtoken123456", "")
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())
	_, err = env.uc.GetH5AudioReview(ctx, "  ", "")
	requireAudioReviewReason(t, err, audioreviewv1.ErrorReason_AUDIO_REVIEW_SESSION_NOT_FOUND.String())
}

func TestH5AudioReview_RegistrationSource(t *testing.T) {
	env := newAudioEnv()
	ctx := context.Background()
	sess := env.createRegistrationSession(t)

	t1 := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	t2 := time.Now().UTC().Truncate(time.Second)
	env.repo.regEntries[env.eventID] = []*RegistrationEntry{
		{PlayerName: "张三", ProgramName: strPtr("春闺梦"), AudioPath: "materials/e/p/a1.mp3", UpdatedAt: t1},
		{PlayerName: "李四", ProgramName: strPtr("节目二"), AudioPath: "materials/e/p/a2.mp3", UpdatedAt: t2},
	}

	res, err := env.uc.GetH5AudioReview(ctx, sess.LinkToken, "")
	if err != nil {
		t.Fatalf("赛事来源 H5 查询失败: %v", err)
	}
	if res.EventName != "2027 音频核对赛事" {
		t.Fatalf("event_name 应取赛事名称，实际=%q", res.EventName)
	}
	if len(res.Entries) != 2 {
		t.Fatalf("条目数应为 2，实际=%d", len(res.Entries))
	}
	// 按最近更新时间倒序
	if res.Entries[0].PlayerName != "李四" || res.Entries[1].PlayerName != "张三" {
		t.Fatalf("排序异常: %+v", res.Entries)
	}
	if res.Entries[0].OriginalFilename != "" {
		t.Fatalf("赛事报名来源不应返回原始文件名: %q", res.Entries[0].OriginalFilename)
	}
	if res.Entries[1].ProgramName != "春闺梦" || res.Entries[1].AudioURL != "/static/materials/e/p/a1.mp3" {
		t.Fatalf("条目字段异常: %+v", res.Entries[1])
	}
	if !res.Entries[0].UpdatedAt.Equal(t2) {
		t.Fatalf("updated_at 异常: %v", res.Entries[0].UpdatedAt)
	}

	// keyword 只按选手姓名搜索
	res, err = env.uc.GetH5AudioReview(ctx, sess.LinkToken, "张")
	if err != nil || len(res.Entries) != 1 || res.Entries[0].PlayerName != "张三" {
		t.Fatalf("按姓名搜索异常: %+v err=%v", res.Entries, err)
	}
	res, err = env.uc.GetH5AudioReview(ctx, sess.LinkToken, "节目二")
	if err != nil || len(res.Entries) != 0 {
		t.Fatalf("赛事来源 keyword 不应匹配节目名: %+v err=%v", res.Entries, err)
	}
}
