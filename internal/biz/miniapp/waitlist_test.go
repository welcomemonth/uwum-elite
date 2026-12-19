package miniapp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// fakeWlWaitlistRepo 是 miniapp.WaitlistRepo 的内存实现，模拟队列序号与唯一约束。
type fakeWlWaitlistRepo struct {
	items       map[uuid.UUID]*waitbiz.Waitlist
	createCalls int
}

func newFakeWlWaitlistRepo() *fakeWlWaitlistRepo {
	return &fakeWlWaitlistRepo{items: make(map[uuid.UUID]*waitbiz.Waitlist)}
}

func (r *fakeWlWaitlistRepo) FindByID(_ context.Context, id uuid.UUID) (*waitbiz.Waitlist, error) {
	w, ok := r.items[id]
	if !ok {
		return nil, waitbiz.ErrWaitlistNotFound
	}
	cp := *w
	return &cp, nil
}

func (r *fakeWlWaitlistRepo) FindByUserAndRequest(_ context.Context, userID uuid.UUID, requestID string) (*waitbiz.Waitlist, error) {
	for _, w := range r.items {
		if w.UserID != nil && *w.UserID == userID && w.RequestID != nil && *w.RequestID == requestID {
			cp := *w
			return &cp, nil
		}
	}
	return nil, waitbiz.ErrWaitlistNotFound
}

func (r *fakeWlWaitlistRepo) FindActiveByUnit(_ context.Context, eventID, groupID, playerID uuid.UUID) (*waitbiz.Waitlist, error) {
	for _, w := range r.items {
		if w.EventID == eventID && w.GroupID == groupID && w.PlayerID != nil && *w.PlayerID == playerID &&
			(w.Status == waitbiz.StatusWaiting || w.Status == waitbiz.StatusNotified) {
			cp := *w
			return &cp, nil
		}
	}
	return nil, waitbiz.ErrWaitlistNotFound
}

func (r *fakeWlWaitlistRepo) ListByUser(_ context.Context, userID uuid.UUID, offset, limit int) ([]*waitbiz.Waitlist, int64, error) {
	all := make([]*waitbiz.Waitlist, 0)
	for _, w := range r.items {
		if w.UserID != nil && *w.UserID == userID {
			cp := *w
			all = append(all, &cp)
		}
	}
	total := int64(len(all))
	if offset < 0 {
		offset = 0
	}
	if offset >= len(all) {
		return []*waitbiz.Waitlist{}, total, nil
	}
	end := offset + limit
	if end > len(all) {
		end = len(all)
	}
	return all[offset:end], total, nil
}

func (r *fakeWlWaitlistRepo) CreateWaitlist(_ context.Context, in *WaitlistCreateInput) (*waitbiz.Waitlist, error) {
	r.createCalls++
	w := *in.Waitlist
	if w.PlayerID != nil {
		for _, ex := range r.items {
			if ex.EventID == w.EventID && ex.GroupID == w.GroupID && ex.PlayerID != nil &&
				*ex.PlayerID == *w.PlayerID &&
				(ex.Status == waitbiz.StatusWaiting || ex.Status == waitbiz.StatusNotified) {
				return nil, waitbiz.ErrWaitlistAlreadyExists
			}
		}
	}
	maxPos := 0
	for _, ex := range r.items {
		if ex.EventID == w.EventID && ex.GroupID == w.GroupID &&
			(ex.Status == waitbiz.StatusWaiting || ex.Status == waitbiz.StatusNotified) && ex.PositionNo > maxPos {
			maxPos = ex.PositionNo
		}
	}
	w.PositionNo = maxPos + 1
	if w.ID == uuid.Nil {
		w.ID = uuid.New()
	}
	if w.Status == "" {
		w.Status = waitbiz.StatusWaiting
	}
	cp := w
	r.items[w.ID] = &cp
	out := w
	return &out, nil
}

func (r *fakeWlWaitlistRepo) UpdateWaitlist(_ context.Context, w *waitbiz.Waitlist) (*waitbiz.Waitlist, error) {
	if _, ok := r.items[w.ID]; !ok {
		return nil, waitbiz.ErrWaitlistNotFound
	}
	cp := *w
	r.items[w.ID] = &cp
	out := cp
	return &out, nil
}

// fakeWlPlayerRepo 内存选手仓储：支持按 HMAC 哈希匹配与建档。
type fakeWlPlayerRepo struct {
	items map[uuid.UUID]*playerbiz.Player
}

func newFakeWlPlayerRepo() *fakeWlPlayerRepo {
	return &fakeWlPlayerRepo{items: make(map[uuid.UUID]*playerbiz.Player)}
}

func (r *fakeWlPlayerRepo) FindByID(_ context.Context, id uuid.UUID) (*playerbiz.Player, error) {
	p, ok := r.items[id]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	cp := *p
	return &cp, nil
}

func (r *fakeWlPlayerRepo) FindByPlayerNo(context.Context, string) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}

func (r *fakeWlPlayerRepo) FindByIDCardHash(_ context.Context, hash string) (*playerbiz.Player, error) {
	for _, p := range r.items {
		if p.IDCardHash != nil && *p.IDCardHash == hash {
			cp := *p
			return &cp, nil
		}
	}
	return nil, playerbiz.ErrPlayerNotFound
}

func (r *fakeWlPlayerRepo) ListPlayers(context.Context, ...biz.ListOption) ([]*playerbiz.Player, error) {
	return nil, nil
}

func (r *fakeWlPlayerRepo) CreatePlayer(_ context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	if p.IDCardHash != nil {
		for _, ex := range r.items {
			if ex.IDCardHash != nil && *ex.IDCardHash == *p.IDCardHash {
				return nil, playerbiz.ErrPlayerIDCardExists
			}
		}
	}
	cp := *p
	if cp.ID == uuid.Nil {
		cp.ID = uuid.New()
	}
	if cp.PlayerNo == "" {
		cp.PlayerNo = "PL" + cp.ID.String()[:6]
	}
	r.items[cp.ID] = &cp
	out := cp
	return &out, nil
}

func (r *fakeWlPlayerRepo) UpdatePlayer(_ context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	cp := *p
	r.items[cp.ID] = &cp
	out := cp
	return &out, nil
}

type waitlistFixture struct {
	uc        *WaitlistUsecase
	repo      *fakeWlWaitlistRepo
	players   *fakeWlPlayerRepo
	userRepo  *fakeRegUserRepo
	eventID   uuid.UUID
	groupID   uuid.UUID
	fullGroup uuid.UUID
	userID    uuid.UUID
	otherID   uuid.UUID
	now       time.Time
}

func newWaitlistFixture(t *testing.T) *waitlistFixture {
	t.Helper()
	now := time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	eventID := uuid.New()
	groupID := uuid.New()
	fullGroupID := uuid.New()
	regStart := now.Add(-time.Hour)
	regEnd := now.Add(48 * time.Hour)
	event := &eventbiz.Event{
		ID: eventID, SeasonID: uuid.New(), Name: "2027 上海甲级赛", Level: eventbiz.EventLevelGradeA,
		Status: eventbiz.EventStatusRegistering,
		Timeline: eventbiz.EventTimeline{
			RegStartAt: &regStart, RegEndAt: &regEnd,
		},
	}
	// groupID 名额未满；fullGroupID 名额已满
	openGroup := &eventbiz.EventGroup{
		ID: groupID, EventID: eventID, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical,
		BirthYearFrom: 2016, BirthYearTo: 2018, Quota: 5, Taken: 1, Enabled: true,
	}
	fullGroup := &eventbiz.EventGroup{
		ID: fullGroupID, EventID: eventID, Level: eventbiz.LevelU13, DanceType: eventbiz.DanceTypeFolk,
		BirthYearFrom: 2014, BirthYearTo: 2015, Quota: 2, Taken: 2, Enabled: true,
	}
	eventRepo := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{eventID: event}}
	groupRepo := &fakeGroupRepo{byEvent: map[uuid.UUID][]*eventbiz.EventGroup{
		eventID: {openGroup, fullGroup},
	}}
	userID := uuid.New()
	otherID := uuid.New()
	phone := "13800138000"
	userRepo := &fakeRegUserRepo{items: map[uuid.UUID]*userbiz.User{
		userID:  {ID: userID, Status: userbiz.StatusActive, Phone: &phone},
		otherID: {ID: otherID, Status: userbiz.StatusActive},
	}}
	playerRepo := newFakeWlPlayerRepo()
	playerUC := playerbiz.NewPlayerUsecase(playerRepo, audit.Noop())
	repo := newFakeWlWaitlistRepo()
	uc := NewWaitlistUsecase(repo, eventRepo, groupRepo, playerUC, userRepo)
	uc.now = func() time.Time { return now }
	return &waitlistFixture{
		uc: uc, repo: repo, players: playerRepo, userRepo: userRepo,
		eventID: eventID, groupID: groupID, fullGroup: fullGroupID,
		userID: userID, otherID: otherID, now: now,
	}
}

func validWaitlistInput(f *waitlistFixture, phone, requestID string) *SubmitWaitlistInput {
	return &SubmitWaitlistInput{
		UserID: f.userID, EventID: f.eventID, GroupID: f.groupID,
		Name: "张小雨", Phone: phone, RequestID: requestID,
	}
}

func TestWaitlistUsecase_SubmitRequiresGroupFull(t *testing.T) {
	f := newWaitlistFixture(t)
	// 名额未满不允许提交候补
	_, err := f.uc.Submit(context.Background(), validWaitlistInput(f, "13800138000", "req-open"))
	if !errors.Is(err, ErrWaitlistGroupNotFull) {
		t.Fatalf("名额未满应返回 ErrWaitlistGroupNotFull，实际=%v", err)
	}
	if errors.Reason(err) != miniappv1.ErrorReason_WAITLIST_GROUP_NOT_FULL.String() {
		t.Fatalf("名额未满 reason 异常: %s", errors.Reason(err))
	}
	if f.repo.createCalls != 0 {
		t.Fatalf("名额未满不应写入候补，createCalls=%d", f.repo.createCalls)
	}
}

func TestWaitlistUsecase_SubmitPhoneRequiredAndFallback(t *testing.T) {
	f := newWaitlistFixture(t)
	// 使用已满名额组别
	in := validWaitlistInput(f, "", "req-full")
	in.GroupID = f.fullGroup
	// 用户已绑定手机号时允许回退
	res, err := f.uc.Submit(context.Background(), in)
	if err != nil {
		t.Fatalf("回退用户手机号提交候补失败: %v", err)
	}
	if res.Waitlist.Phone != "13800138000" {
		t.Fatalf("应回退用户绑定手机号，实际=%q", res.Waitlist.Phone)
	}
	if res.Waitlist.Status != waitbiz.StatusWaiting || res.Waitlist.PositionNo != 1 ||
		res.Waitlist.EventID != f.eventID || res.Waitlist.GroupID != f.fullGroup ||
		res.Waitlist.DanceType != eventbiz.DanceTypeFolk || res.Waitlist.UserID == nil ||
		*res.Waitlist.UserID != f.userID {
		t.Fatalf("候补落库字段异常: %+v", res.Waitlist)
	}
	if res.EventName != "2027 上海甲级赛" || res.Level != eventbiz.LevelU13 {
		t.Fatalf("候补返回赛事/组别信息异常: %+v", res)
	}

	// 用户未绑定手机号且请求未传手机号 → 必填校验失败
	inOther := validWaitlistInput(f, "  ", "req-nophone")
	inOther.UserID = f.otherID
	inOther.GroupID = f.fullGroup
	_, err = f.uc.Submit(context.Background(), inOther)
	if errors.Reason(err) != miniappv1.ErrorReason_INVALID_MINAPP_WAITLIST_PARAMETER.String() {
		t.Fatalf("手机号缺失 reason 异常: %v", err)
	}
	// 格式非法
	inBad := validWaitlistInput(f, "12345", "req-badphone")
	inBad.GroupID = f.fullGroup
	_, err = f.uc.Submit(context.Background(), inBad)
	if errors.Reason(err) != miniappv1.ErrorReason_INVALID_MINAPP_WAITLIST_PARAMETER.String() {
		t.Fatalf("手机号格式非法 reason 异常: %v", err)
	}
	// 姓名空
	inName := validWaitlistInput(f, "13800138000", "req-badname")
	inName.GroupID = f.fullGroup
	inName.Name = " "
	_, err = f.uc.Submit(context.Background(), inName)
	if errors.Reason(err) != miniappv1.ErrorReason_INVALID_MINAPP_WAITLIST_PARAMETER.String() {
		t.Fatalf("姓名空 reason 异常: %v", err)
	}
	// 姓名不落非法请求
	if f.repo.createCalls != 1 {
		t.Fatalf("非法请求不应落库，createCalls=%d", f.repo.createCalls)
	}
}

func TestWaitlistUsecase_SubmitDuplicateAndRequestID(t *testing.T) {
	f := newWaitlistFixture(t)
	idCard := "11010120150101123x" // 小写 x 应归一化为大写并计算 HMAC（2015 年符合 U13 组别）
	in := validWaitlistInput(f, "13800138000", "req-id-1")
	in.GroupID = f.fullGroup
	in.IDCardNo = idCard
	res1, err := f.uc.Submit(context.Background(), in)
	if err != nil {
		t.Fatalf("首次证件号候补失败: %v", err)
	}
	if res1.Waitlist.PlayerID == nil {
		t.Fatal("带证件号候补应匹配/建档选手")
	}
	expectedHash := f.uc.players.HashIDCard(playerbiz.IDTypeIDCard, idCard)
	var built *playerbiz.Player
	for _, p := range f.players.items {
		if p.ID == *res1.Waitlist.PlayerID {
			built = p
		}
	}
	if built == nil || built.IDCardHash == nil || *built.IDCardHash != expectedHash || len(expectedHash) != 64 {
		t.Fatalf("选手证件号 HMAC 匹配/建档异常: %+v", built)
	}

	// 同用户同 request_id 幂等返回同一候补
	res2, err := f.uc.Submit(context.Background(), in)
	if err != nil {
		t.Fatalf("同 request_id 重复提交失败: %v", err)
	}
	if !res2.Reused || res2.Waitlist.ID != res1.Waitlist.ID || f.repo.createCalls != 1 {
		t.Fatalf("request_id 幂等异常: res1=%s res2=%s reused=%v calls=%d",
			res1.Waitlist.ID, res2.Waitlist.ID, res2.Reused, f.repo.createCalls)
	}

	// 同赛事/组别同证件号（即使换 request_id/姓名大小写）防重
	inDup := validWaitlistInput(f, "13900139000", "req-id-2")
	inDup.GroupID = f.fullGroup
	inDup.IDCardNo = "11010120150101123X"
	inDup.Name = "张小雨2"
	_, err = f.uc.Submit(context.Background(), inDup)
	if !errors.Is(err, waitbiz.ErrWaitlistAlreadyExists) {
		t.Fatalf("同单元同证件号重复应返回 ErrWaitlistAlreadyExists，实际=%v", err)
	}
	if f.repo.createCalls != 1 {
		t.Fatalf("重复候补不应落库，createCalls=%d", f.repo.createCalls)
	}

	// 不同赛事单元（未满组别先满员校验通过后需要 full；此处换组别 fullGroup 仍是同一组，改用同一赛事不同组别 quota 满?）
	// 不同请求人同一证件号在不同报名单元应允许（示例用另一赛事）
	event2 := uuid.New()
	group2 := uuid.New()
	event := f.uc.events.(*fakeEventRepo).items[f.eventID]
	ev2 := *event
	ev2.ID = event2
	ev2.Name = "另一赛事"
	f.uc.events.(*fakeEventRepo).items[event2] = &ev2
	g2 := &eventbiz.EventGroup{
		ID: group2, EventID: event2, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeFolk,
		BirthYearFrom: 2014, BirthYearTo: 2016, Quota: 1, Taken: 1, Enabled: true,
	}
	f.uc.groups.(*fakeGroupRepo).byEvent[event2] = []*eventbiz.EventGroup{g2}
	inOther := validWaitlistInput(f, "13800138000", "req-id-3")
	inOther.GroupID = group2
	inOther.EventID = event2
	inOther.IDCardNo = idCard
	res3, err := f.uc.Submit(context.Background(), inOther)
	if err != nil {
		t.Fatalf("不同报名单元同证件号应允许候补: %v", err)
	}
	if res3.Waitlist.PlayerID == nil || *res3.Waitlist.PlayerID != *res1.Waitlist.PlayerID {
		t.Fatalf("同证件号应匹配已有选手档案: %+v", res3.Waitlist)
	}
}

func TestWaitlistUsecase_SubmitEventGroupRules(t *testing.T) {
	f := newWaitlistFixture(t)
	// 组别已关闭
	for _, g := range f.uc.groups.(*fakeGroupRepo).byEvent[f.eventID] {
		if g.ID == f.fullGroup {
			g.Enabled = false
		}
	}
	in := validWaitlistInput(f, "13800138000", "req-disabled")
	in.GroupID = f.fullGroup
	if _, err := f.uc.Submit(context.Background(), in); !errors.Is(err, eventbiz.ErrEventGroupDisabled) {
		t.Fatalf("关闭组别应返回 ErrEventGroupDisabled，实际=%v", err)
	}
	// 恢复启用后校验年龄不匹配
	for _, g := range f.uc.groups.(*fakeGroupRepo).byEvent[f.eventID] {
		if g.ID == f.fullGroup {
			g.Enabled = true
		}
	}
	inAge := validWaitlistInput(f, "13800138000", "req-age")
	inAge.GroupID = f.fullGroup
	inAge.IDCardNo = "110101201901011234" // 2019 年出生，不符合 U13（2014-2015）
	if _, err := f.uc.Submit(context.Background(), inAge); !errors.Is(err, ErrGroupLevelMismatch) {
		t.Fatalf("年龄不匹配应返回 ErrGroupLevelMismatch，实际=%v", err)
	}
	// 赛事非报名中
	f.uc.events.(*fakeEventRepo).items[f.eventID].Status = eventbiz.EventStatusDraft
	inDraft := validWaitlistInput(f, "13800138000", "req-draft")
	inDraft.GroupID = f.fullGroup
	_, err := f.uc.Submit(context.Background(), inDraft)
	if errors.Reason(err) != eventv1.ErrorReason_INVALID_EVENT_STATUS.String() {
		t.Fatalf("非报名中赛事 reason 异常: %v", err)
	}
	// 组别不属于赛事
	otherGroup := uuid.New()
	f.uc.groups.(*fakeGroupRepo).byEvent[f.eventID] = append(f.uc.groups.(*fakeGroupRepo).byEvent[f.eventID], &eventbiz.EventGroup{
		ID: otherGroup, EventID: uuid.New(), Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical,
		Quota: 1, Taken: 1, Enabled: true,
	})
	f.uc.events.(*fakeEventRepo).items[f.eventID].Status = eventbiz.EventStatusRegistering
	inWrong := validWaitlistInput(f, "13800138000", "req-wrong")
	inWrong.GroupID = otherGroup
	if _, err := f.uc.Submit(context.Background(), inWrong); !errors.Is(err, eventbiz.ErrEventGroupNotFound) {
		t.Fatalf("跨赛事组别应返回 ErrEventGroupNotFound，实际=%v", err)
	}
	// 非法身份证号
	inID := validWaitlistInput(f, "13800138000", "req-badid")
	inID.GroupID = f.fullGroup
	inID.IDCardNo = "12345"
	if _, err := f.uc.Submit(context.Background(), inID); errors.Reason(err) != miniappv1.ErrorReason_INVALID_MINAPP_WAITLIST_PARAMETER.String() {
		t.Fatalf("非法证件号 reason 异常: %v", err)
	}
}

func TestWaitlistUsecase_ListMineOnlyOwn(t *testing.T) {
	f := newWaitlistFixture(t)
	// 准备同用户两条候补 + 其他用户一条候补
	u1 := f.userID
	u2 := f.otherID
	f.repo.items[uuid.New()] = &waitbiz.Waitlist{
		ID: uuid.New(), EventID: f.eventID, GroupID: f.fullGroup, UserID: &u1,
		DanceType: eventbiz.DanceTypeFolk, Name: "甲", Phone: "13800138000",
		Status: waitbiz.StatusWaiting, PositionNo: 1, CreatedAt: f.now,
	}
	f.repo.items[uuid.New()] = &waitbiz.Waitlist{
		ID: uuid.New(), EventID: f.eventID, GroupID: f.groupID, UserID: &u1,
		DanceType: eventbiz.DanceTypeClassical, Name: "乙", Phone: "13800138000",
		Status: waitbiz.StatusGivenUp, PositionNo: 2, CreatedAt: f.now,
	}
	f.repo.items[uuid.New()] = &waitbiz.Waitlist{
		ID: uuid.New(), EventID: f.eventID, GroupID: f.fullGroup, UserID: &u2,
		DanceType: eventbiz.DanceTypeFolk, Name: "丙", Phone: "13900139000",
		Status: waitbiz.StatusWaiting, PositionNo: 3, CreatedAt: f.now,
	}
	res, err := f.uc.ListMine(context.Background(), u1, 1, 20)
	if err != nil {
		t.Fatalf("查询我的候补失败: %v", err)
	}
	if res.Total != 2 || len(res.List) != 2 || res.Page != 1 || res.PageSize != 20 {
		t.Fatalf("我的候补仅应返回本人记录: %+v", res)
	}
	for _, item := range res.List {
		if item.Waitlist.UserID == nil || *item.Waitlist.UserID != u1 {
			t.Fatalf("返回了非本人候补: %+v", item.Waitlist)
		}
		if item.EventName != "2027 上海甲级赛" || item.Level == "" {
			t.Fatalf("候补赛事/组别信息缺失: %+v", item)
		}
	}
	// 分页参数非法/超限校验
	if _, err := f.uc.ListMine(context.Background(), u1, 0, 101); !errors.Is(err, ErrInvalidMiniappListParam) {
		t.Fatalf("page_size 超限应返回参数错误，实际=%v", err)
	}
	// 分页切片
	paged, err := f.uc.ListMine(context.Background(), u1, 1, 1)
	if err != nil || paged.Total != 2 || len(paged.List) != 1 {
		t.Fatalf("候补分页异常: %+v err=%v", paged, err)
	}
}

func TestWaitlistUsecase_CancelStatusAndOwnership(t *testing.T) {
	f := newWaitlistFixture(t)
	// 仅本人可取消
	owner := f.userID
	wlID := uuid.New()
	f.repo.items[wlID] = &waitbiz.Waitlist{
		ID: wlID, EventID: f.eventID, GroupID: f.fullGroup, UserID: &owner,
		DanceType: eventbiz.DanceTypeFolk, Name: "甲", Phone: "13800138000",
		Status: waitbiz.StatusWaiting, PositionNo: 1, CreatedAt: f.now,
	}
	if _, err := f.uc.Cancel(context.Background(), f.otherID, wlID); !errors.Is(err, waitbiz.ErrWaitlistNotFound) {
		t.Fatalf("非本人取消应返回 ErrWaitlistNotFound，实际=%v", err)
	}
	if f.repo.items[wlID].Status != waitbiz.StatusWaiting {
		t.Fatal("非本人取消不应修改状态")
	}
	// 本人 waiting 取消 -> given_up + handled_at
	canceled, err := f.uc.Cancel(context.Background(), owner, wlID)
	if err != nil {
		t.Fatalf("取消本人候补失败: %v", err)
	}
	if canceled.Status != waitbiz.StatusGivenUp || canceled.HandledAt == nil || !canceled.HandledAt.Equal(f.now) {
		t.Fatalf("取消后状态/处理时间异常: %+v", canceled)
	}
	// 已放弃再次取消 -> 现有状态机错误
	if _, err := f.uc.Cancel(context.Background(), owner, wlID); !errors.Is(err, waitbiz.ErrInvalidWaitlistStatus) {
		t.Fatalf("已放弃再次取消应返回 ErrInvalidWaitlistStatus，实际=%v", err)
	}
	// notified / converted 不可自助取消
	for _, status := range []waitbiz.WaitlistStatus{waitbiz.StatusNotified, waitbiz.StatusConverted} {
		id := uuid.New()
		f.repo.items[id] = &waitbiz.Waitlist{
			ID: id, EventID: f.eventID, GroupID: f.fullGroup, UserID: &owner,
			DanceType: eventbiz.DanceTypeFolk, Name: "乙", Phone: "13800138000",
			Status: status, PositionNo: 2,
		}
		_, err := f.uc.Cancel(context.Background(), owner, id)
		if !errors.Is(err, ErrWaitlistCannotCancel) {
			t.Fatalf("状态 %s 取消应返回 ErrWaitlistCannotCancel，实际=%v", status, err)
		}
		if errors.Reason(err) != miniappv1.ErrorReason_WAITLIST_CANNOT_CANCEL.String() {
			t.Fatalf("状态 %s reason 异常: %s", status, errors.Reason(err))
		}
	}
	// removed 状态按现有状态机错误
	removedID := uuid.New()
	f.repo.items[removedID] = &waitbiz.Waitlist{
		ID: removedID, EventID: f.eventID, GroupID: f.fullGroup, UserID: &owner,
		DanceType: eventbiz.DanceTypeFolk, Name: "丙", Phone: "13800138000",
		Status: waitbiz.StatusRemoved, PositionNo: 3,
	}
	if _, err := f.uc.Cancel(context.Background(), owner, removedID); !errors.Is(err, waitbiz.ErrInvalidWaitlistStatus) {
		t.Fatalf("removed 取消应返回 ErrInvalidWaitlistStatus，实际=%v", err)
	}
	// 不存在
	_, err = f.uc.Cancel(context.Background(), owner, uuid.New())
	if !errors.Is(err, waitbiz.ErrWaitlistNotFound) {
		t.Fatalf("不存在候补应返回 ErrWaitlistNotFound，实际=%v", err)
	}
	// 保险：错误消息不应包含 db 细节
	if strings.Contains(err.Error(), "sql") {
		t.Fatalf("错误信息泄露存储细节: %v", err)
	}
}

// 避免未使用告警
var _ = []string{}
