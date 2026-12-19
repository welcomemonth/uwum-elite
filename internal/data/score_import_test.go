package data

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	rankingv1 "github.com/welcomemonth/uwum-elite/api/ranking/v1"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	rankingbiz "github.com/welcomemonth/uwum-elite/internal/biz/ranking"
	entresult "github.com/welcomemonth/uwum-elite/internal/data/ent/result"
	entresultscore "github.com/welcomemonth/uwum-elite/internal/data/ent/resultscore"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/excel"
)

func buildDataScoreXLSX(t *testing.T, headers []string, rows [][]any) []byte {
	t.Helper()
	cols := make([]excel.Column, len(headers))
	for i, h := range headers {
		cols[i] = excel.Column{Header: h}
	}
	data, err := excel.WriteWorkbook(excel.Sheet{Name: "成绩", Columns: cols, Rows: rows})
	if err != nil {
		t.Fatalf("生成测试 xlsx 失败: %v", err)
	}
	return data
}

func TestScoreImportData_PublishResultsImportBatchAndRollback(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewRankingRepo(d)
	seasonID := newTestSeasonActive(t, d)
	eventPO, err := d.db.Event.Create().
		SetSeasonID(seasonID).SetName("2027 甲级赛").SetLevel("grade_a").SetStatus("registering").Save(ctx)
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
	p1 := newTestPlayer(t, d, "no93001")
	p2 := newTestPlayer(t, d, "no93002")
	now := time.Now().UTC().Truncate(time.Microsecond)
	batch := "batch-data-1"
	results, err := repo.PublishResults(ctx, eventPO.ID, board.ID, []*rankingbiz.Result{
		{
			PlayerID: p1, Award: rankingbiz.AwardChampion, Points: 150, PrizeAmount: 200000,
			Status: rankingbiz.ResultStatusPublished, ImportBatch: &batch,
			Scores: []*rankingbiz.ResultScore{
				{Round: rankingbiz.RoundRegular, JudgeNo: 1, Score: 90},
				{Round: rankingbiz.RoundFinal, JudgeNo: 2, Score: 95},
			},
		},
		{
			PlayerID: p2, Award: rankingbiz.AwardRunnerUp, Points: 120,
			Status: rankingbiz.ResultStatusPublished, ImportBatch: &batch,
		},
	}, now)
	if err != nil || len(results) != 2 {
		t.Fatalf("发布成绩失败: %+v err=%v", results, err)
	}
	got, err := repo.FindResultByID(ctx, results[0].ID)
	if err != nil || got.ImportBatch == nil || *got.ImportBatch != batch || len(got.Scores) != 2 {
		t.Fatalf("成绩落库与 import_batch 异常: %+v err=%v", got, err)
	}
	if n, err := d.db.Result.Query().Where(entresult.ImportBatchEQ(batch)).Count(ctx); err != nil || n != 2 {
		t.Fatalf("results.import_batch 应写入 2 行，实际=%d err=%v", n, err)
	}
	if n, err := d.db.ResultScore.Query().Where(entresultscore.ResultIDEQ(results[0].ID)).Count(ctx); err != nil || n != 2 {
		t.Fatalf("result_scores 应写入 2 行，实际=%d err=%v", n, err)
	}

	// 事务回滚：第二条成绩的评委分违反 (result_id, round, judge_no) 唯一约束，
	// 第一条成绩与评委分也必须一并回滚。
	p3 := newTestPlayer(t, d, "no93003")
	p4 := newTestPlayer(t, d, "no93004")
	rollbackBatch := "batch-rollback"
	_, err = repo.PublishResults(ctx, eventPO.ID, board.ID, []*rankingbiz.Result{
		{
			PlayerID: p3, Award: rankingbiz.AwardGold, Points: 30,
			Status: rankingbiz.ResultStatusPublished, ImportBatch: &rollbackBatch,
			Scores: []*rankingbiz.ResultScore{{Round: rankingbiz.RoundRegular, JudgeNo: 1, Score: 88}},
		},
		{
			PlayerID: p4, Award: rankingbiz.AwardSilver, Points: 20,
			Status: rankingbiz.ResultStatusPublished, ImportBatch: &rollbackBatch,
			Scores: []*rankingbiz.ResultScore{
				{Round: rankingbiz.RoundRegular, JudgeNo: 1, Score: 80},
				{Round: rankingbiz.RoundRegular, JudgeNo: 1, Score: 81},
			},
		},
	}, now.Add(time.Minute))
	if err == nil {
		t.Fatal("重复评委序号应触发唯一约束错误")
	}
	if n, err := d.db.Result.Query().Where(entresult.PlayerIDEQ(p3)).Count(ctx); err != nil || n != 0 {
		t.Fatalf("事务回滚后不应残留第一条成绩: count=%d err=%v", n, err)
	}
	if n, err := d.db.Result.Query().Where(entresult.ImportBatchEQ(rollbackBatch)).Count(ctx); err != nil || n != 0 {
		t.Fatalf("事务回滚后不应残留 import_batch 记录: count=%d err=%v", n, err)
	}
	if n, err := d.db.ResultScore.Query().Count(ctx); err != nil || n != 2 {
		t.Fatalf("事务回滚后 result_scores 应保持 2 行，实际=%d err=%v", n, err)
	}
}

func TestScoreImportData_ConfirmImportPersistsAndRecalculates(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	t.Setenv("ID_CARD_HMAC_KEY", "test-secret")
	seasonID := newTestSeasonActive(t, d)
	scoreRules := `{"base_points":{"champion":100,"runner_up":80,"third":60},"level_weights":{"grade_a":1.0},"size_bands":[{"min_players":2,"factor":1.5},{"min_players":0,"factor":1.0}]}`
	prizeRules := `{"grade_a":{"threshold":2,"high":{"champion":200000},"low":{"champion":100000}},"institution":{"top3":1000000}}`
	eventPO, err := d.db.Event.Create().
		SetSeasonID(seasonID).SetName("2027 甲级赛").SetLevel("grade_a").SetStatus("registering").
		SetScoreRules(scoreRules).SetPrizeRules(prizeRules).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	boardPO, err := d.db.Board.Create().
		SetSeasonID(seasonID).SetLevel("U13").SetDanceType("classical").SetStatus("active").Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	existingHash := playerbiz.HashIDCard("110101201501011001")
	existingPO, err := d.db.Player.Create().
		SetPlayerNo("exist930").SetName("张小雨").SetIDType("id_card").SetIDCardHash(existingHash).Save(ctx)
	if err != nil {
		t.Fatal(err)
	}

	rankingRepo := NewRankingRepo(d)
	eventRepo := NewEventRepo(d)
	seasonRepo := NewSeasonRepo(d)
	playerRepo := NewPlayerRepo(d)
	settingRepo := NewSettingRepo(d)
	rankingUC := rankingbiz.NewRankingUsecase(rankingRepo, seasonRepo, eventRepo, playerRepo, settingRepo, audit.Noop())
	playerUC := playerbiz.NewPlayerUsecase(playerRepo, nil)
	scoreUC := rankingbiz.NewScoreImportUsecase(rankingUC, playerUC)

	// 错误行阻止建档与落库
	bad := buildDataScoreXLSX(t, []string{"姓名", "证件号", "奖项"}, [][]any{
		{"李四", "110101201501011002", "冠军"},
		{"未知外籍", "E99999999", "冠军"},
	})
	_, err = scoreUC.ConfirmImport(ctx, &rankingbiz.ScoreConfirmInput{
		EventID: eventPO.ID, Level: "U13", DanceType: "classical", ImportBatch: "batch-bad", File: bad,
	})
	if err == nil || errors.Reason(err) != rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String() {
		t.Fatalf("错误行应以参数错误拒绝: %v", err)
	}
	if n, _ := d.db.Player.Query().Count(ctx); n != 1 {
		t.Fatalf("错误行不应建档，实际选手数=%d", n)
	}
	if n, _ := d.db.Result.Query().Count(ctx); n != 0 {
		t.Fatalf("错误行不应写成绩，实际=%d", n)
	}

	good := buildDataScoreXLSX(t, []string{"备注", "奖项", "姓名", "晋级决赛", "证件号"}, [][]any{
		{"第一", "冠军", "张小雨", "是", "110101201501011001"},
		{"", "third_place", "李四", "否", "110101201501011002"},
	})
	preview, err := scoreUC.PreviewImport(ctx, &rankingbiz.ScoreImportInput{
		EventID: eventPO.ID, Level: "U13", DanceType: "classical", File: good,
	})
	if err != nil || !preview.CanImport || preview.Matched != 1 || preview.Created != 1 {
		t.Fatalf("预览异常: %+v err=%v", preview, err)
	}
	if n, _ := d.db.Player.Query().Count(ctx); n != 1 {
		t.Fatalf("预览不应写库，实际选手数=%d", n)
	}
	res, err := scoreUC.ConfirmImport(ctx, &rankingbiz.ScoreConfirmInput{
		EventID: eventPO.ID, Level: "U13", DanceType: "classical", ImportBatch: "batch-data-2", File: good,
	})
	if err != nil {
		t.Fatalf("确认导入失败: %v", err)
	}
	if res.ImportBatch != "batch-data-2" || res.CreatedPlayers != 1 || len(res.Results) != 2 {
		t.Fatalf("确认结果异常: %+v", res)
	}
	if n, _ := d.db.Player.Query().Count(ctx); n != 2 {
		t.Fatalf("应新增 1 名选手，实际选手数=%d", n)
	}
	results, err := d.db.Result.Query().Where(entresult.EventIDEQ(eventPO.ID)).All(ctx)
	if err != nil || len(results) != 2 {
		t.Fatalf("results 落库异常: %+v err=%v", results, err)
	}
	byPlayer := make(map[uuid.UUID]*struct {
		award  string
		points int
		prize  int64
		batch  *string
	})
	for _, r := range results {
		if r.ImportBatch == nil || *r.ImportBatch != "batch-data-2" {
			t.Fatalf("import_batch 未落库: %+v", r)
		}
		byPlayer[r.PlayerID] = &struct {
			award  string
			points int
			prize  int64
			batch  *string
		}{r.Award, r.Points, r.PrizeAmount, r.ImportBatch}
	}
	champion := byPlayer[existingPO.ID]
	if champion == nil || champion.award != rankingbiz.AwardChampion || champion.points != 150 || champion.prize != 200000 {
		t.Fatalf("冠军成绩重算异常: %+v", champion)
	}
	// 榜单积分快照、资格与赛事奖金
	if n, _ := d.db.PlayerPoint.Query().Count(ctx); n != 2 {
		t.Fatalf("player_points 重算应生成 2 条，实际=%d", n)
	}
	if n, _ := d.db.FinalQualification.Query().Count(ctx); n < 1 {
		t.Fatalf("final_qualifications 应生成直通/积分资格，实际=%d", n)
	}
	prizes, err := d.db.Prize.Query().All(ctx)
	if err != nil || len(prizes) != 1 || prizes[0].Amount != 200000 || prizes[0].PlayerID == nil || *prizes[0].PlayerID != existingPO.ID ||
		prizes[0].Status != rankingbiz.PrizeStatusPending {
		t.Fatalf("赛事奖金重算异常: %+v err=%v", prizes, err)
	}
	// 榜单与赛事归属校验
	if _, err := scoreUC.ConfirmImport(ctx, &rankingbiz.ScoreConfirmInput{
		EventID: eventPO.ID, Level: "U11", DanceType: "classical", ImportBatch: "batch-x", File: good,
	}); errors.Reason(err) != errors.Reason(rankingbiz.ErrBoardNotFound) {
		t.Fatalf("榜单不存在应返回 ErrBoardNotFound: %v", err)
	}
	_ = boardPO
}
