package judge

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// fakeJudgeRepo 是内存实现的 JudgeRepo，用于白盒测试。
type fakeJudgeRepo struct {
	mu       sync.Mutex
	links    map[uuid.UUID]*ScoringLink
	byToken  map[string]uuid.UUID
	byEvent  map[uuid.UUID]uuid.UUID
	orderMap map[string]fakeOrder
	devices  map[uuid.UUID][]*Device
	scores   []*JudgeScore
	idSeq    int
}

type fakeOrder struct {
	performers []*Performer
	ready      bool
}

func orderKey(eventID uuid.UUID, level, danceType string) string {
	return eventID.String() + "|" + level + "|" + danceType
}

func newFakeJudgeRepo() *fakeJudgeRepo {
	return &fakeJudgeRepo{
		links:    map[uuid.UUID]*ScoringLink{},
		byToken:  map[string]uuid.UUID{},
		byEvent:  map[uuid.UUID]uuid.UUID{},
		orderMap: map[string]fakeOrder{},
		devices:  map[uuid.UUID][]*Device{},
	}
}

func cloneDevice(d *Device) *Device {
	if d == nil {
		return nil
	}
	cp := *d
	if d.CurrentLevel != nil {
		v := *d.CurrentLevel
		cp.CurrentLevel = &v
	}
	if d.CurrentDanceType != nil {
		v := *d.CurrentDanceType
		cp.CurrentDanceType = &v
	}
	if d.CurrentRound != nil {
		v := *d.CurrentRound
		cp.CurrentRound = &v
	}
	return &cp
}

func (r *fakeJudgeRepo) FindLinkByID(_ context.Context, id uuid.UUID) (*ScoringLink, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.links[id]
	if !ok {
		return nil, ErrScoringLinkNotFound
	}
	cp := *l
	return &cp, nil
}

func (r *fakeJudgeRepo) FindLinkByToken(_ context.Context, token string) (*ScoringLink, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.byToken[token]
	if !ok {
		return nil, ErrScoringLinkNotFound
	}
	l := r.links[id]
	cp := *l
	return &cp, nil
}

func (r *fakeJudgeRepo) FindLinkByEvent(_ context.Context, eventID uuid.UUID) (*ScoringLink, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id, ok := r.byEvent[eventID]
	if !ok {
		return nil, ErrScoringLinkNotFound
	}
	l := r.links[id]
	cp := *l
	return &cp, nil
}

func (r *fakeJudgeRepo) ListLinks(_ context.Context, filter *LinkFilter, _ ...biz.ListOption) ([]*ScoringLink, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*ScoringLink, 0, len(r.links))
	for _, l := range r.links {
		if filter != nil && filter.EventID != nil && l.EventID != *filter.EventID {
			continue
		}
		cp := *l
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeJudgeRepo) CreateLink(_ context.Context, l *ScoringLink) (*ScoringLink, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.byToken[l.LinkToken]; ok {
		return nil, ErrLinkTokenConflict
	}
	if _, ok := r.byEvent[l.EventID]; ok {
		return nil, ErrScoringLinkAlreadyExists
	}
	r.idSeq++
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	po := &ScoringLink{
		ID:               uuid.New(),
		EventID:          l.EventID,
		LinkID:           uuid.New(),
		LinkToken:        l.LinkToken,
		LinkStatus:       "active",
		EventName:        l.EventName,
		EventStatus:      l.EventStatus,
		EventDate:        l.EventDate,
		EventStartAt:     l.EventStartAt,
		CreatedByAdminID: l.CreatedByAdminID,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	r.links[po.ID] = po
	r.byToken[po.LinkToken] = po.ID
	r.byEvent[po.EventID] = po.ID
	cp := *po
	return &cp, nil
}

func (r *fakeJudgeRepo) Performers(_ context.Context, eventID uuid.UUID, level, danceType string) ([]*Performer, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.orderMap[orderKey(eventID, level, danceType)]
	if !ok {
		return nil, false, nil
	}
	out := make([]*Performer, 0, len(o.performers))
	for _, p := range o.performers {
		cp := *p
		out = append(out, &cp)
	}
	return out, o.ready, nil
}

func (r *fakeJudgeRepo) FindDevice(_ context.Context, eventID uuid.UUID, deviceID string) (*Device, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, d := range r.devices[eventID] {
		if d.DeviceID == deviceID {
			return cloneDevice(d), nil
		}
	}
	return nil, nil
}

func (r *fakeJudgeRepo) ListActiveDevices(_ context.Context, eventID uuid.UUID, cutoff time.Time) ([]*Device, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*Device, 0, len(r.devices[eventID]))
	for _, d := range r.devices[eventID] {
		if d.LastSeenAt.Before(cutoff) {
			continue
		}
		out = append(out, cloneDevice(d))
	}
	return out, nil
}

func scoreKey(eventID uuid.UUID, level, danceType, round string, playerID uuid.UUID, judgeNo int) string {
	return eventID.String() + "|" + level + "|" + danceType + "|" + round + "|" + playerID.String() + "|" + string(rune('0'+judgeNo))
}

func (r *fakeJudgeRepo) MutateDevices(_ context.Context, eventID uuid.UUID, cutoff time.Time, fn DeviceMutator) ([]*Device, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := make([]*Device, 0, len(r.devices[eventID]))
	for _, d := range r.devices[eventID] {
		if d.LastSeenAt.Before(cutoff) {
			continue
		}
		kept = append(kept, cloneDevice(d))
	}
	updated, score, err := fn(kept)
	if err != nil {
		return nil, err
	}
	if score != nil {
		for _, existing := range r.scores {
			if existing.EventID == score.EventID && existing.Level == score.Level &&
				existing.DanceType == score.DanceType && existing.Round == score.Round &&
				existing.PlayerID == score.PlayerID && existing.JudgeNo == score.JudgeNo {
				return nil, ErrScoreAlreadySubmitted
			}
		}
		if score.ID == uuid.Nil {
			score.ID = uuid.New()
		}
		if score.CreatedAt.IsZero() {
			score.CreatedAt = time.Now().UTC()
		}
		cp := *score
		r.scores = append(r.scores, &cp)
	}
	for _, d := range updated {
		if d == nil {
			continue
		}
		if d.ID == uuid.Nil {
			d.ID = uuid.New()
			if d.CreatedAt.IsZero() {
				d.CreatedAt = d.LastSeenAt
			}
		}
		if d.UpdatedAt.IsZero() {
			d.UpdatedAt = d.LastSeenAt
		}
	}
	r.devices[eventID] = updated
	return updated, nil
}

func (r *fakeJudgeRepo) FindScore(_ context.Context, eventID uuid.UUID, level, danceType, round string, playerID uuid.UUID, judgeNo int) (*JudgeScore, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, sc := range r.scores {
		if sc.EventID == eventID && sc.Level == level && sc.DanceType == danceType &&
			sc.Round == round && sc.PlayerID == playerID && sc.JudgeNo == judgeNo {
			cp := *sc
			return &cp, nil
		}
	}
	return nil, nil
}

func (r *fakeJudgeRepo) ListScores(_ context.Context, eventID uuid.UUID, level, danceType, round string) ([]*JudgeScore, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*JudgeScore, 0)
	for _, sc := range r.scores {
		if sc.EventID == eventID && sc.Level == level && sc.DanceType == danceType && sc.Round == round {
			cp := *sc
			out = append(out, &cp)
		}
	}
	return out, nil
}

// fakeEventRepo 是内存实现的 EventRepo（仅 FindByID 会被使用）。
type fakeEventRepo struct {
	events map[uuid.UUID]*eventbiz.Event
}

func (r *fakeEventRepo) FindByID(_ context.Context, id uuid.UUID) (*eventbiz.Event, error) {
	if e, ok := r.events[id]; ok {
		cp := *e
		return &cp, nil
	}
	return nil, eventbiz.ErrEventNotFound
}

func (r *fakeEventRepo) ListEvents(context.Context, ...biz.ListOption) ([]*eventbiz.Event, error) {
	return nil, nil
}

func (r *fakeEventRepo) CreateEvent(_ context.Context, e *eventbiz.Event) (*eventbiz.Event, error) {
	return e, nil
}

func (r *fakeEventRepo) UpdateEvent(_ context.Context, e *eventbiz.Event) (*eventbiz.Event, error) {
	return e, nil
}

func (r *fakeEventRepo) DeleteEvent(context.Context, uuid.UUID) error { return nil }

type fakeJudgeRecorder struct {
	entries []audit.Entry
}

func (r *fakeJudgeRecorder) Record(_ context.Context, e audit.Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

type judgeFixture struct {
	t       *testing.T
	repo    *fakeJudgeRepo
	events  *fakeEventRepo
	uc      *Usecase
	now     time.Time
	eventID uuid.UUID
	event   *eventbiz.Event
	link    *ScoringLink
	token   string
	p1, p2  uuid.UUID
	p3      uuid.UUID
}

func newJudgeFixture(t *testing.T, now time.Time, eventDate time.Time) *judgeFixture {
	t.Helper()
	repo := newFakeJudgeRepo()
	eventID := uuid.New()
	event := &eventbiz.Event{
		ID:        eventID,
		Name:      "2026 国舞菁英",
		Status:    eventbiz.EventStatusOngoing,
		EventDate: &eventDate,
		Timeline:  eventbiz.EventTimeline{StartAt: &eventDate},
	}
	events := &fakeEventRepo{events: map[uuid.UUID]*eventbiz.Event{eventID: event}}
	uc := NewUsecase(repo, events, &fakeJudgeRecorder{})
	uc.now = func() time.Time { return now }
	p1, p2, p3 := uuid.New(), uuid.New(), uuid.New()
	repo.orderMap[orderKey(eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical)] = fakeOrder{
		ready: true,
		performers: []*Performer{
			{PlayerID: p2, Name: "李四", Institution: "A 机构", Program: "雀之灵", GroupLetter: "B", SlotNo: 1},
			{PlayerID: p1, Name: "张三", Institution: "B 机构", Program: "春闺梦", GroupLetter: "A", SlotNo: 2},
			{PlayerID: p3, Name: "王五", GroupLetter: "A", SlotNo: 1},
		},
	}
	link := &ScoringLink{
		ID: uuid.New(), EventID: eventID, LinkID: uuid.New(),
		LinkToken: "judgetoken00000001", LinkStatus: "active",
		EventName: event.Name, EventStatus: string(event.Status),
		EventDate: &eventDate, EventStartAt: &eventDate,
	}
	repo.links[link.ID] = link
	repo.byToken[link.LinkToken] = link.ID
	repo.byEvent[eventID] = link.ID
	return &judgeFixture{
		t: t, repo: repo, events: events, uc: uc, now: now,
		eventID: eventID, event: event, link: link, token: link.LinkToken,
		p1: p1, p2: p2, p3: p3,
	}
}

func (f *judgeFixture) register(deviceID string) *H5State {
	f.t.Helper()
	st, err := f.uc.RegisterH5Device(context.Background(), f.token, deviceID)
	if err != nil {
		f.t.Fatalf("注册设备 %s 失败: %v", deviceID, err)
	}
	return st
}

func (f *judgeFixture) enter(deviceID string) *H5State {
	f.t.Helper()
	st, err := f.uc.EnterH5Scope(context.Background(), f.token, deviceID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, RoundRegular)
	if err != nil {
		f.t.Fatalf("进入评分组合 %s 失败: %v", deviceID, err)
	}
	return st
}

func (f *judgeFixture) submit(deviceID string, playerID uuid.UUID, score float64) (*H5State, error) {
	return f.uc.SubmitH5Score(context.Background(), f.token, deviceID, playerID, score)
}

func TestMetaWindowAndDisabled(t *testing.T) {
	eventDate := time.Date(2026, 12, 24, 10, 0, 0, 0, time.FixedZone("CST", 8*3600))
	// 比赛日前一天深夜（东八区 2026-12-23 23:59:59）
	before := time.Date(2026, 12, 23, 15, 59, 59, 0, time.UTC)
	f := newJudgeFixture(t, before, eventDate)
	meta, err := f.uc.Meta(context.Background(), f.token)
	if err != nil {
		t.Fatalf("Meta 失败: %v", err)
	}
	if meta.Status != PageStatusNotStarted {
		t.Fatalf("比赛日前应为 not_started，实际=%s", meta.Status)
	}
	if _, err := f.uc.RegisterH5Device(context.Background(), f.token, "dev-1"); err != ErrNotStarted {
		t.Fatalf("未开始注册应返回 ErrNotStarted，实际=%v", err)
	}

	// 比赛日东八区 00:00:00
	open := time.Date(2026, 12, 23, 16, 0, 0, 0, time.UTC)
	f.uc.now = func() time.Time { return open }
	meta, err = f.uc.Meta(context.Background(), f.token)
	if err != nil || meta.Status != PageStatusOpen || meta.MaxDevices != 3 {
		t.Fatalf("比赛日 00:00 应为 open，实际=%+v err=%v", meta, err)
	}

	// 次日 00:00:00 已结束
	ended := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	f.uc.now = func() time.Time { return ended }
	if _, err := f.uc.RegisterH5Device(context.Background(), f.token, "dev-1"); err != ErrEnded {
		t.Fatalf("次日 00:00 应返回 ErrEnded，实际=%v", err)
	}

	// 链接停用
	f.repo.links[f.link.ID].LinkStatus = "disabled"
	f.uc.now = func() time.Time { return open }
	if _, err := f.uc.Meta(context.Background(), f.token); err != nil {
		t.Fatalf("Meta 停用链接仍应返回元信息: %v", err)
	}
	meta, _ = f.uc.Meta(context.Background(), f.token)
	if meta.Status != PageStatusDisabled {
		t.Fatalf("停用链接状态应为 disabled，实际=%s", meta.Status)
	}
	if _, err := f.uc.RegisterH5Device(context.Background(), f.token, "dev-1"); err != ErrLinkDisabled {
		t.Fatalf("停用链接应返回 ErrLinkDisabled，实际=%v", err)
	}
}

func TestCreateLinkIdempotentAndTokenNotFound(t *testing.T) {
	eventDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	f := newJudgeFixture(t, now, eventDate)
	// 清空 fixture 自带链接，验证新建
	f.repo.links = map[uuid.UUID]*ScoringLink{}
	f.repo.byToken = map[string]uuid.UUID{}
	f.repo.byEvent = map[uuid.UUID]uuid.UUID{}
	adminID := uuid.New()
	first, err := f.uc.CreateLink(context.Background(), f.eventID, &adminID)
	if err != nil {
		t.Fatalf("CreateLink 失败: %v", err)
	}
	if first.ID == uuid.Nil || first.LinkID == uuid.Nil || first.LinkToken == "" || first.EventName != f.event.Name || first.LinkStatus != "active" {
		t.Fatalf("新建链接结果异常: %+v", first)
	}
	second, err := f.uc.CreateLink(context.Background(), f.eventID, &adminID)
	if err != nil || second.ID != first.ID || second.LinkToken != first.LinkToken {
		t.Fatalf("重复创建应幂等返回已有链接: second=%+v err=%v", second, err)
	}
	if _, err := f.uc.CreateLink(context.Background(), uuid.New(), &adminID); err != eventbiz.ErrEventNotFound {
		t.Fatalf("赛事不存在应返回 ErrEventNotFound，实际=%v", err)
	}
	if _, err := f.uc.Meta(context.Background(), "not-exist"); err != ErrScoringLinkNotFound {
		t.Fatalf("无效 token 应返回 ErrScoringLinkNotFound，实际=%v", err)
	}
}

func TestDeviceSlotsLimitReuseAndExpiry(t *testing.T) {
	eventDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	f := newJudgeFixture(t, now, eventDate)
	ctx := context.Background()
	s1 := f.register("dev-1")
	s2 := f.register("dev-2")
	s3 := f.register("dev-3")
	if s1.JudgeNo != 1 || s2.JudgeNo != 2 || s3.JudgeNo != 3 || s3.OnlineDevices != 3 {
		t.Fatalf("席位分配异常: %d/%d/%d online=%d", s1.JudgeNo, s2.JudgeNo, s3.JudgeNo, s3.OnlineDevices)
	}
	if _, err := f.uc.RegisterH5Device(ctx, f.token, "dev-4"); err != ErrDeviceLimitReached {
		t.Fatalf("第 4 台设备应返回上限错误，实际=%v", err)
	}
	// 同一设备复用原席位
	reuse := f.register("dev-2")
	if reuse.JudgeNo != 2 || reuse.OnlineDevices != 3 {
		t.Fatalf("同设备复用席位异常: judge=%d online=%d", reuse.JudgeNo, reuse.OnlineDevices)
	}
	// 心跳推进超过 60s 后，旧设备被清理释放席位
	later := now.Add(61 * time.Second)
	f.uc.now = func() time.Time { return later }
	s4 := f.register("dev-4")
	if s4.JudgeNo < 1 || s4.JudgeNo > 3 || s4.OnlineDevices != 1 {
		t.Fatalf("超时清理后新设备席位异常: judge=%d online=%d", s4.JudgeNo, s4.OnlineDevices)
	}
	// 未注册设备读取状态应失败
	if _, err := f.uc.GetH5State(ctx, f.token, "dev-1"); err != ErrDeviceNotFound {
		t.Fatalf("超时未注册设备状态应返回 ErrDeviceNotFound，实际=%v", err)
	}
}

func TestLotteryNotReadyCanEnterButCannotScore(t *testing.T) {
	eventDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	f := newJudgeFixture(t, now, eventDate)
	key := orderKey(f.eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical)
	f.repo.orderMap[key] = fakeOrder{ready: false, performers: []*Performer{{PlayerID: f.p1, Name: "张三"}}}
	f.register("dev-1")
	st := f.enter("dev-1")
	if st.InScope != true || st.LotteryReady || st.CanScore || st.WaitingReason != WaitingReasonLotteryNotReady || st.Total != 0 {
		t.Fatalf("抽签未完成状态异常: %+v", st)
	}
	if _, err := f.submit("dev-1", f.p1, 82.3); err != ErrLotteryNotReady {
		t.Fatalf("抽签未完成打分应返回 ErrLotteryNotReady，实际=%v", err)
	}
	// 抽签完成后轮询自动初始化进度
	f.repo.orderMap[key] = fakeOrder{ready: true, performers: []*Performer{{PlayerID: f.p1, Name: "张三", GroupLetter: "A", SlotNo: 1}}}
	st, err := f.uc.GetH5State(context.Background(), f.token, "dev-1")
	if err != nil {
		t.Fatalf("抽签完成后状态刷新失败: %v", err)
	}
	if !st.LotteryReady || !st.CanScore || st.CurrentIndex != 1 || st.Current == nil || st.Current.PlayerID != f.p1 {
		t.Fatalf("抽签完成后状态应可打分: %+v", st)
	}
}

func TestScoreOrderAndValidation(t *testing.T) {
	eventDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	f := newJudgeFixture(t, now, eventDate)
	f.register("dev-1")
	st := f.enter("dev-1")
	// A-1 王五 → A-2 张三 → B-1 李四
	if st.Total != 3 || st.Current == nil || st.Current.PlayerID != f.p3 || st.Current.GroupLetter != "A" || st.Current.SlotNo != 1 {
		t.Fatalf("出场顺序应从 A 组顺序开始，实际=%+v", st)
	}
	for _, bad := range []float64{0, 0.5, 100.1, 82.35, math.NaN(), math.Inf(1)} {
		if _, err := f.submit("dev-1", f.p3, bad); err == nil {
			t.Fatalf("非法分数 %.4f 应被拒绝", bad)
		}
	}
	// 1.0 与 100.0 合法；此处验证 1.0 提交后自动前进
	if _, err := f.submit("dev-1", f.p3, 1.0); err != nil {
		t.Fatalf("1.0 分应允许提交: %v", err)
	}
	st, err := f.uc.GetH5State(context.Background(), f.token, "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	if st.Current == nil || st.Current.PlayerID != f.p1 || st.CurrentIndex != 2 {
		t.Fatalf("提交后应进入下一位 A-2 张三: %+v", st)
	}
	// 提交错误选手应冲突
	if _, err := f.submit("dev-1", f.p2, 90); err != ErrStateConflict {
		t.Fatalf("提交非当前选手应返回 ErrStateConflict，实际=%v", err)
	}
}

func TestProgressLagConstraintAndPendingSync(t *testing.T) {
	eventDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	f := newJudgeFixture(t, now, eventDate)
	f.register("dev-A")
	f.register("dev-B")
	f.register("dev-C")
	f.enter("dev-A")
	f.enter("dev-B")
	f.enter("dev-C")
	ctx := context.Background()

	// B 提交 A-1 -> 前进到 A-2（落后 A/C 各 1 位，允许）
	stB, err := f.submit("dev-B", f.p3, 82.3)
	if err != nil {
		t.Fatalf("B 提交第 1 位失败: %v", err)
	}
	if stB.CurrentIndex != 2 || stB.Pending || stB.Current == nil || stB.Current.PlayerID != f.p1 {
		t.Fatalf("B 提交后应前进到第 2 位: %+v", stB)
	}
	// B 提交 A-2 -> A/C 仍停在第 1 位，B 应等待同步不得进入第 3 位
	stB, err = f.submit("dev-B", f.p1, 85)
	if err != nil {
		t.Fatalf("B 提交第 2 位失败: %v", err)
	}
	if stB.CurrentIndex != 2 || !stB.Pending || stB.CanScore || stB.WaitingReason != WaitingReasonSync {
		t.Fatalf("B 应被进度约束拦在第 2 位等待同步: %+v", stB)
	}
	// B 重复提交当前选手不同分数应报错
	if _, err := f.submit("dev-B", f.p1, 86); err != ErrScoreAlreadySubmitted {
		t.Fatalf("重复提交应返回 ErrScoreAlreadySubmitted，实际=%v", err)
	}
	// C 提交第 1 位 -> C 前进到第 2 位，B 仍在第 2 位等待
	stC, err := f.submit("dev-C", f.p3, 80)
	if err != nil || stC.CurrentIndex != 2 || stC.Pending {
		t.Fatalf("C 提交第 1 位异常: st=%+v err=%v", stC, err)
	}
	stB, _ = f.uc.GetH5State(ctx, f.token, "dev-B")
	if stB.CurrentIndex != 2 || !stB.Pending {
		t.Fatalf("C 推进后 B 仍应等待 A: %+v", stB)
	}
	// A 提交第 1 位 -> A、C 进到第 2 位，B 解锁进到第 3 位
	stA, err := f.submit("dev-A", f.p3, 78)
	if err != nil {
		t.Fatalf("A 提交第 1 位失败: %v", err)
	}
	if stA.CurrentIndex != 2 || stA.Pending {
		t.Fatalf("A 提交后应前进到第 2 位: %+v", stA)
	}
	stB, _ = f.uc.GetH5State(ctx, f.token, "dev-B")
	if stB.CurrentIndex != 3 || stB.Pending || stB.Current == nil || stB.Current.PlayerID != f.p2 {
		t.Fatalf("A 追上后 B 应自动进入第 3 位: %+v", stB)
	}
	// 校验所有落库分数
	scores, _ := f.repo.ListScores(ctx, f.eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, RoundRegular)
	if len(scores) != 4 {
		t.Fatalf("应写入 4 条评分，实际=%d", len(scores))
	}
}

func TestPendingUnblockedWhenSlowDeviceExpires(t *testing.T) {
	eventDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	f := newJudgeFixture(t, now, eventDate)
	f.register("dev-A")
	f.register("dev-B")
	f.enter("dev-A")
	f.enter("dev-B")
	if _, err := f.submit("dev-B", f.p3, 82.3); err != nil {
		t.Fatal(err)
	}
	// B 已到第 2 位，再提交第 2 位后被 A 卡住
	stB, err := f.submit("dev-B", f.p1, 88)
	if err != nil || !stB.Pending || stB.CurrentIndex != 2 {
		t.Fatalf("B 应等待同步: %+v err=%v", stB, err)
	}
	// B 保持在线（30s 时心跳一次），A 掉线超过 60s 被清理；B 轮询状态后不再被卡住，应能前进到第 3 位
	mid := now.Add(30 * time.Second)
	f.uc.now = func() time.Time { return mid }
	if _, err := f.uc.GetH5State(context.Background(), f.token, "dev-B"); err != nil {
		t.Fatalf("B 中途心跳失败: %v", err)
	}
	later := now.Add(61 * time.Second)
	f.uc.now = func() time.Time { return later }
	stB, err = f.uc.GetH5State(context.Background(), f.token, "dev-B")
	if err != nil {
		t.Fatalf("B 轮询状态失败: %v", err)
	}
	if stB.CurrentIndex != 3 || stB.Pending || stB.OnlineDevices != 1 {
		t.Fatalf("A 超时释放后 B 应进入第 3 位: %+v", stB)
	}
}

func TestSubmitIdempotentAndLeaveScope(t *testing.T) {
	eventDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	f := newJudgeFixture(t, now, eventDate)
	f.register("dev-1")
	f.enter("dev-1")
	ctx := context.Background()
	st, err := f.submit("dev-1", f.p3, 100.0)
	if err != nil || st.CurrentIndex != 2 {
		t.Fatalf("提交 100.0 失败: st=%+v err=%v", st, err)
	}
	// 同设备重复提交同一选手同一分数：幂等返回当前状态
	st2, err := f.submit("dev-1", f.p3, 100.0)
	if err != nil || st2.CurrentIndex != st.CurrentIndex {
		t.Fatalf("幂等重复提交异常: st=%+v err=%v", st2, err)
	}
	// 同设备对同一选手提交不同分数：拒绝
	if _, err := f.submit("dev-1", f.p3, 99.9); err != ErrScoreAlreadySubmitted {
		t.Fatalf("不同分数重复提交应拒绝，实际=%v", err)
	}
	// 退出评分组合后清空状态
	if err := f.uc.LeaveH5Scope(ctx, f.token, "dev-1"); err != nil {
		t.Fatalf("LeaveH5Scope 失败: %v", err)
	}
	st, err = f.uc.GetH5State(ctx, f.token, "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	if st.InScope || st.CanScore || st.CurrentIndex != 0 {
		t.Fatalf("退出后应为未进入状态: %+v", st)
	}
	if _, err := f.submit("dev-1", f.p1, 80); err != ErrScopeNotEntered {
		t.Fatalf("未进入组合打分应返回 ErrScopeNotEntered，实际=%v", err)
	}
}

func TestScoreBoardAndExport(t *testing.T) {
	eventDate := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	f := newJudgeFixture(t, now, eventDate)
	f.register("dev-1")
	f.register("dev-2")
	f.enter("dev-1")
	f.enter("dev-2")
	f.submit("dev-1", f.p3, 88.5)
	f.submit("dev-2", f.p3, 90.0)
	board, err := f.uc.ScoreBoard(context.Background(), f.link.ID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, RoundRegular)
	if err != nil {
		t.Fatalf("ScoreBoard 失败: %v", err)
	}
	if !board.LotteryReady || len(board.Rows) != 3 {
		t.Fatalf("评分矩阵异常: ready=%v rows=%d", board.LotteryReady, len(board.Rows))
	}
	first := board.Rows[0]
	if first.Performer.PlayerID != f.p3 || len(first.Scores) != 2 || math.Abs(first.TotalScore-178.5) > 1e-6 {
		t.Fatalf("首行应为 A-1 王五且总分 178.5: %+v", first)
	}
	if len(board.Devices) != 2 {
		t.Fatalf("在线设备数应为 2，实际=%d", len(board.Devices))
	}
	data, err := BuildScoreBoardExcel(board)
	if err != nil || len(data) == 0 {
		t.Fatalf("导出 Excel 失败: len=%d err=%v", len(data), err)
	}
	// 抽签未完成矩阵提示消息
	f.repo.orderMap[orderKey(f.eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical)] = fakeOrder{ready: false}
	board, err = f.uc.ScoreBoard(context.Background(), f.link.ID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, RoundRegular)
	if err != nil || board.LotteryReady || board.Message == "" || len(board.Rows) != 0 {
		t.Fatalf("未就绪矩阵应返回提示: %+v err=%v", board, err)
	}
}
