package data

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	rankingbiz "github.com/welcomemonth/uwum-elite/internal/biz/ranking"
)

func requireRankingDataReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func newTestSeasonActive(t *testing.T, d *Data) uuid.UUID {
	t.Helper()
	po, err := d.db.Season.Create().SetName("2027 赛季").SetStatus("active").Save(context.Background())
	if err != nil {
		t.Fatalf("创建测试赛季失败: %v", err)
	}
	return po.ID
}

func TestRankingRepo_BoardsResultsAndCorrect(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewRankingRepo(d)
	seasonID := newTestSeasonActive(t, d)
	eventPO, err := d.db.Event.Create().
		SetSeasonID(seasonID).
		SetName("2027 甲级赛").
		SetLevel("grade_a").
		SetStatus("registering").
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	eventID := eventPO.ID

	// 榜单 CRUD 与唯一约束
	now := time.Now().UTC().Truncate(time.Microsecond)
	board, err := repo.CreateBoard(ctx, &rankingbiz.Board{
		SeasonID: seasonID, Level: rankingbiz.LevelU13, DanceType: rankingbiz.DanceTypeClassical,
		Status: rankingbiz.BoardStatusActive, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil || board.ID == uuid.Nil {
		t.Fatalf("创建榜单失败: %+v err=%v", board, err)
	}
	_, err = repo.CreateBoard(ctx, &rankingbiz.Board{
		SeasonID: seasonID, Level: rankingbiz.LevelU13, DanceType: rankingbiz.DanceTypeClassical,
		Status: rankingbiz.BoardStatusActive,
	})
	requireRankingDataReason(t, err, errors.Reason(rankingbiz.ErrBoardAlreadyExists))
	gotBoard, err := repo.FindBoardByKey(ctx, seasonID, rankingbiz.LevelU13, rankingbiz.DanceTypeClassical)
	if err != nil || gotBoard.ID != board.ID {
		t.Fatalf("按 key 查询榜单异常: %+v err=%v", gotBoard, err)
	}
	if _, err := repo.FindBoardByID(ctx, uuid.New()); errors.Reason(err) != errors.Reason(rankingbiz.ErrBoardNotFound) {
		t.Fatalf("不存在榜单应返回 ErrBoardNotFound: %v", err)
	}
	published, err := repo.PublishBoard(ctx, board.ID, now.Add(time.Minute))
	if err != nil || published.PublishedAt == nil {
		t.Fatalf("发布榜单失败: %+v err=%v", published, err)
	}
	list, err := repo.ListBoards(ctx, &rankingbiz.BoardFilter{SeasonID: &seasonID})
	if err != nil || len(list) != 1 {
		t.Fatalf("榜单列表异常: %+v err=%v", list, err)
	}

	// 发布成绩 + 评委打分
	p1 := newTestPlayer(t, d, "no92001")
	p2 := newTestPlayer(t, d, "no92002")
	inst := "小天鹅"
	results, err := repo.PublishResults(ctx, eventID, board.ID, []*rankingbiz.Result{
		{
			EventID: eventID, BoardID: board.ID, PlayerID: p1,
			InstitutionNameSnapshot: &inst, Award: rankingbiz.AwardChampion,
			RegularTotal: floatPtr(185), FinalTotal: floatPtr(96),
			Points: 150, PrizeAmount: 200000, AdvancedToFinal: true,
			Status: rankingbiz.ResultStatusPublished, ImportBatch: strPtr("batch-1"),
			Scores: []*rankingbiz.ResultScore{
				{Round: rankingbiz.RoundRegular, JudgeNo: 1, Score: 90},
				{Round: rankingbiz.RoundRegular, JudgeNo: 2, Score: 95},
				{Round: rankingbiz.RoundFinal, JudgeNo: 1, Score: 96},
			},
		},
		{
			EventID: eventID, BoardID: board.ID, PlayerID: p2,
			Award: rankingbiz.AwardRunnerUp, Points: 120,
			Status: rankingbiz.ResultStatusPublished,
		},
	}, now)
	if err != nil || len(results) != 2 {
		t.Fatalf("发布成绩失败: %+v err=%v", results, err)
	}
	gotResult, err := repo.FindResultByID(ctx, results[0].ID)
	if err != nil || len(gotResult.Scores) != 3 || gotResult.Points != 150 || gotResult.RegularTotal == nil || *gotResult.RegularTotal != 185 {
		t.Fatalf("成绩查询异常: %+v err=%v", gotResult, err)
	}
	// 同一赛事同一榜单同一选手不能重复发布
	_, err = repo.PublishResults(ctx, eventID, board.ID, []*rankingbiz.Result{
		{PlayerID: p1, Award: rankingbiz.AwardChampion, Status: rankingbiz.ResultStatusPublished},
	}, now)
	requireRankingDataReason(t, err, errors.Reason(rankingbiz.ErrResultAlreadyPublished))

	// 纠错：旧记录置 corrected，新记录复制评委分并保持唯一 published
	newResult, err := repo.CorrectResult(ctx, results[0].ID, &rankingbiz.Result{
		EventID: eventID, BoardID: board.ID, PlayerID: p1,
		InstitutionNameSnapshot: &inst, Award: rankingbiz.AwardRunnerUp,
		Points: 120, Status: rankingbiz.ResultStatusPublished,
	}, []*rankingbiz.ResultScore{{Round: rankingbiz.RoundRegular, JudgeNo: 1, Score: 88}}, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("纠错失败: %v", err)
	}
	if newResult.ID == results[0].ID || len(newResult.Scores) != 1 || newResult.Award != rankingbiz.AwardRunnerUp {
		t.Fatalf("纠错结果异常: %+v", newResult)
	}
	oldAfter, err := repo.FindResultByID(ctx, results[0].ID)
	if err != nil || oldAfter.Status != rankingbiz.ResultStatusCorrected {
		t.Fatalf("旧成绩状态异常: %+v err=%v", oldAfter, err)
	}
	publishedResults, err := repo.ListResults(ctx, &rankingbiz.ResultFilter{
		EventID: &eventID, BoardID: &board.ID, Status: rankingbiz.ResultStatusPublished,
	})
	if err != nil || len(publishedResults) != 2 {
		t.Fatalf("已发布成绩数量异常: %+v err=%v", publishedResults, err)
	}
	allResults, err := repo.ListResults(ctx, &rankingbiz.ResultFilter{SeasonID: &seasonID, BoardID: &board.ID})
	if err != nil || len(allResults) != 3 {
		t.Fatalf("全部成绩数量异常（含 corrected）: %+v err=%v", allResults, err)
	}
}

func TestRankingRepo_PointsQualificationsPrizesAndInstitutions(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewRankingRepo(d)
	seasonID := newTestSeasonActive(t, d)
	eventPO, err := d.db.Event.Create().
		SetSeasonID(seasonID).
		SetName("2027 超级赛").
		SetLevel("super").
		SetStatus("registering").
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	board, err := repo.CreateBoard(ctx, &rankingbiz.Board{
		SeasonID: seasonID, Level: rankingbiz.LevelU13, DanceType: rankingbiz.DanceTypeClassical,
		Status: rankingbiz.BoardStatusActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	p1 := newTestPlayer(t, d, "no92101")
	p2 := newTestPlayer(t, d, "no92102")
	p3 := newTestPlayer(t, d, "no92103")

	// 选手积分快照 upsert / rank / hidden 过滤
	points := []*rankingbiz.PlayerPoint{
		{SeasonID: seasonID, BoardID: board.ID, PlayerID: p1, TotalPoints: 300, UsedEventIDs: `["` + eventPO.ID.String() + `"]`, Rank: intPtr(1), ComputedAt: &now},
		{SeasonID: seasonID, BoardID: board.ID, PlayerID: p2, TotalPoints: 240, UsedEventIDs: `[]`, Rank: intPtr(2), ComputedAt: &now},
		{SeasonID: seasonID, BoardID: board.ID, PlayerID: p3, TotalPoints: 100, UsedEventIDs: `[]`, Rank: intPtr(3), Hidden: true, DisplayName: strPtr("化名"), ComputedAt: &now},
	}
	if err := repo.SavePlayerPointsSnapshot(ctx, seasonID, board.ID, points); err != nil {
		t.Fatalf("保存积分快照失败: %v", err)
	}
	allPoints, err := repo.ListPlayerPoints(ctx, &rankingbiz.PlayerPointFilter{SeasonID: &seasonID, BoardID: &board.ID, IncludeHidden: true})
	if err != nil || len(allPoints) != 3 {
		t.Fatalf("积分快照数量异常: %+v err=%v", allPoints, err)
	}
	visible, err := repo.ListPlayerPoints(ctx, &rankingbiz.PlayerPointFilter{SeasonID: &seasonID, BoardID: &board.ID})
	if err != nil || len(visible) != 2 {
		t.Fatalf("隐藏选手应被过滤: %+v err=%v", visible, err)
	}
	var p1Point *rankingbiz.PlayerPoint
	for _, p := range allPoints {
		if p.PlayerID == p1 {
			p1Point = p
		}
	}
	if p1Point == nil || p1Point.Rank == nil || *p1Point.Rank != 1 {
		t.Fatalf("未找到 P1 积分快照: %+v", allPoints)
	}
	updated, err := repo.UpdatePlayerPointVisibility(ctx, p1Point.ID, strPtr("展示名"), true, boolPtr(true))
	if err != nil || !updated.Hidden || updated.DisplayName == nil || *updated.DisplayName != "展示名" {
		t.Fatalf("更新展示名/隐藏失败: %+v err=%v", updated, err)
	}
	// 保存新快照：更新已有行并删除不在快照中的 P3
	if err := repo.SavePlayerPointsSnapshot(ctx, seasonID, board.ID, []*rankingbiz.PlayerPoint{
		{SeasonID: seasonID, BoardID: board.ID, PlayerID: p1, TotalPoints: 320, Rank: intPtr(1), ComputedAt: &now},
		{SeasonID: seasonID, BoardID: board.ID, PlayerID: p2, TotalPoints: 240, Rank: intPtr(2), ComputedAt: &now},
	}); err != nil {
		t.Fatalf("更新积分快照失败: %v", err)
	}
	after, err := repo.ListPlayerPoints(ctx, &rankingbiz.PlayerPointFilter{SeasonID: &seasonID, BoardID: &board.ID, IncludeHidden: true})
	if err != nil || len(after) != 2 {
		t.Fatalf("刷新后积分快照数量异常: %+v err=%v", after, err)
	}
	for _, p := range after {
		if p.PlayerID == p1 && (p.TotalPoints != 320 || p.ID != p1Point.ID) {
			t.Fatalf("已有行应保留 ID 并更新积分: %+v", p)
		}
	}

	// 资格：手动 P3 保留；auto P1、points P2 创建；之后清空只取消自动/积分，保留手动
	manual, err := repo.CreateQualification(ctx, &rankingbiz.FinalQualification{
		SeasonID: seasonID, BoardID: board.ID, PlayerID: p3,
		Source: rankingbiz.QualSourceManual, Reason: strPtr("组委会增补"), Status: rankingbiz.QualStatusValid,
	})
	if err != nil {
		t.Fatalf("创建手动资格失败: %v", err)
	}
	_, err = repo.CreateQualification(ctx, &rankingbiz.FinalQualification{
		SeasonID: seasonID, BoardID: board.ID, PlayerID: p3,
		Source: rankingbiz.QualSourceManual, Reason: strPtr("重复"), Status: rankingbiz.QualStatusValid,
	})
	requireRankingDataReason(t, err, errors.Reason(rankingbiz.ErrQualificationAlreadyExists))

	if err := repo.ReconcileQualifications(ctx, seasonID, board.ID,
		[]*rankingbiz.QualificationCandidate{{PlayerID: p1, Reason: "甲级赛第一名直通"}},
		[]*rankingbiz.QualificationCandidate{{PlayerID: p2, Reason: "积分榜前20晋级"}, {PlayerID: p3, Reason: "积分榜前20晋级"}},
		now); err != nil {
		t.Fatalf("资格重算失败: %v", err)
	}
	valid, err := repo.ListQualifications(ctx, &rankingbiz.QualificationFilter{SeasonID: &seasonID, BoardID: &board.ID, Status: rankingbiz.QualStatusValid})
	if err != nil || len(valid) != 3 {
		t.Fatalf("有效资格应 3 条: %+v err=%v", valid, err)
	}
	sourceByPlayer := make(map[uuid.UUID]string)
	for _, q := range valid {
		sourceByPlayer[q.PlayerID] = q.Source
	}
	if sourceByPlayer[p1] != rankingbiz.QualSourceAutoDirect || sourceByPlayer[p2] != rankingbiz.QualSourcePoints || sourceByPlayer[p3] != rankingbiz.QualSourceManual {
		t.Fatalf("资格来源异常: %+v", sourceByPlayer)
	}
	// 清空自动/积分：仅保留手动 P3
	if err := repo.ReconcileQualifications(ctx, seasonID, board.ID, nil, nil, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	valid, err = repo.ListQualifications(ctx, &rankingbiz.QualificationFilter{SeasonID: &seasonID, BoardID: &board.ID, Status: rankingbiz.QualStatusValid})
	if err != nil || len(valid) != 1 || valid[0].PlayerID != p3 || valid[0].Source != rankingbiz.QualSourceManual {
		t.Fatalf("清空后仅应保留手动资格: %+v err=%v", valid, err)
	}
	canceled, err := repo.CancelQualification(ctx, manual.ID, now)
	if err != nil || canceled.Status != rankingbiz.QualStatusCanceled {
		t.Fatalf("取消资格失败: %+v err=%v", canceled, err)
	}
	if _, err := repo.CancelQualification(ctx, uuid.New(), now); errors.Reason(err) != errors.Reason(rankingbiz.ErrQualificationNotFound) {
		t.Fatalf("取消不存在资格应返回 ErrQualificationNotFound: %v", err)
	}

	// 机构积分快照
	if err := repo.SaveInstitutionPoints(ctx, seasonID, []*rankingbiz.InstitutionPoint{
		{SeasonID: seasonID, InstitutionName: "小天鹅", TotalPoints: 560, PlayerCount: 2, Rank: intPtr(1), ComputedAt: &now},
		{SeasonID: seasonID, InstitutionName: "另一机构", TotalPoints: 100, PlayerCount: 1, Rank: intPtr(2), ComputedAt: &now},
	}); err != nil {
		t.Fatalf("保存机构积分失败: %v", err)
	}
	instList, err := repo.ListInstitutionPoints(ctx, seasonID)
	if err != nil || len(instList) != 2 || instList[0].InstitutionName != "小天鹅" || instList[0].TotalPoints != 560 {
		t.Fatalf("机构积分列表异常: %+v err=%v", instList, err)
	}

	// 奖金核算：创建 / 更新 pending / 保留 granted / 删除未匹配 pending
	playerPtr := func(id uuid.UUID) *uuid.UUID { return &id }
	if err := repo.ReconcileEventPrizes(ctx, seasonID, eventPO.ID, board.ID, []*rankingbiz.Prize{
		{PlayerID: playerPtr(p1), Award: rankingbiz.AwardChampion, Amount: 200000},
		{PlayerID: playerPtr(p2), Award: rankingbiz.AwardRunnerUp, Amount: 50000},
	}, now); err != nil {
		t.Fatalf("核算赛事奖金失败: %v", err)
	}
	prizes, err := repo.ListPrizes(ctx, &rankingbiz.PrizeFilter{SeasonID: &seasonID, EventID: &eventPO.ID})
	if err != nil || len(prizes) != 2 {
		t.Fatalf("奖金数量异常: %+v err=%v", prizes, err)
	}
	var prizeP1, prizeP2 *rankingbiz.Prize
	for _, p := range prizes {
		if p.PlayerID != nil && *p.PlayerID == p1 {
			prizeP1 = p
		}
		if p.PlayerID != nil && *p.PlayerID == p2 {
			prizeP2 = p
		}
	}
	granted, err := repo.GrantPrize(ctx, prizeP1.ID, strPtr("现场发放"), now)
	if err != nil || granted.Status != rankingbiz.PrizeStatusGranted || granted.GrantedAt == nil {
		t.Fatalf("发放奖金失败: %+v err=%v", granted, err)
	}
	updatedPrize, err := repo.UpdatePrizeAmount(ctx, prizeP2.ID, 60000, strPtr("调整"), now)
	if err != nil || updatedPrize.Amount != 60000 {
		t.Fatalf("调整奖金失败: %+v err=%v", updatedPrize, err)
	}
	if err := repo.ReconcileEventPrizes(ctx, seasonID, eventPO.ID, board.ID, []*rankingbiz.Prize{
		{PlayerID: playerPtr(p1), Award: rankingbiz.AwardChampion, Amount: 300000},
		{PlayerID: playerPtr(p2), Award: rankingbiz.AwardRunnerUp, Amount: 70000},
		{PlayerID: playerPtr(p3), Award: rankingbiz.AwardThird, Amount: 10000},
	}, now.Add(time.Minute)); err != nil {
		t.Fatalf("再次核算赛事奖金失败: %v", err)
	}
	prizes, err = repo.ListPrizes(ctx, &rankingbiz.PrizeFilter{SeasonID: &seasonID, EventID: &eventPO.ID})
	if err != nil || len(prizes) != 3 {
		t.Fatalf("再次核算后奖金数量异常: %+v err=%v", prizes, err)
	}
	for _, p := range prizes {
		if p.PlayerID == nil {
			continue
		}
		switch *p.PlayerID {
		case p1:
			if p.Status != rankingbiz.PrizeStatusGranted || p.Amount != 200000 {
				t.Fatalf("已发放奖金不应被改写: %+v", p)
			}
		case p2:
			if p.Status != rankingbiz.PrizeStatusPending || p.Amount != 70000 {
				t.Fatalf("待发放奖金应更新金额: %+v", p)
			}
		case p3:
			if p.Status != rankingbiz.PrizeStatusPending || p.Amount != 10000 {
				t.Fatalf("新增奖金异常: %+v", p)
			}
		}
	}

	// 机构奖金
	if err := repo.ReconcileInstitutionPrizes(ctx, seasonID, []*rankingbiz.Prize{
		{InstitutionName: strPtr("小天鹅"), Award: "elite_institution", Amount: 1000000},
	}, now); err != nil {
		t.Fatalf("核算机构奖金失败: %v", err)
	}
	allPrizes, err := repo.ListPrizes(ctx, &rankingbiz.PrizeFilter{SeasonID: &seasonID})
	if err != nil || len(allPrizes) != 4 {
		t.Fatalf("全部奖金数量异常: %+v err=%v", allPrizes, err)
	}

	// 赛季事件与当前赛季
	events, err := repo.ListSeasonEvents(ctx, seasonID)
	if err != nil || len(events) != 1 || events[0].Name != "2027 超级赛" {
		t.Fatalf("赛季事件查询异常: %+v err=%v", events, err)
	}
	current, err := repo.ResolveCurrentSeason(ctx)
	if err != nil || current.ID != seasonID {
		t.Fatalf("当前赛季解析异常: %+v err=%v", current, err)
	}
}

func floatPtr(v float64) *float64 { return &v }
func intPtr(v int) *int           { return &v }
func boolPtr(v bool) *bool        { return &v }
