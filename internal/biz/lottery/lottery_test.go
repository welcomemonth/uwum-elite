package lottery

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	lotteryv1 "github.com/welcomemonth/uwum-elite/api/lottery/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

type fakeEventRepo struct{ items map[uuid.UUID]*eventbiz.Event }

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
func (r *fakePlayerRepo) FindByIDCardHash(_ context.Context, hash string) (*playerbiz.Player, error) {
	for _, p := range r.items {
		if p.IDCardHash != nil && *p.IDCardHash == hash {
			cp := *p
			return &cp, nil
		}
	}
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

type fakeRegRepo struct{ items []*regbiz.Registration }

func (r *fakeRegRepo) FindByID(_ context.Context, id uuid.UUID) (*regbiz.Registration, error) {
	for _, reg := range r.items {
		if reg.ID == id {
			cp := *reg
			return &cp, nil
		}
	}
	return nil, regbiz.ErrRegistrationNotFound
}
func (r *fakeRegRepo) ListRegistrations(context.Context, ...biz.ListOption) ([]*regbiz.Registration, error) {
	out := make([]*regbiz.Registration, 0, len(r.items))
	for _, reg := range r.items {
		cp := *reg
		out = append(out, &cp)
	}
	return out, nil
}
func (r *fakeRegRepo) CreateRegistration(context.Context, *regbiz.Registration) (*regbiz.Registration, error) {
	return nil, nil
}
func (r *fakeRegRepo) ConfirmRegistration(context.Context, uuid.UUID, time.Time) (*regbiz.Registration, error) {
	return nil, nil
}
func (r *fakeRegRepo) CancelRegistration(context.Context, uuid.UUID, time.Time) (*regbiz.Registration, bool, error) {
	return nil, false, nil
}
func (r *fakeRegRepo) WithdrawRegistration(context.Context, uuid.UUID, time.Time) (*regbiz.Registration, bool, error) {
	return nil, false, nil
}

type fakeLotteryRepo struct {
	items         map[uuid.UUID]*LotterySession
	createCalls   int
	updateCalls   int
	deleteCalls   int
	drawCalls     int
	autoDrawCalls int
	autoDrawErr   error
}

func newFakeLotteryRepo() *fakeLotteryRepo {
	return &fakeLotteryRepo{items: make(map[uuid.UUID]*LotterySession)}
}

func cloneSession(s *LotterySession) *LotterySession {
	cp := *s
	cp.Groups = make([]*LotteryGroup, 0, len(s.Groups))
	for _, g := range s.Groups {
		gc := *g
		cp.Groups = append(cp.Groups, &gc)
	}
	cp.Entries = make([]*LotteryEntry, 0, len(s.Entries))
	for _, e := range s.Entries {
		ec := *e
		cp.Entries = append(cp.Entries, &ec)
	}
	return &cp
}

func (r *fakeLotteryRepo) FindSessionByID(_ context.Context, id uuid.UUID) (*LotterySession, error) {
	s, ok := r.items[id]
	if !ok {
		return nil, ErrLotterySessionNotFound
	}
	return cloneSession(s), nil
}

func (r *fakeLotteryRepo) ListSessions(context.Context, ...biz.ListOption) ([]*LotterySession, error) {
	out := make([]*LotterySession, 0, len(r.items))
	for _, s := range r.items {
		out = append(out, cloneSession(s))
	}
	return out, nil
}

func (r *fakeLotteryRepo) CreateSession(_ context.Context, s *LotterySession) (*LotterySession, error) {
	r.createCalls++
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	if s.LinkID == uuid.Nil {
		s.LinkID = uuid.New()
	}
	now := time.Now()
	s.CreatedAt = now
	s.UpdatedAt = now
	for _, g := range s.Groups {
		if g.ID == uuid.Nil {
			g.ID = uuid.New()
		}
		g.SessionID = s.ID
	}
	for _, e := range s.Entries {
		if e.ID == uuid.Nil {
			e.ID = uuid.New()
		}
		e.SessionID = s.ID
	}
	r.items[s.ID] = cloneSession(s)
	return cloneSession(s), nil
}

func (r *fakeLotteryRepo) UpdateSession(_ context.Context, s *LotterySession) (*LotterySession, error) {
	r.updateCalls++
	if _, ok := r.items[s.ID]; !ok {
		return nil, ErrLotterySessionNotFound
	}
	r.items[s.ID] = cloneSession(s)
	return cloneSession(s), nil
}

func (r *fakeLotteryRepo) DeleteSession(_ context.Context, id uuid.UUID) error {
	if _, ok := r.items[id]; !ok {
		return ErrLotterySessionNotFound
	}
	r.deleteCalls++
	delete(r.items, id)
	return nil
}

func (r *fakeLotteryRepo) DrawEntry(_ context.Context, sessionID, entryID uuid.UUID, letter *string, drawnByUserID, drawnByIdentityID *uuid.UUID, now time.Time) (*LotteryEntry, error) {
	r.drawCalls++
	s, ok := r.items[sessionID]
	if !ok {
		return nil, ErrLotterySessionNotFound
	}
	for _, e := range s.Entries {
		if e.ID != entryID {
			continue
		}
		if e.SlotNo != nil {
			return nil, ErrLotteryEntryAlreadyDrawn
		}
		if letter == nil {
			if len(s.Groups) == 0 {
				return nil, ErrLotteryGroupNotFound
			}
			letter = &s.Groups[0].Letter
		}
		slot := 1
		for _, other := range s.Entries {
			if other.SlotNo != nil && other.GroupLetter != nil && *other.GroupLetter == *letter {
				slot++
			}
		}
		e.GroupLetter = letter
		e.SlotNo = &slot
		e.DrawnAt = &now
		e.DrawnByUserID = drawnByUserID
		e.DrawnByIdentityID = drawnByIdentityID
		cp := *e
		return &cp, nil
	}
	return nil, ErrLotteryEntryNotFound
}

func (r *fakeLotteryRepo) FindSessionByToken(_ context.Context, token string) (*LotterySession, error) {
	for _, s := range r.items {
		if s.LinkToken == token {
			return cloneSession(s), nil
		}
	}
	return nil, ErrLotterySessionNotFound
}

func (r *fakeLotteryRepo) ListDueAutoDrawSessions(_ context.Context, now time.Time, limit int) ([]*LotterySession, error) {
	out := make([]*LotterySession, 0)
	for _, s := range r.items {
		if s.EndAt == nil || s.EndAt.After(now) {
			continue
		}
		undrawn := false
		for _, e := range s.Entries {
			if e.SlotNo == nil {
				undrawn = true
				break
			}
		}
		if !undrawn {
			continue
		}
		out = append(out, cloneSession(s))
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *fakeLotteryRepo) AutoDraw(_ context.Context, sessionID uuid.UUID, now time.Time) ([]*LotteryEntry, error) {
	r.autoDrawCalls++
	if r.autoDrawErr != nil {
		return nil, r.autoDrawErr
	}
	s, ok := r.items[sessionID]
	if !ok {
		return nil, ErrLotterySessionNotFound
	}
	out := make([]*LotteryEntry, 0, len(s.Entries))
	for _, e := range s.Entries {
		if e.SlotNo == nil && len(s.Groups) > 0 {
			letter := s.Groups[0].Letter
			slot := 1
			for _, other := range s.Entries {
				if other.SlotNo != nil && other.GroupLetter != nil && *other.GroupLetter == letter {
					slot++
				}
			}
			e.GroupLetter = &letter
			e.SlotNo = &slot
			e.DrawnAt = &now
			e.AutoDrawn = true
		}
		cp := *e
		out = append(out, &cp)
	}
	return out, nil
}

func requireLotteryReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }

type fixture struct {
	events  *fakeEventRepo
	players *fakePlayerRepo
	regs    *fakeRegRepo
	repo    *fakeLotteryRepo
	uc      *LotterySessionUsecase
	p1, p2  uuid.UUID
	eventID uuid.UUID
}

func newFixture() *fixture {
	f := &fixture{
		events:  &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{}},
		players: &fakePlayerRepo{items: map[uuid.UUID]*playerbiz.Player{}},
		regs:    &fakeRegRepo{},
		repo:    newFakeLotteryRepo(),
	}
	f.eventID = uuid.New()
	f.events.items[f.eventID] = &eventbiz.Event{ID: f.eventID, Name: "2027 国舞菁英", Status: eventbiz.EventStatusRegClosed}
	f.p1 = uuid.New()
	f.p2 = uuid.New()
	f.players.items[f.p1] = &playerbiz.Player{ID: f.p1, PlayerNo: "no80001", Name: "张三"}
	f.players.items[f.p2] = &playerbiz.Player{ID: f.p2, PlayerNo: "no80002", Name: "李四"}
	f.uc = NewLotterySessionUsecase(f.repo, f.events, f.regs, f.players, nil)
	return f
}

var linkTokenPattern = regexp.MustCompile(`^[A-Za-z0-9]{16,}$`)

func TestCreateLotterySession_ExcelSource(t *testing.T) {
	f := newFixture()
	adminID := uuid.New()
	got, err := f.uc.CreateLotterySession(context.Background(), &LotterySession{
		Source:           SourceExcel,
		EventName:        " 独立抽签 ",
		CompetitionVenue: strPtr("上海国际舞蹈中心"),
		CreatedByAdminID: &adminID,
		Groups: []*LotteryGroup{
			{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5},
		},
		Entries: []*LotteryEntry{
			{PlayerID: f.p1, Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "张三"},
			{PlayerID: f.p2, Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "李四"},
		},
	})
	if err != nil {
		t.Fatalf("创建抽签会话失败: %v", err)
	}
	if got.ID == uuid.Nil || got.LinkID == uuid.Nil {
		t.Fatalf("主键/link_id 未生成: %+v", got)
	}
	if !linkTokenPattern.MatchString(got.LinkToken) {
		t.Fatalf("link_token 应为 16 位以上字母数字，实际=%q", got.LinkToken)
	}
	if got.EventName != "独立抽签" || got.Source != SourceExcel {
		t.Fatalf("会话字段异常: name=%q source=%s", got.EventName, got.Source)
	}
	if got.RemindBeforeMinutes != 120 {
		t.Fatalf("未传提醒分钟数应默认 120，实际=%d", got.RemindBeforeMinutes)
	}
	if len(got.Groups) != 1 || len(got.Entries) != 2 {
		t.Fatalf("分组/条目数量异常: groups=%d entries=%d", len(got.Groups), len(got.Entries))
	}
}

func TestCreateLotterySession_Validation(t *testing.T) {
	validGroup := func() []*LotteryGroup {
		return []*LotteryGroup{{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5}}
	}
	validEntry := func() []*LotteryEntry {
		return []*LotteryEntry{{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "x"}}
	}
	f := newFixture()
	past := time.Now().Add(-time.Hour).UTC()
	future := time.Now().Add(time.Hour).UTC()
	cases := []struct {
		name string
		in   *LotterySession
	}{
		{name: "空请求", in: nil},
		{name: "非法来源", in: &LotterySession{Source: "manual", EventName: "x", Groups: validGroup(), Entries: validEntry()}},
		{name: "空名称", in: &LotterySession{Source: SourceExcel, Groups: validGroup(), Entries: validEntry()}},
		{name: "无分组", in: &LotterySession{Source: SourceExcel, EventName: "x", Entries: validEntry()}},
		{name: "分组 size 非正", in: &LotterySession{Source: SourceExcel, EventName: "x", Groups: []*LotteryGroup{{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 0}}, Entries: validEntry()}},
		{name: "分组非法舞种", in: &LotterySession{Source: SourceExcel, EventName: "x", Groups: []*LotteryGroup{{Genre: "ballet", AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5}}, Entries: validEntry()}},
		{name: "分组缺字母", in: &LotterySession{Source: SourceExcel, EventName: "x", Groups: []*LotteryGroup{{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: " ", Size: 5}}, Entries: validEntry()}},
		{name: "分组重复", in: &LotterySession{Source: SourceExcel, EventName: "x", Groups: []*LotteryGroup{
			{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5},
			{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "a", Size: 5},
		}, Entries: validEntry()}},
		{name: "excel 无条目", in: &LotterySession{Source: SourceExcel, EventName: "x", Groups: validGroup()}},
		{name: "条目缺选手", in: &LotterySession{Source: SourceExcel, EventName: "x", Groups: validGroup(), Entries: []*LotteryEntry{{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "x"}}}},
		{name: "条目空名称", in: &LotterySession{Source: SourceExcel, EventName: "x", Groups: validGroup(), Entries: []*LotteryEntry{{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: " "}}}},
		{name: "条目无匹配分组", in: &LotterySession{Source: SourceExcel, EventName: "x", Groups: validGroup(), Entries: []*LotteryEntry{{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeFolk, AgeGroup: eventbiz.LevelU11, NameSnapshot: "x"}}}},
		{name: "条目重复", in: &LotterySession{Source: SourceExcel, EventName: "x", Groups: validGroup(), Entries: []*LotteryEntry{
			{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "x"},
			{PlayerID: uuid.New(), Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "y"},
		}}},
		{name: "结束早于开始", in: &LotterySession{Source: SourceExcel, EventName: "x", StartAt: &future, EndAt: &past, Groups: validGroup(), Entries: validEntry()}},
		{name: "负提醒分钟", in: &LotterySession{Source: SourceExcel, EventName: "x", RemindBeforeMinutes: -1, Groups: validGroup(), Entries: validEntry()}},
		{name: "event 来源缺赛事", in: &LotterySession{Source: SourceEvent, EventName: "x", Groups: validGroup()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 修正条目玩家为 fixture 中存在的选手，避免先因选手不存在报错
			if tc.in != nil {
				for _, e := range tc.in.Entries {
					if e.PlayerID != uuid.Nil {
						e.PlayerID = f.p1
					}
				}
			}
			_, err := f.uc.CreateLotterySession(context.Background(), tc.in)
			// 条目重复用例可能先命中重复校验，仍属于参数错误
			requireLotteryReason(t, err, lotteryv1.ErrorReason_INVALID_LOTTERY_SESSION_PARAMETER.String())
		})
	}
}

func TestCreateLotterySession_EventSource(t *testing.T) {
	f := newFixture()
	phone := "13800138000"
	f.regs.items = []*regbiz.Registration{
		{ID: uuid.New(), EventID: f.eventID, PlayerID: f.p1, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical, Status: regbiz.StatusActive, ContactPhone: &phone},
		{ID: uuid.New(), EventID: f.eventID, PlayerID: f.p2, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical, Status: regbiz.StatusCanceled},
	}
	got, err := f.uc.CreateLotterySession(context.Background(), &LotterySession{
		Source:  SourceEvent,
		EventID: &f.eventID,
		Groups:  []*LotteryGroup{{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5}},
	})
	if err != nil {
		t.Fatalf("赛事来源创建抽签失败: %v", err)
	}
	if got.EventName != "2027 国舞菁英" {
		t.Fatalf("空赛事名应回填赛事名称，实际=%q", got.EventName)
	}
	if len(got.Entries) != 1 {
		t.Fatalf("应只取 active 报名生成 1 条条目，实际=%d", len(got.Entries))
	}
	e := got.Entries[0]
	if e.PlayerID != f.p1 || e.RegistrationID == nil || e.NameSnapshot != "张三" || e.ContactPhone == nil || *e.ContactPhone != phone {
		t.Fatalf("条目快照异常: %+v", e)
	}
	if e.AgeGroup != eventbiz.LevelU11 || e.Genre != eventbiz.DanceTypeClassical {
		t.Fatalf("条目组别/舞种异常: %s/%s", e.AgeGroup, e.Genre)
	}

	// 赛事不存在
	missing := uuid.New()
	_, err = f.uc.CreateLotterySession(context.Background(), &LotterySession{
		Source: SourceEvent, EventID: &missing, EventName: "x",
		Groups: []*LotteryGroup{{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5}},
	})
	requireLotteryReason(t, err, eventbiz.ErrEventNotFound.Reason)
}

func TestUpdateAndDeleteLotterySession(t *testing.T) {
	f := newFixture()
	created, err := f.uc.CreateLotterySession(context.Background(), &LotterySession{
		Source: SourceExcel, EventName: "抽签",
		Groups:  []*LotteryGroup{{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5}},
		Entries: []*LotteryEntry{{PlayerID: f.p1, Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "张三"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	updated, err := f.uc.UpdateLotterySessionSettings(context.Background(), &LotterySession{
		ID:                  created.ID,
		LinkID:              uuid.New(),  // 不可改
		EventName:           "被篡改",       // 不可改
		Source:              SourceEvent, // 不可改
		RemindBeforeMinutes: 60,
		StartAt:             &now,
		CompetitionVenue:    strPtr("新场馆"),
	})
	if err != nil {
		t.Fatalf("更新设置失败: %v", err)
	}
	if updated.RemindBeforeMinutes != 60 || updated.CompetitionVenue == nil || *updated.CompetitionVenue != "新场馆" {
		t.Fatalf("设置未更新: %+v", updated)
	}
	if updated.LinkID != created.LinkID || updated.EventName != created.EventName || updated.Source != created.Source {
		t.Fatalf("不可变字段被改写: %+v", updated)
	}
	// 非法设置
	_, err = f.uc.UpdateLotterySessionSettings(context.Background(), &LotterySession{ID: created.ID, RemindBeforeMinutes: -1})
	requireLotteryReason(t, err, lotteryv1.ErrorReason_INVALID_LOTTERY_SESSION_PARAMETER.String())

	// 删除
	if err := f.uc.DeleteLotterySession(context.Background(), created.ID); err != nil {
		t.Fatalf("删除抽签失败: %v", err)
	}
	if f.repo.deleteCalls != 1 {
		t.Fatalf("应调用一次删除，实际=%d", f.repo.deleteCalls)
	}
	_, err = f.uc.GetLotterySession(context.Background(), created.ID)
	requireLotteryReason(t, err, lotteryv1.ErrorReason_LOTTERY_SESSION_NOT_FOUND.String())
	if err := f.uc.DeleteLotterySession(context.Background(), created.ID); err == nil {
		t.Fatal("重复删除应失败")
	}
}

func TestDrawAndAutoDraw(t *testing.T) {
	f := newFixture()
	created, err := f.uc.CreateLotterySession(context.Background(), &LotterySession{
		Source: SourceExcel, EventName: "抽签",
		Groups: []*LotteryGroup{{Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 2}},
		Entries: []*LotteryEntry{
			{PlayerID: f.p1, Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "张三"},
			{PlayerID: f.p2, Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "李四"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	entryID := created.Entries[0].ID
	userID := uuid.New()
	got, err := f.uc.DrawEntry(context.Background(), created.ID, entryID, strPtr("A"), &userID, nil)
	if err != nil {
		t.Fatalf("手动抽签失败: %v", err)
	}
	if got.SlotNo == nil || *got.SlotNo != 1 || got.GroupLetter == nil || *got.GroupLetter != "A" || got.DrawnAt == nil {
		t.Fatalf("抽签结果异常: %+v", got)
	}
	// 重复抽签被拒绝
	_, err = f.uc.DrawEntry(context.Background(), created.ID, entryID, strPtr("A"), nil, nil)
	requireLotteryReason(t, err, lotteryv1.ErrorReason_LOTTERY_ENTRY_ALREADY_DRAWN.String())

	// 自动分配剩余未抽条目
	entries, err := f.uc.AutoDraw(context.Background(), created.ID)
	if err != nil {
		t.Fatalf("自动分配失败: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("应返回全部条目，实际=%d", len(entries))
	}
	for _, e := range entries {
		if e.SlotNo == nil || e.DrawnAt == nil {
			t.Fatalf("自动分配后条目应已分配槽位: %+v", e)
		}
	}
	// 不存在
	_, err = f.uc.DrawEntry(context.Background(), uuid.New(), uuid.New(), nil, nil, nil)
	requireLotteryReason(t, err, lotteryv1.ErrorReason_LOTTERY_SESSION_NOT_FOUND.String())
	_, err = f.uc.AutoDraw(context.Background(), uuid.New())
	requireLotteryReason(t, err, lotteryv1.ErrorReason_LOTTERY_SESSION_NOT_FOUND.String())
}

var _ LotterySessionRepo = (*fakeLotteryRepo)(nil)
