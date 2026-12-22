package miniapp

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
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
	out := make([]*eventbiz.Event, 0, len(r.items))
	for _, e := range r.items {
		cp := *e
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeEventRepo) CreateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) UpdateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) DeleteEvent(context.Context, uuid.UUID) error { return nil }

type fakeGroupRepo struct {
	byEvent map[uuid.UUID][]*eventbiz.EventGroup
}

func (r *fakeGroupRepo) FindEventGroupByID(_ context.Context, id uuid.UUID) (*eventbiz.EventGroup, error) {
	for _, list := range r.byEvent {
		for _, g := range list {
			if g.ID == id {
				cp := *g
				return &cp, nil
			}
		}
	}
	return nil, eventbiz.ErrEventGroupNotFound
}

func (r *fakeGroupRepo) ListEventGroupsByEvent(_ context.Context, eventID uuid.UUID) ([]*eventbiz.EventGroup, error) {
	src := r.byEvent[eventID]
	out := make([]*eventbiz.EventGroup, 0, len(src))
	for _, g := range src {
		cp := *g
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeGroupRepo) CreateEventGroup(context.Context, *eventbiz.EventGroup) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeGroupRepo) DeleteEventGroup(context.Context, uuid.UUID) error { return nil }
func (r *fakeGroupRepo) UpdateEventGroupQuota(context.Context, uuid.UUID, int) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeGroupRepo) SetEventGroupEnabled(context.Context, uuid.UUID, bool) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeGroupRepo) ReserveSeat(context.Context, uuid.UUID) (*eventbiz.EventGroup, error) {
	return nil, nil
}
func (r *fakeGroupRepo) ReleaseSeat(context.Context, uuid.UUID) (*eventbiz.EventGroup, error) {
	return nil, nil
}

type fakeSeasonRepo struct {
	items map[uuid.UUID]*seasonbiz.Season
}

func (r *fakeSeasonRepo) FindByID(_ context.Context, id uuid.UUID) (*seasonbiz.Season, error) {
	s, ok := r.items[id]
	if !ok {
		return nil, seasonbiz.ErrSeasonNotFound
	}
	cp := *s
	return &cp, nil
}

func (r *fakeSeasonRepo) ListSeasons(context.Context, ...biz.ListOption) ([]*seasonbiz.Season, error) {
	out := make([]*seasonbiz.Season, 0, len(r.items))
	for _, s := range r.items {
		cp := *s
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeSeasonRepo) CreateSeason(context.Context, *seasonbiz.Season) (*seasonbiz.Season, error) {
	return nil, nil
}
func (r *fakeSeasonRepo) UpdateSeason(context.Context, *seasonbiz.Season) (*seasonbiz.Season, error) {
	return nil, nil
}
func (r *fakeSeasonRepo) DeleteSeason(context.Context, uuid.UUID) error { return nil }
func (r *fakeSeasonRepo) ActivateSeason(context.Context, uuid.UUID, time.Time) (*seasonbiz.Season, error) {
	return nil, nil
}
func (r *fakeSeasonRepo) ArchiveSeason(context.Context, uuid.UUID, time.Time) (*seasonbiz.Season, error) {
	return nil, nil
}

type fakeSettingRepo struct {
	items map[string]*systembiz.Content
}

func (r *fakeSettingRepo) FindSetting(_ context.Context, key string) (*systembiz.Content, error) {
	c, ok := r.items[key]
	if !ok {
		return nil, nil
	}
	cp := *c
	return &cp, nil
}

func (r *fakeSettingRepo) SaveSetting(_ context.Context, key, value string, now time.Time) (*systembiz.Content, error) {
	c := &systembiz.Content{Key: key, Value: value, UpdatedAt: &now}
	r.items[key] = c
	return c, nil
}

type fakeUserRegistrationRepo struct {
	byUser map[uuid.UUID][]uuid.UUID
}

func (r *fakeUserRegistrationRepo) ListActiveEventIDsByUser(_ context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	return append([]uuid.UUID(nil), r.byUser[userID]...), nil
}

// ---- 工具 ----

func timePtr(t time.Time) *time.Time { return &t }

func newTestUsecase(events map[uuid.UUID]*eventbiz.Event, groups map[uuid.UUID][]*eventbiz.EventGroup, seasons map[uuid.UUID]*seasonbiz.Season, settings map[string]*systembiz.Content, regs map[uuid.UUID][]uuid.UUID) (*Usecase, *fakeEventRepo, *fakeGroupRepo, *fakeSeasonRepo, *fakeSettingRepo, *fakeUserRegistrationRepo) {
	er := &fakeEventRepo{items: events}
	gr := &fakeGroupRepo{byEvent: groups}
	sr := &fakeSeasonRepo{items: seasons}
	st := &fakeSettingRepo{items: settings}
	rr := &fakeUserRegistrationRepo{byUser: regs}
	return NewUsecase(er, gr, sr, rr, st), er, gr, sr, st, rr
}

func requireMiniappReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

// ---- 状态展示推导 ----

func TestDisplayStatus(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)

	cases := []struct {
		name     string
		status   eventbiz.EventStatus
		timeline eventbiz.EventTimeline
		want     string
	}{
		{name: "报名未开始", status: eventbiz.EventStatusRegistering, timeline: eventbiz.EventTimeline{RegStartAt: &future}, want: DisplayStatusUpcoming},
		{name: "报名中", status: eventbiz.EventStatusRegistering, timeline: eventbiz.EventTimeline{RegStartAt: &past, RegEndAt: &future}, want: DisplayStatusRegistering},
		{name: "已过报名截止时间", status: eventbiz.EventStatusRegistering, timeline: eventbiz.EventTimeline{RegStartAt: &past, RegEndAt: &past}, want: DisplayStatusRegClosed},
		{name: "存储状态已截止优先级更高", status: eventbiz.EventStatusRegClosed, timeline: eventbiz.EventTimeline{RegEndAt: &future}, want: DisplayStatusRegClosed},
		{name: "进行中对外映射为已截止", status: eventbiz.EventStatusOngoing, timeline: eventbiz.EventTimeline{RegEndAt: &future}, want: DisplayStatusRegClosed},
		{name: "已结束", status: eventbiz.EventStatusFinished, want: DisplayStatusFinished},
		{name: "草稿不公开", status: eventbiz.EventStatusDraft, want: ""},
		{name: "未发布不公开", status: eventbiz.EventStatusUnpublished, want: ""},
		{name: "已下架不公开", status: eventbiz.EventStatusOffline, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := &eventbiz.Event{Status: tc.status, Timeline: tc.timeline}
			if got := displayStatus(e, now); got != tc.want {
				t.Fatalf("displayStatus = %q，want %q", got, tc.want)
			}
		})
	}
	// 比赛日期已过次日 00:00（+08:00）时，即使落库状态仍是报名中/进行中，也实时推导为已结束。
	eventDate := time.Date(2026, 12, 18, 0, 0, 0, 0, time.FixedZone("CST", 8*60*60))
	for _, status := range []eventbiz.EventStatus{
		eventbiz.EventStatusRegistering, eventbiz.EventStatusRegClosed, eventbiz.EventStatusOngoing,
	} {
		e := &eventbiz.Event{
			Status:    status,
			EventDate: &eventDate,
		}
		if got := displayStatus(e, now); got != DisplayStatusFinished {
			t.Fatalf("状态 %q 比赛日期已过应推导为 finished，实际 %q", status, got)
		}
	}
}

// ---- 赛事列表与详情 ----

func TestListEvents_PublicFilterAndSummary(t *testing.T) {
	now := time.Now().UTC()
	seasonID := uuid.New()
	eventID1 := uuid.New()
	eventID2 := uuid.New()
	eventID3 := uuid.New()
	eventID4 := uuid.New()
	eventID5 := uuid.New()
	userID := uuid.New()

	events := map[uuid.UUID]*eventbiz.Event{
		eventID1: {
			ID: eventID1, SeasonID: seasonID, Name: "报名中赛事", Level: eventbiz.EventLevelGradeA,
			City: "上海", Venue: "舞蹈中心", Fee: 98000, CoverPath: "events/a/cover.jpg",
			EventDate: timePtr(now.Add(48 * time.Hour)),
			Timeline: eventbiz.EventTimeline{
				RegStartAt: timePtr(now.Add(-time.Hour)),
				RegEndAt:   timePtr(now.Add(24 * time.Hour)),
			},
			Status:      eventbiz.EventStatusRegistering,
			ProcessDesc: "流程说明", HonorDesc: "荣誉说明",
		},
		eventID2: {
			ID: eventID2, SeasonID: seasonID, Name: "即将开始赛事", Level: eventbiz.EventLevelSuper,
			EventDate: timePtr(now.Add(24 * time.Hour)),
			Timeline: eventbiz.EventTimeline{
				RegStartAt: timePtr(now.Add(time.Hour)),
				RegEndAt:   timePtr(now.Add(2 * time.Hour)),
			},
			Status: eventbiz.EventStatusRegistering,
		},
		eventID3: {
			ID: eventID3, SeasonID: seasonID, Name: "已截止赛事", Level: eventbiz.EventLevelFinal,
			EventDate: timePtr(now.Add(72 * time.Hour)),
			Timeline: eventbiz.EventTimeline{
				RegEndAt: timePtr(now.Add(-time.Hour)),
			},
			Status: eventbiz.EventStatusRegClosed,
		},
		eventID4: {
			ID: eventID4, SeasonID: seasonID, Name: "草稿赛事", Status: eventbiz.EventStatusDraft,
		},
		eventID5: {
			ID: eventID5, SeasonID: seasonID, Name: "已下架赛事", Status: eventbiz.EventStatusOffline,
		},
	}
	groups := map[uuid.UUID][]*eventbiz.EventGroup{
		eventID1: {
			{ID: uuid.New(), EventID: eventID1, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical, Quota: 40, Taken: 37, Enabled: true},
			{ID: uuid.New(), EventID: eventID1, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeFolk, Quota: 40, Taken: 20, Enabled: false},
		},
	}
	seasons := map[uuid.UUID]*seasonbiz.Season{
		seasonID: {ID: seasonID, Name: "2027 赛季", Status: seasonbiz.SeasonStatusActive, CreatedAt: now, UpdatedAt: now},
	}
	uc, _, _, _, _, _ := newTestUsecase(events, groups, seasons, map[string]*systembiz.Content{}, map[uuid.UUID][]uuid.UUID{
		userID: {eventID1},
	})

	res, err := uc.ListEvents(context.Background(), &ListEventsQuery{UserID: &userID})
	if err != nil {
		t.Fatalf("ListEvents failed: %v", err)
	}
	if res.Total != 3 || res.Page != 1 || res.PageSize != 20 || len(res.List) != 3 {
		t.Fatalf("列表分页/过滤异常: %+v", res)
	}
	// 按比赛日期升序：eventID2(24h) -> eventID1(48h) -> eventID3(72h)
	if res.List[0].Event.ID != eventID2 || res.List[1].Event.ID != eventID1 || res.List[2].Event.ID != eventID3 {
		t.Fatalf("列表排序异常: %v %v %v", res.List[0].Event.ID, res.List[1].Event.ID, res.List[2].Event.ID)
	}
	first := res.List[1]
	if first.SeasonName != "2027 赛季" || first.DisplayStatus != DisplayStatusRegistering {
		t.Fatalf("列表公开字段异常: %+v", first)
	}
	if first.CoverURL != "/static/events/a/cover.jpg" {
		t.Fatalf("cover_url 转换异常: %q", first.CoverURL)
	}
	if !first.RegisteredByMe || res.List[0].RegisteredByMe {
		t.Fatalf("registered_by_me 标记异常: first=%v second=%v", first.RegisteredByMe, res.List[0].RegisteredByMe)
	}
	if len(first.GroupSummary) != 2 {
		t.Fatalf("group_summary 数量异常: %+v", first.GroupSummary)
	}
	g := first.GroupSummary[0]
	if g.Level != eventbiz.LevelU11 || g.DanceType != eventbiz.DanceTypeClassical || g.Registered != 37 || g.Quota != 40 || g.Remaining != 3 {
		t.Fatalf("group_summary 字段异常: %+v", g)
	}

	// 状态筛选
	filtered, err := uc.ListEvents(context.Background(), &ListEventsQuery{Status: DisplayStatusUpcoming})
	if err != nil || filtered.Total != 1 || filtered.List[0].Event.ID != eventID2 {
		t.Fatalf("status 筛选异常: res=%+v err=%v", filtered, err)
	}
	// 分页
	page, err := uc.ListEvents(context.Background(), &ListEventsQuery{Page: 2, PageSize: 2})
	if err != nil || page.Total != 3 || len(page.List) != 1 || page.List[0].Event.ID != eventID3 {
		t.Fatalf("分页异常: res=%+v err=%v", page, err)
	}
	// 参数校验
	_, err = uc.ListEvents(context.Background(), &ListEventsQuery{Status: "unknown"})
	requireMiniappReason(t, err, miniappv1.ErrorReason_INVALID_MINAPP_PARAMETER.String())
	_, err = uc.ListEvents(context.Background(), &ListEventsQuery{PageSize: 101})
	requireMiniappReason(t, err, miniappv1.ErrorReason_INVALID_MINAPP_PARAMETER.String())
}

func TestGetEvent_DetailAndVisibility(t *testing.T) {
	now := time.Now().UTC()
	seasonID := uuid.New()
	eventID := uuid.New()
	draftID := uuid.New()
	offlineID := uuid.New()
	userID := uuid.New()
	group1ID := uuid.New()
	group2ID := uuid.New()

	events := map[uuid.UUID]*eventbiz.Event{
		eventID: {
			ID: eventID, SeasonID: seasonID, Name: "2027 上海甲级赛", Level: eventbiz.EventLevelGradeA,
			City: "上海", Venue: "国际舞蹈中心", Fee: 98000, CoverPath: "events/12/cover.jpg",
			EventDate: timePtr(now.Add(720 * time.Hour)),
			Timeline: eventbiz.EventTimeline{
				RegStartAt: timePtr(now.Add(-time.Hour)), RegEndAt: timePtr(now.Add(240 * time.Hour)),
				LotteryAt: timePtr(now.Add(288 * time.Hour)), MaterialCheckAt: timePtr(now.Add(600 * time.Hour)),
				StartAt: timePtr(now.Add(720 * time.Hour)),
			},
			Status: eventbiz.EventStatusRegistering, RefundPolicy: "退费政策", WorkDurationLimit: "≤3 分钟",
			ProcessDesc: "流程", HonorDesc: "荣誉",
		},
		draftID:   {ID: draftID, SeasonID: seasonID, Name: "草稿", Status: eventbiz.EventStatusDraft},
		offlineID: {ID: offlineID, SeasonID: seasonID, Name: "下架", Status: eventbiz.EventStatusOffline},
	}
	groups := map[uuid.UUID][]*eventbiz.EventGroup{
		eventID: {
			{ID: group1ID, EventID: eventID, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical, BirthYearFrom: 2016, BirthYearTo: 2018, Quota: 40, Taken: 37, Enabled: true},
			{ID: group2ID, EventID: eventID, Level: eventbiz.LevelU15, DanceType: eventbiz.DanceTypeFolk, BirthYearFrom: 2012, BirthYearTo: 2013, Quota: 5, Taken: 7, Enabled: false},
		},
	}
	seasons := map[uuid.UUID]*seasonbiz.Season{
		seasonID: {ID: seasonID, Name: "2027 赛季", Status: seasonbiz.SeasonStatusActive},
	}
	uc, _, _, _, _, _ := newTestUsecase(events, groups, seasons, map[string]*systembiz.Content{}, map[uuid.UUID][]uuid.UUID{
		userID: {eventID},
	})

	detail, err := uc.GetEvent(context.Background(), eventID, &userID)
	if err != nil {
		t.Fatalf("GetEvent failed: %v", err)
	}
	if detail.SeasonName != "2027 赛季" || detail.DisplayStatus != DisplayStatusRegistering || !detail.RegisteredByMe {
		t.Fatalf("详情公开字段异常: %+v", detail)
	}
	if len(detail.Groups) != 2 {
		t.Fatalf("组别数量异常: %d", len(detail.Groups))
	}
	if detail.Groups[0].Remaining() != 3 || detail.Groups[1].Remaining() != 0 || detail.Groups[1].Enabled {
		t.Fatalf("组别余量/启用状态异常: %+v %+v", detail.Groups[0], detail.Groups[1])
	}

	if _, err := uc.GetEvent(context.Background(), draftID, nil); err != eventbiz.ErrEventNotFound {
		t.Fatalf("草稿详情应返回不存在的错误，实际=%v", err)
	}
	if _, err := uc.GetEvent(context.Background(), offlineID, nil); err != eventbiz.ErrEventNotFound {
		t.Fatalf("下架详情应返回不存在的错误，实际=%v", err)
	}
	if _, err := uc.GetEvent(context.Background(), uuid.New(), nil); err != eventbiz.ErrEventNotFound {
		t.Fatalf("不存在赛事应返回 EventNotFound，实际=%v", err)
	}
}

// ---- 公开配置聚合基础 ----

func TestGetConfig_CurrentSeasonAndOptions(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	activeID := uuid.New()
	upcomingID := uuid.New()
	activeUpdated := now.Add(-time.Hour)
	settingsUpdated := now.Add(time.Minute)

	seasons := map[uuid.UUID]*seasonbiz.Season{
		activeID: {
			ID: activeID, Name: "2027 赛季", Status: seasonbiz.SeasonStatusActive,
			GroupRules: `{"levels":[{"value":"U11","label":"U11（2016-2018）"},{"value":"U13","label":"U13（2014-2015）"}]}`,
			CreatedAt:  now.Add(-48 * time.Hour), UpdatedAt: activeUpdated,
		},
		upcomingID: {
			ID: upcomingID, Name: "2028 赛季", Status: seasonbiz.SeasonStatusUpcoming,
			CreatedAt: now, UpdatedAt: now,
		},
	}
	settings := map[string]*systembiz.Content{
		"announcement": {Key: "announcement", Value: `{"text":"公告"}`, UpdatedAt: &settingsUpdated},
	}
	uc, _, _, _, _, _ := newTestUsecase(map[uuid.UUID]*eventbiz.Event{}, nil, seasons, settings, nil)

	cfg, err := uc.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("GetConfig failed: %v", err)
	}
	if cfg.SeasonID == nil || *cfg.SeasonID != activeID || cfg.Season != "2027 赛季" {
		t.Fatalf("当前赛季解析异常: %+v", cfg)
	}
	if cfg.Title == "" || cfg.Subtitle == "" || cfg.AdvanceQuota != AdvanceQuota {
		t.Fatalf("配置基础字段异常: %+v", cfg)
	}
	if len(cfg.Levels) != 2 || cfg.Levels[0].Value != "U11" || cfg.Levels[1].Label != "U13（2014-2015）" {
		t.Fatalf("组别选项异常: %+v", cfg.Levels)
	}
	if len(cfg.DanceStyles) != 2 || cfg.DanceStyles[0].Value != eventbiz.DanceTypeClassical || cfg.DanceStyles[1].Value != eventbiz.DanceTypeFolk {
		t.Fatalf("舞种选项异常: %+v", cfg.DanceStyles)
	}
	if len(cfg.EventLevels) != 3 || cfg.EventLevels[0].Value != eventbiz.EventLevelGradeA {
		t.Fatalf("赛事级别选项异常: %+v", cfg.EventLevels)
	}
	if cfg.UpdatedAt == nil || !cfg.UpdatedAt.Equal(settingsUpdated) {
		t.Fatalf("updated_at 应取赛季与公开内容最新更新时间: got=%v want=%v", cfg.UpdatedAt, settingsUpdated)
	}
}

func TestGetConfig_DefaultOptionsWithoutSeason(t *testing.T) {
	uc, _, _, _, _, _ := newTestUsecase(map[uuid.UUID]*eventbiz.Event{}, nil, nil, map[string]*systembiz.Content{}, nil)
	cfg, err := uc.GetConfig(context.Background())
	if err != nil {
		t.Fatalf("无赛季时 GetConfig 不应失败: %v", err)
	}
	if cfg.Season != "" || cfg.SeasonID != nil {
		t.Fatalf("无赛季时应返回空赛季信息: %+v", cfg)
	}
	if len(cfg.Levels) != 3 || cfg.Levels[0].Value != eventbiz.LevelU11 {
		t.Fatalf("未配置 group_rules 时应返回默认组别选项: %+v", cfg.Levels)
	}
	if cfg.AdvanceQuota != AdvanceQuota {
		t.Fatalf("晋级名额默认值异常: %d", cfg.AdvanceQuota)
	}
}
