package miniapp

import (
	"context"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
)

// 赛事对外展示状态（由存储状态与时间线实时推导）。
const (
	DisplayStatusUpcoming    = "upcoming"
	DisplayStatusRegistering = "registering"
	DisplayStatusRegClosed   = "reg_closed"
	DisplayStatusFinished    = "finished"
)

// 公开配置默认值与摘要限制。
const (
	AdvanceQuota    = 20
	DefaultTitle    = "国舞菁英独舞冠军赛"
	DefaultSubtitle = "直通榜 · 积分榜"

	defaultPage     = 1
	defaultPageSize = 20
	maxPageSize     = 100
	// maxContentSummaryRunes 是公开内容摘要的最大字符数。
	maxContentSummaryRunes = 80
)

// 公开内容配置 key，固定顺序用于计算配置更新时间与摘要输出。
var publicContentKeys = []string{
	"points_rules_desc",
	"event_faq",
	"official_account",
	"announcement",
}

// 默认组别选项（赛季未配置 group_rules 时使用）。
var defaultLevels = []Option{
	{Value: eventbiz.LevelU11, Label: "U11（2016-2018）"},
	{Value: eventbiz.LevelU13, Label: "U13（2014-2015）"},
	{Value: eventbiz.LevelU15, Label: "U15（2012-2013）"},
}

// 组别出生年份默认值，与 event 域保持一致。
var defaultBirthYears = map[string][2]int{
	eventbiz.LevelU11: {2016, 2018},
	eventbiz.LevelU13: {2014, 2015},
	eventbiz.LevelU15: {2012, 2013},
}

// Option 是公开配置下拉选项。
type Option struct {
	Value string
	Label string
}

// GroupSummary 是赛事列表中组别×舞种的名额热度摘要。
type GroupSummary struct {
	Level      string
	DanceType  string
	Registered int
	Quota      int
	Remaining  int
}

// EventSummary 是赛事列表公开摘要 DO。
type EventSummary struct {
	Event          *eventbiz.Event
	SeasonName     string
	DisplayStatus  string
	CoverURL       string
	GroupSummary   []*GroupSummary
	RegisteredByMe bool
}

// EventList 是公开赛事分页结果 DO。
type EventList struct {
	List     []*EventSummary
	Total    int
	Page     int
	PageSize int
}

// EventDetail 是赛事详情公开信息 DO。
type EventDetail struct {
	Event          *eventbiz.Event
	SeasonName     string
	DisplayStatus  string
	CoverURL       string
	Groups         []*eventbiz.EventGroup
	RegisteredByMe bool
}

// ContentSummary 是单个公开内容 key 的摘要与更新时间。
type ContentSummary struct {
	Key       string
	Summary   string
	UpdatedAt *time.Time
}

// Config 是公开配置聚合 DO（赛季/选项/晋级名额/公开内容摘要/更新时间）。
type Config struct {
	SeasonID     *uuid.UUID
	Season       string
	Title        string
	Subtitle     string
	Levels       []Option
	DanceStyles  []Option
	EventLevels  []Option
	AdvanceQuota int
	Contents     []*ContentSummary
	UpdatedAt    *time.Time
}

// ListEventsQuery 是公开赛事列表查询条件。
type ListEventsQuery struct {
	Status   string
	Page     int
	PageSize int
	// UserID 非空时用于标记 registered_by_me（公开接口的可选用户 token）。
	UserID *uuid.UUID
}

// UserRegistrationRepo 是公开赛事列表/详情标记「已报名」所需的最小查询接口。
// 由 data 层实现，避免公开用例直接依赖报名单仓储的大范围查询。
type UserRegistrationRepo interface {
	ListActiveEventIDsByUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
}

// Usecase 负责小程序公开只读聚合：赛事列表/详情与公开配置基础。
type Usecase struct {
	events   eventbiz.EventRepo
	groups   eventbiz.EventGroupRepo
	seasons  seasonbiz.SeasonRepo
	userRegs UserRegistrationRepo
	settings systembiz.SettingRepo
	now      func() time.Time
}

// NewUsecase 创建小程序公开只读用例。
func NewUsecase(
	events eventbiz.EventRepo,
	groups eventbiz.EventGroupRepo,
	seasons seasonbiz.SeasonRepo,
	userRegs UserRegistrationRepo,
	settings systembiz.SettingRepo,
) *Usecase {
	return &Usecase{
		events: events, groups: groups, seasons: seasons,
		userRegs: userRegs, settings: settings, now: time.Now,
	}
}

// displayStatus 将存储状态与时间线推导为小程序展示态；非公开状态返回空串。
func displayStatus(e *eventbiz.Event, now time.Time) string {
	if e == nil {
		return ""
	}
	// 比赛已结束（比赛日期与开始比赛中较晚一天的次日 00:00，+08:00）时实时推导为 finished，
	// 不依赖定时任务的落库状态。
	finishedAt := eventbiz.EventFinishedAt(e.EventDate, e.Timeline.StartAt)
	switch e.Status {
	case eventbiz.EventStatusRegistering:
		if finishedAt != nil && !now.Before(*finishedAt) {
			return DisplayStatusFinished
		}
		if e.Timeline.RegStartAt != nil && now.Before(*e.Timeline.RegStartAt) {
			return DisplayStatusUpcoming
		}
		if e.Timeline.RegEndAt != nil && now.After(*e.Timeline.RegEndAt) {
			return DisplayStatusRegClosed
		}
		return DisplayStatusRegistering
	case eventbiz.EventStatusRegClosed, eventbiz.EventStatusOngoing:
		if finishedAt != nil && !now.Before(*finishedAt) {
			return DisplayStatusFinished
		}
		// 进行中对外映射为「报名已截止」；存储状态优先级高于时间线。
		return DisplayStatusRegClosed
	case eventbiz.EventStatusFinished:
		return DisplayStatusFinished
	default:
		// draft / unpublished / offline 不对外公开。
		return ""
	}
}

// publicCoverURL 将封面存储路径转换为公开访问地址。
func publicCoverURL(coverPath string) string {
	p := strings.TrimSpace(coverPath)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") || strings.HasPrefix(p, "/") {
		return p
	}
	return "/static/" + strings.TrimPrefix(p, "/")
}

// ListEvents 查询公开赛事列表：只包含已发布赛事，支持展示态筛选与分页。
func (uc *Usecase) ListEvents(ctx context.Context, q *ListEventsQuery) (*EventList, error) {
	if q == nil {
		q = &ListEventsQuery{}
	}
	status := strings.TrimSpace(q.Status)
	switch status {
	case "", DisplayStatusUpcoming, DisplayStatusRegistering, DisplayStatusRegClosed, DisplayStatusFinished:
	default:
		return nil, invalidMiniappParam("status 必须是 registering、upcoming、reg_closed、finished 之一")
	}
	page := q.Page
	if page <= 0 {
		page = defaultPage
	}
	pageSize := q.PageSize
	if pageSize <= 0 {
		pageSize = defaultPageSize
	}
	if pageSize > maxPageSize {
		return nil, invalidMiniappParam("page_size 不能超过 %d", maxPageSize)
	}

	events, err := uc.events.ListEvents(ctx, biz.ListUnlimited())
	if err != nil {
		return nil, err
	}
	seasonNames, err := uc.seasonNames(ctx)
	if err != nil {
		return nil, err
	}
	registeredEvents, err := uc.registeredEventSet(ctx, q.UserID)
	if err != nil {
		return nil, err
	}

	now := uc.now()
	type candidate struct {
		event   *eventbiz.Event
		display string
	}
	candidates := make([]candidate, 0, len(events))
	for _, e := range events {
		if e == nil {
			continue
		}
		display := displayStatus(e, now)
		if display == "" {
			continue
		}
		if status != "" && display != status {
			continue
		}
		candidates = append(candidates, candidate{event: e, display: display})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		ei, ej := candidates[i].event, candidates[j].event
		switch {
		case ei.EventDate != nil && ej.EventDate != nil && !ei.EventDate.Equal(*ej.EventDate):
			return ei.EventDate.Before(*ej.EventDate)
		case ei.EventDate != nil && ej.EventDate == nil:
			return true
		case ei.EventDate == nil && ej.EventDate != nil:
			return false
		}
		if !ei.CreatedAt.Equal(ej.CreatedAt) {
			return ei.CreatedAt.After(ej.CreatedAt)
		}
		return ei.ID.String() < ej.ID.String()
	})

	total := len(candidates)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	list := make([]*EventSummary, 0, end-start)
	for _, item := range candidates[start:end] {
		groups, err := uc.groups.ListEventGroupsByEvent(ctx, item.event.ID)
		if err != nil {
			return nil, err
		}
		summary := make([]*GroupSummary, 0, len(groups))
		for _, g := range sortedGroups(groups) {
			summary = append(summary, &GroupSummary{
				Level: g.Level, DanceType: g.DanceType,
				Registered: g.Taken, Quota: g.Quota, Remaining: g.Remaining(),
			})
		}
		list = append(list, &EventSummary{
			Event:          item.event,
			SeasonName:     seasonNames[item.event.SeasonID],
			DisplayStatus:  item.display,
			CoverURL:       publicCoverURL(item.event.CoverPath),
			GroupSummary:   summary,
			RegisteredByMe: registeredEvents[item.event.ID],
		})
	}
	return &EventList{List: list, Total: total, Page: page, PageSize: pageSize}, nil
}

// GetEvent 查询公开赛事详情；草稿、未发布与已下架赛事按不存在处理。
func (uc *Usecase) GetEvent(ctx context.Context, id uuid.UUID, userID *uuid.UUID) (*EventDetail, error) {
	event, err := uc.events.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if event == nil {
		return nil, eventbiz.ErrEventNotFound
	}
	display := displayStatus(event, uc.now())
	if display == "" {
		return nil, eventbiz.ErrEventNotFound
	}
	groups, err := uc.groups.ListEventGroupsByEvent(ctx, event.ID)
	if err != nil {
		return nil, err
	}
	seasonNames, err := uc.seasonNames(ctx)
	if err != nil {
		return nil, err
	}
	registeredEvents, err := uc.registeredEventSet(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &EventDetail{
		Event:          event,
		SeasonName:     seasonNames[event.SeasonID],
		DisplayStatus:  display,
		CoverURL:       publicCoverURL(event.CoverPath),
		Groups:         sortedGroups(groups),
		RegisteredByMe: registeredEvents[event.ID],
	}, nil
}

// GetConfig 聚合公开配置：当前赛季信息、公开选项、晋级名额、四个公开内容摘要与更新时间。
// 仅读取白名单 settings 键，不暴露敏感词等非公开配置。
func (uc *Usecase) GetConfig(ctx context.Context) (*Config, error) {
	cfg := &Config{
		Title:        DefaultTitle,
		Subtitle:     DefaultSubtitle,
		Levels:       cloneOptions(defaultLevels),
		DanceStyles:  defaultDanceStyles(),
		EventLevels:  defaultEventLevels(),
		AdvanceQuota: AdvanceQuota,
		Contents:     make([]*ContentSummary, 0, len(publicContentKeys)),
	}
	seasons, err := uc.seasons.ListSeasons(ctx, biz.ListUnlimited())
	if err != nil {
		return nil, err
	}
	current := pickCurrentSeason(seasons)
	if current != nil {
		seasonID := current.ID
		cfg.SeasonID = &seasonID
		cfg.Season = current.Name
		if options := parseLevelOptions(current.GroupRules); len(options) > 0 {
			cfg.Levels = options
		}
		cfg.UpdatedAt = latestTime(cfg.UpdatedAt, &current.UpdatedAt)
	}
	if uc.settings == nil {
		for _, key := range publicContentKeys {
			cfg.Contents = append(cfg.Contents, &ContentSummary{Key: key})
		}
	} else {
		// 四个公开内容 key 的摘要与更新时间（固定顺序，缺失时也返回条目）
		for _, key := range publicContentKeys {
			content, err := uc.settings.FindSetting(ctx, key)
			if err != nil {
				return nil, err
			}
			item := &ContentSummary{Key: key}
			if content != nil {
				item.Summary = extractContentSummary(content.Value)
				item.UpdatedAt = content.UpdatedAt
				cfg.UpdatedAt = latestTime(cfg.UpdatedAt, content.UpdatedAt)
			}
			cfg.Contents = append(cfg.Contents, item)
		}
		// 可选晋级名额配置：合法正整数才生效，否则保持默认 20
		quotaContent, err := uc.settings.FindSetting(ctx, systembiz.SettingAdvanceQuota)
		if err != nil {
			return nil, err
		}
		if quotaContent != nil {
			if quota, ok := parseAdvanceQuota(quotaContent.Value); ok {
				cfg.AdvanceQuota = quota
				cfg.UpdatedAt = latestTime(cfg.UpdatedAt, quotaContent.UpdatedAt)
			}
		}
	}
	return cfg, nil
}

// extractContentSummary 从公开内容 JSON 中提取文本/标题/图片地址摘要，超长截断。
func extractContentSummary(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil || obj == nil {
		return ""
	}
	text := ""
	for _, key := range []string{"text", "title", "image_url"} {
		if v, ok := obj[key].(string); ok && strings.TrimSpace(v) != "" {
			text = strings.TrimSpace(v)
			break
		}
	}
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) > maxContentSummaryRunes {
		return string(runes[:maxContentSummaryRunes]) + "…"
	}
	return text
}

// parseAdvanceQuota 解析晋级名额配置（JSON 正整数或数字字符串），非法时返回 false。
func parseAdvanceQuota(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return 0, false
	}
	switch v := value.(type) {
	case float64:
		n := int(v)
		if v <= 0 || float64(n) != v {
			return 0, false
		}
		return n, true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || n <= 0 {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// seasonNames 批量加载赛季名称映射。
func (uc *Usecase) seasonNames(ctx context.Context) (map[uuid.UUID]string, error) {
	seasons, err := uc.seasons.ListSeasons(ctx, biz.ListUnlimited())
	if err != nil {
		return nil, err
	}
	names := make(map[uuid.UUID]string, len(seasons))
	for _, s := range seasons {
		if s != nil {
			names[s.ID] = s.Name
		}
	}
	return names, nil
}

// registeredEventSet 查询用户有效报名（active）的赛事集合，用于标记 registered_by_me。
func (uc *Usecase) registeredEventSet(ctx context.Context, userID *uuid.UUID) (map[uuid.UUID]bool, error) {
	set := make(map[uuid.UUID]bool)
	if userID == nil || uc.userRegs == nil {
		return set, nil
	}
	ids, err := uc.userRegs.ListActiveEventIDsByUser(ctx, *userID)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		set[id] = true
	}
	return set, nil
}

// sortedGroups 按组别、舞种、ID 稳定排序，保证公开输出顺序确定。
func sortedGroups(groups []*eventbiz.EventGroup) []*eventbiz.EventGroup {
	out := make([]*eventbiz.EventGroup, 0, len(groups))
	for _, g := range groups {
		if g != nil {
			out = append(out, g)
		}
	}
	levelRank := map[string]int{eventbiz.LevelU11: 1, eventbiz.LevelU13: 2, eventbiz.LevelU15: 3}
	danceRank := map[string]int{eventbiz.DanceTypeClassical: 1, eventbiz.DanceTypeFolk: 2}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		ra, rb := levelRank[a.Level], levelRank[b.Level]
		if ra != rb {
			if ra == 0 {
				ra = 99
			}
			if rb == 0 {
				rb = 99
			}
			if ra != rb {
				return ra < rb
			}
			return a.Level < b.Level
		}
		da, db := danceRank[a.DanceType], danceRank[b.DanceType]
		if da != db {
			if da == 0 {
				da = 99
			}
			if db == 0 {
				db = 99
			}
			if da != db {
				return da < db
			}
			return a.DanceType < b.DanceType
		}
		return a.ID.String() < b.ID.String()
	})
	return out
}

// pickCurrentSeason 选择当前赛季：优先 active，否则取最新创建的赛季。
func pickCurrentSeason(seasons []*seasonbiz.Season) *seasonbiz.Season {
	var current *seasonbiz.Season
	for _, s := range seasons {
		if s == nil {
			continue
		}
		if s.Status == seasonbiz.SeasonStatusActive {
			return s
		}
		if current == nil || s.CreatedAt.After(current.CreatedAt) {
			current = s
		}
	}
	return current
}

// latestTime 返回两个可空时间中较晚的非零值。
func latestTime(current, candidate *time.Time) *time.Time {
	if candidate == nil || candidate.IsZero() {
		return current
	}
	if current == nil || candidate.After(*current) {
		cp := *candidate
		return &cp
	}
	return current
}

// parseLevelOptions 解析赛季 group_rules 中的组别选项；不是合法配置时返回 nil 使用默认值。
func parseLevelOptions(groupRules string) []Option {
	groupRules = strings.TrimSpace(groupRules)
	if groupRules == "" {
		return nil
	}
	var doc struct {
		Levels []struct {
			Value         string `json:"value"`
			Label         string `json:"label"`
			BirthYearFrom int    `json:"birth_year_from"`
			BirthYearTo   int    `json:"birth_year_to"`
		} `json:"levels"`
	}
	if err := json.Unmarshal([]byte(groupRules), &doc); err != nil {
		return nil
	}
	options := make([]Option, 0, len(doc.Levels))
	for _, item := range doc.Levels {
		value := strings.TrimSpace(item.Value)
		if value == "" {
			continue
		}
		label := strings.TrimSpace(item.Label)
		if label == "" {
			from, to := item.BirthYearFrom, item.BirthYearTo
			if from == 0 && to == 0 {
				if years, ok := defaultBirthYears[value]; ok {
					from, to = years[0], years[1]
				}
			}
			if from > 0 && to > 0 {
				label = value + "（" + itoa(from) + "-" + itoa(to) + "）"
			} else {
				label = value
			}
		}
		options = append(options, Option{Value: value, Label: label})
	}
	if len(options) == 0 {
		return nil
	}
	return options
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func cloneOptions(in []Option) []Option {
	return append([]Option(nil), in...)
}

func defaultDanceStyles() []Option {
	return []Option{
		{Value: eventbiz.DanceTypeClassical, Label: "古典舞"},
		{Value: eventbiz.DanceTypeFolk, Label: "民族民间舞"},
	}
}

func defaultEventLevels() []Option {
	return []Option{
		{Value: eventbiz.EventLevelGradeA, Label: "甲级赛"},
		{Value: eventbiz.EventLevelSuper, Label: "超级赛"},
		{Value: eventbiz.EventLevelFinal, Label: "年度总决赛"},
	}
}
