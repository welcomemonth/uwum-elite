package data

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	judgebiz "github.com/welcomemonth/uwum-elite/internal/biz/judge"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	lotentry "github.com/welcomemonth/uwum-elite/internal/data/ent/lotteryentry"
	entplayer "github.com/welcomemonth/uwum-elite/internal/data/ent/player"
	entlink "github.com/welcomemonth/uwum-elite/internal/data/ent/publiclink"
)

// newJudgeTestEvent 创建带比赛日期的测试赛事。
func newJudgeTestEvent(t *testing.T, d *Data, date time.Time) uuid.UUID {
	t.Helper()
	po, err := d.db.Event.Create().
		SetSeasonID(uuid.New()).
		SetName("评委评分测试赛事").
		SetLevel("grade_a").
		SetStatus(string(eventbiz.EventStatusOngoing)).
		SetEventDate(date).
		SetStartAt(date).
		Save(context.Background())
	if err != nil {
		t.Fatalf("创建测试赛事失败: %v", err)
	}
	return po.ID
}

func TestJudgeRepo_CreateLinkAndQueries(t *testing.T) {
	d := newTestData(t)
	repo := NewJudgeRepo(d)
	ctx := context.Background()
	eventID := newJudgeTestEvent(t, d, time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	adminID := uuid.New()
	created, err := repo.CreateLink(ctx, &judgebiz.ScoringLink{
		EventID:          eventID,
		LinkToken:        "judgetoken00000001",
		EventName:        "评委评分测试赛事",
		EventStatus:      string(eventbiz.EventStatusOngoing),
		EventDate:        judgeTimePtr(time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)),
		CreatedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("创建评分链接失败: %v", err)
	}
	if created.ID == uuid.Nil || created.LinkID == uuid.Nil || created.LinkToken != "judgetoken00000001" {
		t.Fatalf("创建结果异常: %+v", created)
	}
	// public_links 同步创建且 kind/auth_policy 正确
	linkPO, err := d.db.PublicLink.Query().Where(entlink.IDEQ(created.LinkID)).Only(ctx)
	if err != nil {
		t.Fatalf("关联 public_links 未创建: %v", err)
	}
	if linkPO.Kind != linkbiz.KindJudgeScore || linkPO.AuthPolicy != linkbiz.AuthPolicyNone || linkPO.Status != linkbiz.StatusActive {
		t.Fatalf("public_links 字段异常: %+v", linkPO)
	}
	if linkPO.Title == nil || *linkPO.Title != "评委评分测试赛事" {
		t.Fatalf("public_links 标题异常: %+v", linkPO.Title)
	}

	// token 冲突
	otherEvent := newJudgeTestEvent(t, d, time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC))
	_, err = repo.CreateLink(ctx, &judgebiz.ScoringLink{
		EventID: otherEvent, LinkToken: "judgetoken00000001", EventName: "另一场",
	})
	if !errors.Is(err, judgebiz.ErrLinkTokenConflict) {
		t.Fatalf("重复 token 应返回 ErrLinkTokenConflict，实际=%v", err)
	}
	// 同赛事重复创建
	_, err = repo.CreateLink(ctx, &judgebiz.ScoringLink{
		EventID: eventID, LinkToken: "judgetoken00000002", EventName: "重复赛事",
	})
	if !errors.Is(err, judgebiz.ErrScoringLinkAlreadyExists) {
		t.Fatalf("重复赛事应返回 ErrScoringLinkAlreadyExists，实际=%v", err)
	}
	// 重复创建后不应残留额外 public_links
	count, err := d.db.PublicLink.Query().Where(entlink.KindEQ(linkbiz.KindJudgeScore)).Count(ctx)
	if err != nil || count != 1 {
		t.Fatalf("public_links 数量应为 1，实际=%d err=%v", count, err)
	}

	byID, err := repo.FindLinkByID(ctx, created.ID)
	if err != nil || byID.EventID != eventID || byID.EventName != "评委评分测试赛事" || byID.LinkToken != "judgetoken00000001" {
		t.Fatalf("FindLinkByID 异常: link=%+v err=%v", byID, err)
	}
	if byID.EventDate == nil || byID.EventStartAt == nil {
		t.Fatalf("应带出赛事日期与开始时间: %+v", byID)
	}
	byToken, err := repo.FindLinkByToken(ctx, "judgetoken00000001")
	if err != nil || byToken.ID != created.ID {
		t.Fatalf("FindLinkByToken 异常: link=%+v err=%v", byToken, err)
	}
	byEvent, err := repo.FindLinkByEvent(ctx, eventID)
	if err != nil || byEvent.ID != created.ID {
		t.Fatalf("FindLinkByEvent 异常: link=%+v err=%v", byEvent, err)
	}
	if _, err := repo.FindLinkByToken(ctx, "missing"); !errors.Is(err, judgebiz.ErrScoringLinkNotFound) {
		t.Fatalf("无效 token 应返回 ErrScoringLinkNotFound，实际=%v", err)
	}
	if _, err := repo.FindLinkByID(ctx, uuid.New()); !errors.Is(err, judgebiz.ErrScoringLinkNotFound) {
		t.Fatalf("不存在 ID 应返回 ErrScoringLinkNotFound，实际=%v", err)
	}

	filterEvent := eventID
	list, err := repo.ListLinks(ctx, &judgebiz.LinkFilter{EventID: &filterEvent}, biz.ListLimit(10))
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("按赛事过滤列表异常: list=%+v err=%v", list, err)
	}
	otherFilter := otherEvent
	list, err = repo.ListLinks(ctx, &judgebiz.LinkFilter{EventID: &otherFilter}, biz.ListLimit(10))
	if err != nil || len(list) != 0 {
		t.Fatalf("另一赛事列表应为空: list=%+v err=%v", list, err)
	}
	all, err := repo.ListLinks(ctx, nil, biz.ListLimit(10))
	if err != nil || len(all) != 1 {
		t.Fatalf("全量列表异常: len=%d err=%v", len(all), err)
	}
}

func judgeTimePtr(t time.Time) *time.Time { return &t }

func judgeStrPtr(v string) *string { return &v }
func judgeIntPtr(v int) *int       { return &v }

func TestJudgeRepo_PerformersReadinessAndFilter(t *testing.T) {
	d := newTestData(t)
	repo := NewJudgeRepo(d)
	ctx := context.Background()
	eventID := newJudgeTestEvent(t, d, time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	// 无抽签会话
	entries, ready, err := repo.Performers(ctx, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical)
	if err != nil || ready || len(entries) != 0 {
		t.Fatalf("无抽签会话应返回空且未就绪: entries=%d ready=%v err=%v", len(entries), ready, err)
	}
	sess, err := d.db.LotterySession.Create().
		SetLinkID(uuid.New()).
		SetEventID(eventID).
		SetEventName("评委评分测试赛事").
		SetSource("event").
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p1 := newTestPlayer(t, d, "no70001")
	p2 := newTestPlayer(t, d, "no70002")
	p3 := newTestPlayer(t, d, "no70003")
	inst, program := "机构甲", "春闺梦"
	// p1 古典 U11 A-2；p2 古典 U11 B-1；p3 民族 U11 未抽签
	if _, err := d.db.LotteryEntry.Create().
		SetSessionID(sess.ID).SetPlayerID(p1).SetGenre(eventbiz.DanceTypeClassical).SetAgeGroup(eventbiz.LevelU11).
		SetNameSnapshot("张三").SetInstitutionSnapshot(inst).SetProgramSnapshot(program).
		SetGroupLetter("A").SetSlotNo(2).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.LotteryEntry.Create().
		SetSessionID(sess.ID).SetPlayerID(p2).SetGenre(eventbiz.DanceTypeClassical).SetAgeGroup(eventbiz.LevelU11).
		SetNameSnapshot("李四").SetGroupLetter("B").SetSlotNo(1).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.LotteryEntry.Create().
		SetSessionID(sess.ID).SetPlayerID(p3).SetGenre(eventbiz.DanceTypeFolk).SetAgeGroup(eventbiz.LevelU11).
		SetNameSnapshot("王五").Save(ctx); err != nil {
		t.Fatal(err)
	}
	// 整场存在未抽条目 -> ready=false，但古典 U11 已抽条目仍返回
	entries, ready, err = repo.Performers(ctx, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical)
	if err != nil || ready || len(entries) != 2 {
		t.Fatalf("未抽完应为未就绪且返回已匹配条目: len=%d ready=%v err=%v", len(entries), ready, err)
	}
	if entries[0].PlayerID != p1 || entries[0].GroupLetter != "A" || entries[0].SlotNo != 2 ||
		entries[0].Institution != "机构甲" || entries[0].Program != "春闺梦" {
		t.Fatalf("条目字段映射异常: %+v", entries[0])
	}
	// 选手头像路径应带出，供给 H5 展示
	if _, err := d.db.Player.Update().Where(entplayer.IDEQ(p1)).SetAvatarPath("avatars/no70001/a.jpg").Save(ctx); err != nil {
		t.Fatal(err)
	}
	entries, _, err = repo.Performers(ctx, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical)
	if err != nil {
		t.Fatal(err)
	}
	var avatarPath string
	for _, e := range entries {
		if e.PlayerID == p1 {
			avatarPath = e.AvatarPath
		}
	}
	if avatarPath != "avatars/no70001/a.jpg" {
		t.Fatalf("选手头像路径映射异常: %q", avatarPath)
	}
	// 补全民族舞种抽签后整场就绪
	if _, err := d.db.LotteryEntry.Update().
		Where(lotentry.PlayerIDEQ(p3)).
		SetGroupLetter("A").SetSlotNo(1).Save(ctx); err != nil {
		t.Fatal(err)
	}
	entries, ready, err = repo.Performers(ctx, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical)
	if err != nil || !ready || len(entries) != 2 {
		t.Fatalf("抽签完成应为就绪: len=%d ready=%v err=%v", len(entries), ready, err)
	}
	// 不存在的组合返回空且就绪
	entries, ready, err = repo.Performers(ctx, eventID, eventbiz.LevelU15, eventbiz.DanceTypeClassical)
	if err != nil || !ready || len(entries) != 0 {
		t.Fatalf("空组合应返回空列表: len=%d ready=%v err=%v", len(entries), ready, err)
	}
}

func TestJudgeRepo_DevicesAndScores(t *testing.T) {
	d := newTestData(t)
	repo := NewJudgeRepo(d)
	ctx := context.Background()
	eventID := newJudgeTestEvent(t, d, time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC))
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	cutoff := now.Add(-judgebiz.HeartbeatTTL)

	// 注册 3 台设备
	for i, deviceID := range []string{"dev-1", "dev-2", "dev-3"} {
		if _, err := repo.MutateDevices(ctx, eventID, cutoff, func(list []*judgebiz.Device) ([]*judgebiz.Device, *judgebiz.JudgeScore, error) {
			if len(list) != i {
				t.Fatalf("设备数量异常: want=%d got=%d", i, len(list))
			}
			list = append(list, &judgebiz.Device{
				EventID: eventID, DeviceID: deviceID, SlotNo: i + 1,
				LastSeenAt: now, CreatedAt: now, UpdatedAt: now,
			})
			return list, nil, nil
		}); err != nil {
			t.Fatalf("注册设备 %s 失败: %v", deviceID, err)
		}
	}
	// 第 4 台设备：唯一约束 slot_no 冲突映射 ErrDeviceLimitReached（模拟席位冲突）
	if _, err := repo.MutateDevices(ctx, eventID, cutoff, func(list []*judgebiz.Device) ([]*judgebiz.Device, *judgebiz.JudgeScore, error) {
		list = append(list, &judgebiz.Device{
			EventID: eventID, DeviceID: "dev-4", SlotNo: 1,
			LastSeenAt: now, CreatedAt: now, UpdatedAt: now,
		})
		return list, nil, nil
	}); !errors.Is(err, judgebiz.ErrDeviceLimitReached) {
		t.Fatalf("slot 冲突应返回 ErrDeviceLimitReached，实际=%v", err)
	}
	active, err := repo.ListActiveDevices(ctx, eventID, cutoff)
	if err != nil || len(active) != 3 {
		t.Fatalf("在线设备应为 3 台: len=%d err=%v", len(active), err)
	}
	if active[0].SlotNo != 1 || active[2].SlotNo != 3 {
		t.Fatalf("设备应按 slot_no 排序: %+v", active)
	}
	found, err := repo.FindDevice(ctx, eventID, "dev-2")
	if err != nil || found == nil || found.SlotNo != 2 {
		t.Fatalf("FindDevice 异常: device=%+v err=%v", found, err)
	}
	missing, err := repo.FindDevice(ctx, eventID, "dev-x")
	if err != nil || missing != nil {
		t.Fatalf("不存在设备应返回 nil: device=%+v err=%v", missing, err)
	}

	// 写入评分并推进设备进度（含 scope/index/pending）
	playerID := newTestPlayer(t, d, "no71001")
	level, dance, round := eventbiz.LevelU11, eventbiz.DanceTypeClassical, judgebiz.RoundRegular
	devices, err := repo.MutateDevices(ctx, eventID, cutoff, func(list []*judgebiz.Device) ([]*judgebiz.Device, *judgebiz.JudgeScore, error) {
		d1 := list[0]
		d1.LastSeenAt = now
		d1.CurrentLevel, d1.CurrentDanceType, d1.CurrentRound = judgeStrPtr(level), judgeStrPtr(dance), judgeStrPtr(round)
		d1.CurrentIndex = 2
		d1.Pending = true
		score := &judgebiz.JudgeScore{
			EventID: eventID, Level: level, DanceType: dance, Round: round,
			PlayerID: playerID, JudgeNo: d1.SlotNo, Score: 82.3, DeviceID: d1.DeviceID, CreatedAt: now,
		}
		return list, score, nil
	})
	if err != nil {
		t.Fatalf("写入评分失败: %v", err)
	}
	if len(devices) != 3 || devices[0].CurrentIndex != 2 || !devices[0].Pending || devices[0].CurrentLevel == nil {
		t.Fatalf("设备进度持久化异常: %+v", devices[0])
	}
	gotScore, err := repo.FindScore(ctx, eventID, level, dance, round, playerID, 1)
	if err != nil || gotScore == nil || gotScore.Score != 82.3 || gotScore.DeviceID != "dev-1" || gotScore.ID == uuid.Nil {
		t.Fatalf("FindScore 异常: score=%+v err=%v", gotScore, err)
	}
	missingScore, err := repo.FindScore(ctx, eventID, level, dance, round, playerID, 2)
	if err != nil || missingScore != nil {
		t.Fatalf("不存在评分应返回 nil: score=%+v err=%v", missingScore, err)
	}
	// 重复评分唯一约束映射 ErrScoreAlreadySubmitted，且事务回滚（设备待提交标记不落库）
	_, err = repo.MutateDevices(ctx, eventID, cutoff, func(list []*judgebiz.Device) ([]*judgebiz.Device, *judgebiz.JudgeScore, error) {
		list[1].Pending = true
		score := &judgebiz.JudgeScore{
			EventID: eventID, Level: level, DanceType: dance, Round: round,
			PlayerID: playerID, JudgeNo: 1, Score: 90, DeviceID: "dev-1", CreatedAt: now,
		}
		return list, score, nil
	})
	if !errors.Is(err, judgebiz.ErrScoreAlreadySubmitted) {
		t.Fatalf("重复评分应返回 ErrScoreAlreadySubmitted，实际=%v", err)
	}
	d2, err := repo.FindDevice(ctx, eventID, "dev-2")
	if err != nil || d2.Pending {
		t.Fatalf("重复评分事务应回滚设备变更: %+v err=%v", d2, err)
	}
	list, err := repo.ListScores(ctx, eventID, level, dance, round)
	if err != nil || len(list) != 1 || list[0].JudgeNo != 1 {
		t.Fatalf("ListScores 异常: len=%d err=%v", len(list), err)
	}

	// 清理超时设备：dev-3 在 cutoff 之前，再次 Mutate 时应被删除；传入 cutoff 晚于 dev-3 心跳
	later := now.Add(61 * time.Second)
	// 先让 dev-1/dev-2 心跳保持在线
	if _, err := repo.MutateDevices(ctx, eventID, now.Add(-judgebiz.HeartbeatTTL), func(list []*judgebiz.Device) ([]*judgebiz.Device, *judgebiz.JudgeScore, error) {
		for _, dev := range list {
			if dev.DeviceID == "dev-1" || dev.DeviceID == "dev-2" {
				dev.LastSeenAt = later
			}
		}
		return list, nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	remaining, err := repo.ListActiveDevices(ctx, eventID, later.Add(-judgebiz.HeartbeatTTL))
	if err != nil || len(remaining) != 2 {
		t.Fatalf("超时设备过滤异常: len=%d err=%v", len(remaining), err)
	}
	// 事务内清理过期设备：cutoff 取 later 时 dev-3 被删除，仅保留 2 台
	after, err := repo.MutateDevices(ctx, eventID, later, func(list []*judgebiz.Device) ([]*judgebiz.Device, *judgebiz.JudgeScore, error) {
		return list, nil, nil
	})
	if err != nil || len(after) != 2 {
		t.Fatalf("超时设备清理异常: len=%d err=%v", len(after), err)
	}
	if _, err := repo.FindDevice(ctx, eventID, "dev-3"); err != nil {
		t.Fatal(err)
	} else if d3, _ := repo.FindDevice(ctx, eventID, "dev-3"); d3 != nil {
		t.Fatalf("超时设备应已被删除: %+v", d3)
	}
}
