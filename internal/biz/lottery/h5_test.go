package lottery

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	wechatofficialbiz "github.com/welcomemonth/uwum-elite/internal/biz/wechatofficial"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

type fakeH5OfficialProvider struct {
	states      map[string]bool
	stateSeq    int
	profile     *wechatofficialbiz.Profile
	exchangeErr error
}

func newFakeH5OfficialProvider() *fakeH5OfficialProvider {
	return &fakeH5OfficialProvider{states: map[string]bool{}}
}

func (p *fakeH5OfficialProvider) AppID() string { return "wx-official-test" }

func (p *fakeH5OfficialProvider) BuildAuthorizeURL(redirectURI, state string) string {
	return "https://open.weixin.qq.com/authorize?redirect_uri=" + url.QueryEscape(redirectURI) + "&state=" + url.QueryEscape(state)
}

func (p *fakeH5OfficialProvider) CreateState() (string, error) {
	p.stateSeq++
	state := fmt.Sprintf("state-%d", p.stateSeq)
	p.states[state] = true
	return state, nil
}

func (p *fakeH5OfficialProvider) ConsumeState(state string) bool {
	ok := p.states[state]
	delete(p.states, state)
	return ok
}

func (p *fakeH5OfficialProvider) ExchangeCode(_ context.Context, code string) (*wechatofficialbiz.Profile, error) {
	if p.exchangeErr != nil {
		return nil, p.exchangeErr
	}
	if strings.TrimSpace(code) == "" {
		return nil, wechatofficialbiz.ErrCodeInvalid
	}
	if p.profile != nil {
		cp := *p.profile
		return &cp, nil
	}
	return &wechatofficialbiz.Profile{
		AppID: "wx-official-test", OpenID: "openid-1", UnionID: "union-1",
		Nickname: "微信家长", AvatarURL: "https://avatar.example.com/1.png",
	}, nil
}

func (p *fakeH5OfficialProvider) SignJSAPI(context.Context, string) (*wechatofficialbiz.JSAPIConfig, error) {
	return &wechatofficialbiz.JSAPIConfig{}, nil
}

type fakeH5Users struct {
	userID, identityID uuid.UUID
	calls              int
	lastInput          *userbiz.WechatIdentityInput
}

func (f *fakeH5Users) ResolveOfficialAccountIdentity(_ context.Context, input *userbiz.WechatIdentityInput) (*userbiz.ResolveResult, error) {
	f.calls++
	cp := *input
	f.lastInput = &cp
	return &userbiz.ResolveResult{
		User:     &userbiz.User{ID: f.userID},
		Identity: &userbiz.WechatIdentity{ID: f.identityID},
	}, nil
}

type h5Fixture struct {
	f        *fixture
	uc       *LotteryH5Usecase
	official *fakeH5OfficialProvider
	users    *fakeH5Users
	recorder *fakeImportRecorder
	session  *LotterySession
	token    string
	idCard1  string
	idCard2  string
	now      time.Time
	logs     *bytes.Buffer
}

func newH5Fixture(t *testing.T) *h5Fixture {
	t.Helper()
	t.Setenv("ID_CARD_HMAC_KEY", "h5-test-secret")
	f := newFixture()
	now := time.Date(2027, 5, 1, 10, 0, 0, 0, time.UTC)
	id1, id2 := "110101201501018001", "110101201501018002"
	h1 := playerbiz.HashIDCard(playerbiz.NormalizeIDCardText(id1))
	h2 := playerbiz.HashIDCard(playerbiz.NormalizeIDCardText(id2))
	program1, program2 := "春闺梦", "雀之灵"
	f.players.items[f.p1] = &playerbiz.Player{ID: f.p1, PlayerNo: "no80001", Name: "张三", IDCardHash: &h1}
	f.players.items[f.p2] = &playerbiz.Player{ID: f.p2, PlayerNo: "no80002", Name: "李四", IDCardHash: &h2}

	token := "h5token000000001"
	sessionID := uuid.New()
	linkID := uuid.New()
	startAt := now.Add(-time.Hour)
	endAt := now.Add(time.Hour)
	compTime, venue := "2027-05-02 09:00", "上海国际舞蹈中心"
	session := &LotterySession{
		ID: sessionID, LinkID: linkID, LinkToken: token, LinkStatus: linkbiz.StatusActive,
		EventName: "2027 国舞菁英", Source: SourceExcel, StartAt: &startAt, EndAt: &endAt,
		CompetitionTime: &compTime, CompetitionVenue: &venue, RemindBeforeMinutes: 120,
		Groups: []*LotteryGroup{
			{ID: uuid.New(), SessionID: sessionID, Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5},
			{ID: uuid.New(), SessionID: sessionID, Genre: eventbiz.DanceTypeFolk, AgeGroup: eventbiz.LevelU11, Letter: "A", Size: 5},
		},
		Entries: []*LotteryEntry{
			{ID: uuid.New(), SessionID: sessionID, PlayerID: f.p1, Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "张三", ProgramSnapshot: &program1},
			{ID: uuid.New(), SessionID: sessionID, PlayerID: f.p1, Genre: eventbiz.DanceTypeFolk, AgeGroup: eventbiz.LevelU11, NameSnapshot: "张三", ProgramSnapshot: &program2},
			{ID: uuid.New(), SessionID: sessionID, PlayerID: f.p2, Genre: eventbiz.DanceTypeClassical, AgeGroup: eventbiz.LevelU11, NameSnapshot: "李四"},
		},
		CreatedAt: now, UpdatedAt: now,
	}
	f.repo.items[sessionID] = session
	official := newFakeH5OfficialProvider()
	users := &fakeH5Users{userID: uuid.New(), identityID: uuid.New()}
	recorder := &fakeImportRecorder{}
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	uc := NewLotteryH5Usecase(f.repo, f.players, f.events, official, users, H5Options{
		BaseURL: "https://h5.example.com", AuthMode: H5AuthModeWechat, CookieSecret: "test-cookie-secret",
		Now: func() time.Time { return now },
	}, recorder)
	return &h5Fixture{
		f: f, uc: uc, official: official, users: users, recorder: recorder,
		session: session, token: token, idCard1: id1, idCard2: id2, now: now, logs: &buf,
	}
}

func TestLotteryH5_MetaStatusDisabledAndCompetition(t *testing.T) {
	h := newH5Fixture(t)
	ctx := context.Background()
	meta, err := h.uc.GetH5Meta(ctx, h.token, true)
	if err != nil {
		t.Fatalf("GetH5Meta 失败: %v", err)
	}
	if meta.EventName != "2027 国舞菁英" || meta.Status != H5StatusOngoing || meta.Disabled || !meta.Authorized {
		t.Fatalf("meta 字段异常: %+v", meta)
	}
	if len(meta.Genres) != 2 || meta.Genres[0].Key != "classical" || meta.Genres[0].Label != "古典舞" ||
		meta.Genres[1].Key != "folk" || meta.Genres[1].Label != "民族民间舞" {
		t.Fatalf("genres 异常: %+v", meta.Genres)
	}
	if meta.CompetitionTime != "2027-05-02 09:00" || meta.CompetitionVenue != "上海国际舞蹈中心" {
		t.Fatalf("competition 信息异常: %+v", meta)
	}
	if !meta.ServerTime.Equal(h.now) {
		t.Fatalf("server_time 异常: %v", meta.ServerTime)
	}

	// 赛事关联来源：读取赛事日期/开赛时间/场馆
	h.f.events.items[h.f.eventID] = &eventbiz.Event{
		ID: h.f.eventID, Name: "2027 国舞菁英", Venue: "杭州大剧院",
		EventDate: ptrTime(time.Date(2027, 5, 3, 0, 0, 0, 0, time.Local)),
		Timeline:  eventbiz.EventTimeline{StartAt: ptrTime(time.Date(2027, 5, 3, 14, 30, 0, 0, time.Local))},
	}
	h.f.repo.items[h.session.ID].EventID = &h.f.eventID
	meta, err = h.uc.GetH5Meta(ctx, h.token, false)
	if err != nil {
		t.Fatal(err)
	}
	if meta.CompetitionTime != "2027-05-03 14:30" || meta.CompetitionVenue != "杭州大剧院" || meta.Authorized {
		t.Fatalf("赛事来源 competition 信息异常: %+v", meta)
	}

	// 未开始 / 已结束状态
	future := h.now.Add(time.Hour)
	h.f.repo.items[h.session.ID].StartAt = &future
	meta, _ = h.uc.GetH5Meta(ctx, h.token, true)
	if meta.Status != H5StatusNotStarted {
		t.Fatalf("未开始状态异常: %s", meta.Status)
	}
	past := h.now.Add(-time.Minute)
	h.f.repo.items[h.session.ID].StartAt = nil
	h.f.repo.items[h.session.ID].EndAt = &past
	meta, _ = h.uc.GetH5Meta(ctx, h.token, true)
	if meta.Status != H5StatusEnded {
		t.Fatalf("已结束状态异常: %s", meta.Status)
	}

	// 停用链接：元信息 disabled=true，查询/抽签返回冲突
	h.f.repo.items[h.session.ID].LinkStatus = linkbiz.StatusDisabled
	meta, _ = h.uc.GetH5Meta(ctx, h.token, true)
	if !meta.Disabled {
		t.Fatalf("停用链接应返回 disabled=true: %+v", meta)
	}
	if _, err := h.uc.H5Query(ctx, h.token, h.idCard1); !errors.Is(err, ErrLotteryH5LinkDisabled) {
		t.Fatalf("停用链接查询应返回 ErrLotteryH5LinkDisabled，实际=%v", err)
	}
	if _, err := h.uc.H5Lookup(ctx, h.token, h.idCard1, "张三"); !errors.Is(err, ErrLotteryH5LinkDisabled) {
		t.Fatalf("停用链接 lookup 应返回 ErrLotteryH5LinkDisabled，实际=%v", err)
	}
	if _, err := h.uc.H5Draw(ctx, h.token, "张三", h.idCard1, "", nil); !errors.Is(err, ErrLotteryH5LinkDisabled) {
		t.Fatalf("停用链接抽签应返回 ErrLotteryH5LinkDisabled，实际=%v", err)
	}
	// 无截止时间并清除 start_at，回到 ongoing
	h.f.repo.items[h.session.ID].EndAt = nil
	h.f.repo.items[h.session.ID].StartAt = nil
	h.f.repo.items[h.session.ID].LinkStatus = linkbiz.StatusActive
	if meta, _ := h.uc.GetH5Meta(ctx, h.token, true); meta.Status != H5StatusOngoing {
		t.Fatalf("未配置时间窗口应恒为 ongoing，实际=%s", meta.Status)
	}
	// token 不存在
	if _, err := h.uc.GetH5Meta(ctx, "NO-SUCH-TOKEN", true); !errors.Is(err, ErrLotterySessionNotFound) {
		t.Fatalf("不存在 token 应返回 ErrLotterySessionNotFound，实际=%v", err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestLotteryH5_LookupQueryAndDrawFlow(t *testing.T) {
	h := newH5Fixture(t)
	ctx := context.Background()
	h.f.repo.items[h.session.ID].StartAt = nil
	h.f.repo.items[h.session.ID].EndAt = nil

	// lookup：返回多条记录且不泄露敏感字段
	entries, err := h.uc.H5Lookup(ctx, h.token, " 11010120150101800x ", "张三")
	requireLotteryReason(t, err, "LOTTERY_H5_NOT_MATCHED") // 证件号不匹配
	if entries != nil {
		t.Fatal("不匹配不应返回 entries")
	}
	entries, err = h.uc.H5Lookup(ctx, h.token, " "+h.idCard1+" ", " 张 三 ")
	if err != nil {
		t.Fatalf("lookup 失败: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("lookup 应返回 2 条记录，实际=%d", len(entries))
	}
	if entries[0].Name != "张三" || entries[0].Genre != "classical" || entries[0].GenreLabel != "古典舞" ||
		entries[0].AgeGroup != "U11" || entries[0].Program != "春闺梦" || entries[0].Slot != nil || entries[0].Drawn {
		t.Fatalf("lookup 条目异常: %+v", entries[0])
	}
	if entries[1].Genre != "folk" || entries[1].Program != "雀之灵" {
		t.Fatalf("lookup 第二条异常: %+v", entries[1])
	}
	// 姓名不匹配
	if _, err := h.uc.H5Lookup(ctx, h.token, h.idCard1, "李四"); !errors.Is(err, ErrLotteryH5NotMatched) {
		t.Fatalf("姓名不匹配应返回 ErrLotteryH5NotMatched，实际=%v", err)
	}
	// 证件号未命中
	if _, err := h.uc.H5Query(ctx, h.token, "110101201501018099"); !errors.Is(err, ErrLotteryH5NotMatched) {
		t.Fatalf("证件号未命中应返回 ErrLotteryH5NotMatched，实际=%v", err)
	}
	// 空证件号 400
	if _, err := h.uc.H5Query(ctx, h.token, "  "); err == nil {
		t.Fatal("空证件号应返回错误")
	} else {
		requireLotteryReason(t, err, "INVALID_LOTTERY_SESSION_PARAMETER")
	}

	// query 同 lookup
	qEntries, err := h.uc.H5Query(ctx, h.token, h.idCard1)
	if err != nil || len(qEntries) != 2 {
		t.Fatalf("query 失败: entries=%d err=%v", len(qEntries), err)
	}

	// 两条待抽记录 + genre 留空 -> choose_genre
	res, err := h.uc.H5Draw(ctx, h.token, "张三", h.idCard1, "", nil)
	if err != nil || res.Status != H5DrawStatusChooseGenre {
		t.Fatalf("应返回 choose_genre: res=%+v err=%v", res, err)
	}
	if len(res.Choices) != 2 || res.Choices[0].Key != "classical" || res.Choices[0].Label != "古典舞" ||
		res.Choices[1].Key != "folk" || res.Choices[1].Label != "民族民间舞" {
		t.Fatalf("choices 异常: %+v", res.Choices)
	}
	if h.f.repo.drawCalls != 0 {
		t.Fatalf("choose_genre 阶段不应写槽位: drawCalls=%d", h.f.repo.drawCalls)
	}

	// 指定舞种抽签：记录 drawn_by_user_id / drawn_by_identity_id，写 lottery.drawn 日志
	payload := &H5AuthPayload{UserID: h.users.userID, IdentityID: h.users.identityID}
	res, err = h.uc.H5Draw(ctx, h.token, "张三", h.idCard1, "classical", payload)
	if err != nil || res.Status != H5DrawStatusDrawn {
		t.Fatalf("指定舞种抽签失败: res=%+v err=%v", res, err)
	}
	classical := res.Entries[0]
	if classical.Genre != "classical" || !classical.Drawn || classical.Slot == nil ||
		classical.Slot.Letter != "A" || classical.Slot.No != 1 || classical.AutoDrawn || classical.DrawnAt == nil {
		t.Fatalf("抽签结果异常: %+v", classical)
	}
	if res.Entries[1].Drawn {
		t.Fatalf("同选手另一舞种不应被抽: %+v", res.Entries[1])
	}
	stored := h.f.repo.items[h.session.ID].Entries[0]
	if stored.DrawnByUserID == nil || *stored.DrawnByUserID != h.users.userID ||
		stored.DrawnByIdentityID == nil || *stored.DrawnByIdentityID != h.users.identityID || stored.AutoDrawn {
		t.Fatalf("未记录抽签身份: %+v", stored)
	}
	logs := h.logs.String()
	if !strings.Contains(logs, "event=lottery.drawn") || !strings.Contains(logs, "genre=classical") ||
		!strings.Contains(logs, "age_group=U11") || !strings.Contains(logs, "slot=A1") || !strings.Contains(logs, "auto=false") {
		t.Fatalf("lottery.drawn 日志异常: %s", logs)
	}
	if strings.Contains(logs, "张三") || strings.Contains(logs, h.idCard1) {
		t.Fatalf("抽签日志不应记录姓名/证件号: %s", logs)
	}

	// 已指定舞种再次抽签 -> already_drawn 幂等
	res, err = h.uc.H5Draw(ctx, h.token, "张三", h.idCard1, "classical", payload)
	if err != nil || res.Status != H5DrawStatusAlreadyDrawn {
		t.Fatalf("重复抽签应 already_drawn: res=%+v err=%v", res, err)
	}
	if h.f.repo.drawCalls != 1 {
		t.Fatalf("重复抽签不应再次写槽位: drawCalls=%d", h.f.repo.drawCalls)
	}

	// 只剩 folk 待抽，genre 留空直接抽取
	res, err = h.uc.H5Draw(ctx, h.token, "张三", h.idCard1, "", payload)
	if err != nil || res.Status != H5DrawStatusDrawn {
		t.Fatalf("剩余单舞种应直接抽签: res=%+v err=%v", res, err)
	}
	if res.Entries[1].Slot == nil || !res.Entries[1].Drawn {
		t.Fatalf("folk 应已分配槽位: %+v", res.Entries[1])
	}

	// 全部抽完 -> already_drawn
	res, err = h.uc.H5Draw(ctx, h.token, "张三", h.idCard1, "", payload)
	if err != nil || res.Status != H5DrawStatusAlreadyDrawn {
		t.Fatalf("全部抽完应 already_drawn: res=%+v err=%v", res, err)
	}

	// 非法舞种 400
	if _, err := h.uc.H5Draw(ctx, h.token, "李四", h.idCard2, "ballet", nil); err == nil {
		t.Fatal("非法舞种应返回错误")
	} else {
		requireLotteryReason(t, err, "INVALID_LOTTERY_SESSION_PARAMETER")
	}
	// 姓名/证件号缺失 400
	if _, err := h.uc.H5Draw(ctx, h.token, "  ", h.idCard2, "", nil); err == nil {
		t.Fatal("空姓名应返回错误")
	}
	// 信息不匹配 404
	if _, err := h.uc.H5Draw(ctx, h.token, "李四", h.idCard1, "", nil); !errors.Is(err, ErrLotteryH5NotMatched) {
		t.Fatalf("信息不匹配应返回 ErrLotteryH5NotMatched，实际=%v", err)
	}
	// 未到开始时间 409
	future := h.now.Add(time.Hour)
	h.f.repo.items[h.session.ID].StartAt = &future
	_, err = h.uc.H5Draw(ctx, h.token, "李四", h.idCard2, "", nil)
	if !errors.Is(err, ErrLotteryH5NotStarted) {
		t.Fatalf("未到开始时间应返回 ErrLotteryH5NotStarted，实际=%v", err)
	} else if got := errors.Reason(err); got != "LOTTERY_H5_NOT_STARTED" {
		t.Fatalf("未开始 reason 异常: %s", got)
	}
}

func TestLotteryH5_EndedQueryAutoDrawsAndIsIdempotent(t *testing.T) {
	h := newH5Fixture(t)
	ctx := context.Background()
	startAt := h.now.Add(-2 * time.Hour)
	endAt := h.now.Add(-time.Minute)
	h.f.repo.items[h.session.ID].StartAt = &startAt
	h.f.repo.items[h.session.ID].EndAt = &endAt

	entries, err := h.uc.H5Query(ctx, h.token, h.idCard1)
	if err != nil {
		t.Fatalf("截止后查询失败: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("应返回 2 条: %d", len(entries))
	}
	for _, e := range entries {
		if e.Slot == nil || !e.Drawn || !e.AutoDrawn || e.DrawnAt == nil {
			t.Fatalf("截止后查询应触发自动分配: %+v", e)
		}
	}
	if h.f.repo.autoDrawCalls != 1 {
		t.Fatalf("应触发一次自动分配: %d", h.f.repo.autoDrawCalls)
	}
	logs := h.logs.String()
	if !strings.Contains(logs, "event=lottery.auto_drawn") || !strings.Contains(logs, "drawn=3") ||
		!strings.Contains(logs, "source=h5_query") {
		t.Fatalf("自动分配日志异常: %s", logs)
	}
	if len(h.recorder.entries) != 1 || h.recorder.entries[0].Action != audit.ActionLotteryAutoDraw {
		t.Fatalf("自动分配审计异常: %+v", h.recorder.entries)
	}
	if detail := h.recorder.entries[0].Detail.(map[string]any)["after"].(map[string]any); detail["source"] != "h5_query" || detail["drawn_count"] != 3 {
		t.Fatalf("自动分配审计 detail 异常: %+v", detail)
	}

	// 再次查询不再重复自动分配
	if _, err := h.uc.H5Query(ctx, h.token, h.idCard1); err != nil {
		t.Fatal(err)
	}
	if h.f.repo.autoDrawCalls != 1 {
		t.Fatalf("重复查询不应重复自动分配: %d", h.f.repo.autoDrawCalls)
	}

	// 截止后抽签 -> already_drawn，不手动重抽
	res, err := h.uc.H5Draw(ctx, h.token, "张三", h.idCard1, "", &H5AuthPayload{UserID: h.users.userID})
	if err != nil || res.Status != H5DrawStatusAlreadyDrawn {
		t.Fatalf("截止后抽签应 already_drawn: res=%+v err=%v", res, err)
	}
	if h.f.repo.drawCalls != 0 {
		t.Fatalf("截止后不应手动写抽签: drawCalls=%d", h.f.repo.drawCalls)
	}

	// 槽位不足：告警但不返回错误、不阻塞查询
	h2 := newH5Fixture(t)
	h2.f.repo.autoDrawErr = ErrLotteryNoSlot
	h2.f.repo.items[h2.session.ID].EndAt = &endAt
	entries2, err := h2.uc.H5Query(ctx, h2.token, h2.idCard1)
	if err != nil || len(entries2) != 2 {
		t.Fatalf("槽位不足查询应返回当前结果: entries=%d err=%v", len(entries2), err)
	}
	if entries2[0].Slot != nil || entries2[0].Drawn {
		t.Fatalf("槽位不足不应写入槽位: %+v", entries2[0])
	}
	if !strings.Contains(h2.logs.String(), "event=lottery.auto_drawn_short") || !strings.Contains(h2.logs.String(), "skipped=3") {
		t.Fatalf("槽位不足应输出告警日志: %s", h2.logs.String())
	}
}

func TestLotteryH5_OAuthStateAndCookie(t *testing.T) {
	h := newH5Fixture(t)
	ctx := context.Background()

	// 微信授权模式：生成 state 与授权跳转 URL
	start, err := h.uc.H5AuthStart(ctx, h.token)
	if err != nil || start.Immediate || start.State == "" {
		t.Fatalf("H5AuthStart 异常: %+v err=%v", start, err)
	}
	parsedAuthURL, err := url.Parse(start.RedirectURL)
	if err != nil {
		t.Fatal(err)
	}
	if got := parsedAuthURL.Query().Get("redirect_uri"); got != "https://h5.example.com/h5/lottery/"+h.token+"/auth/callback" {
		t.Fatalf("授权跳转应使用 H5 地址派生回调地址: %q", got)
	}
	// state 错误 -> 失败
	if _, err := h.uc.H5AuthCallback(ctx, h.token, "mock-code", "wrong-state"); !errors.Is(err, wechatofficialbiz.ErrStateInvalid) {
		t.Fatalf("错误 state 应返回 ErrStateInvalid，实际=%v", err)
	}
	// 正确 state + code -> 解析统一身份
	payload, err := h.uc.H5AuthCallback(ctx, h.token, "mock-code", start.State)
	if err != nil {
		t.Fatalf("H5AuthCallback 失败: %v", err)
	}
	if payload.UserID != h.users.userID || payload.IdentityID != h.users.identityID ||
		payload.OpenID != "openid-1" || payload.UnionID != "union-1" || payload.Nickname != "微信家长" {
		t.Fatalf("授权载荷异常: %+v", payload)
	}
	if h.users.calls != 1 || h.users.lastInput.AppType != userbiz.AppTypeOfficialAccount ||
		h.users.lastInput.AppID != "wx-official-test" || h.users.lastInput.OpenID != "openid-1" {
		t.Fatalf("统一身份解析入参异常: calls=%d input=%+v", h.users.calls, h.users.lastInput)
	}
	// state 一次性：重放失败
	if _, err := h.uc.H5AuthCallback(ctx, h.token, "mock-code", start.State); !errors.Is(err, wechatofficialbiz.ErrStateInvalid) {
		t.Fatalf("state 重放应返回 ErrStateInvalid，实际=%v", err)
	}

	// 签发并校验 7 天 HttpOnly Cookie 值（绑定当前 token）
	value, err := h.uc.IssueAuthCookie(h.token, payload, h.now)
	if err != nil || value == "" {
		t.Fatalf("IssueAuthCookie 失败: %v", err)
	}
	got, ok := h.uc.ParseAuthCookie(h.token, value, h.now.Add(6*24*time.Hour))
	if !ok || got.UserID != payload.UserID || got.IdentityID != payload.IdentityID {
		t.Fatalf("Cookie 解析失败: got=%+v ok=%v", got, ok)
	}
	if got.ExpiresAt != h.now.Add(7*24*time.Hour).Unix() {
		t.Fatalf("Cookie 有效期应为 7 天: exp=%d", got.ExpiresAt)
	}
	if _, ok := h.uc.ParseAuthCookie(h.token, value, h.now.Add(8*24*time.Hour)); ok {
		t.Fatal("过期 Cookie 应校验失败")
	}
	if _, ok := h.uc.ParseAuthCookie("other-token", value, h.now); ok {
		t.Fatal("换 token 的 Cookie 应校验失败")
	}
	if _, ok := h.uc.ParseAuthCookie(h.token, value+"tampered", h.now); ok {
		t.Fatal("篡改签名 Cookie 应校验失败")
	}

	// open 调试模式：直接回跳 H5 页面
	open := NewLotteryH5Usecase(h.f.repo, h.f.players, h.f.events, h.official, h.users, H5Options{
		BaseURL: "https://h5.example.com/", AuthMode: H5AuthModeOpen,
	}, h.recorder)
	start2, err := open.H5AuthStart(ctx, h.token)
	if err != nil || !start2.Immediate || start2.State != "" ||
		start2.RedirectURL != "https://h5.example.com/lottery/"+h.token {
		t.Fatalf("open 模式 H5AuthStart 异常: %+v err=%v", start2, err)
	}
	if !open.H5OpenAuth() || open.H5AuthMode() != H5AuthModeOpen {
		t.Fatal("open 模式标识异常")
	}
	// 停用链接授权跳转拒绝
	h.f.repo.items[h.session.ID].LinkStatus = linkbiz.StatusDisabled
	if _, err := h.uc.H5AuthStart(ctx, h.token); !errors.Is(err, ErrLotteryH5LinkDisabled) {
		t.Fatalf("停用链接授权应返回 ErrLotteryH5LinkDisabled，实际=%v", err)
	}
}
