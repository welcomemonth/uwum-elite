package ranking

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	rankingv1 "github.com/welcomemonth/uwum-elite/api/ranking/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/excel"
	"github.com/xuri/excelize/v2"
)

// importPlayerRepo 是支持证件号哈希匹配与建档的内存版 PlayerRepo。
type importPlayerRepo struct {
	items       map[uuid.UUID]*playerbiz.Player
	createCalls int
}

func newImportPlayerRepo() *importPlayerRepo {
	return &importPlayerRepo{items: make(map[uuid.UUID]*playerbiz.Player)}
}

func (r *importPlayerRepo) FindByID(_ context.Context, id uuid.UUID) (*playerbiz.Player, error) {
	p, ok := r.items[id]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	cp := *p
	return &cp, nil
}

func (r *importPlayerRepo) FindByPlayerNo(_ context.Context, no string) (*playerbiz.Player, error) {
	for _, p := range r.items {
		if p.PlayerNo == no {
			cp := *p
			return &cp, nil
		}
	}
	return nil, playerbiz.ErrPlayerNotFound
}

func (r *importPlayerRepo) FindByIDCardHash(_ context.Context, hash string) (*playerbiz.Player, error) {
	for _, p := range r.items {
		if p.IDCardHash != nil && *p.IDCardHash == hash {
			cp := *p
			return &cp, nil
		}
	}
	return nil, playerbiz.ErrPlayerNotFound
}

func (r *importPlayerRepo) ListPlayers(context.Context, ...biz.ListOption) ([]*playerbiz.Player, error) {
	out := make([]*playerbiz.Player, 0, len(r.items))
	for _, p := range r.items {
		cp := *p
		out = append(out, &cp)
	}
	return out, nil
}

func (r *importPlayerRepo) CreatePlayer(_ context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	r.createCalls++
	for _, existing := range r.items {
		if existing.PlayerNo == p.PlayerNo {
			return nil, playerbiz.ErrPlayerNoConflict
		}
		if p.IDCardHash != nil && existing.IDCardHash != nil && *existing.IDCardHash == *p.IDCardHash {
			return nil, playerbiz.ErrPlayerIDCardExists
		}
	}
	cp := *p
	if cp.ID == uuid.Nil {
		cp.ID = uuid.New()
	}
	if cp.IDType == "" {
		cp.IDType = playerbiz.IDTypeIDCard
	}
	now := time.Now().UTC()
	cp.CreatedAt = now
	cp.UpdatedAt = now
	r.items[cp.ID] = &cp
	out := cp
	return &out, nil
}

func (r *importPlayerRepo) UpdatePlayer(_ context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	existing, ok := r.items[p.ID]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	cp := *p
	cp.CreatedAt = existing.CreatedAt
	r.items[p.ID] = &cp
	out := cp
	return &out, nil
}

// scoreAuditRecorder 记录审计条目，便于断言动作与 detail。
type scoreAuditRecorder struct {
	entries []audit.Entry
	err     error
}

func (r *scoreAuditRecorder) Record(_ context.Context, e audit.Entry) error {
	if r.err != nil {
		return r.err
	}
	r.entries = append(r.entries, e)
	return nil
}

func (r *scoreAuditRecorder) find(action string) *audit.Entry {
	for i := range r.entries {
		if r.entries[i].Action == action {
			return &r.entries[i]
		}
	}
	return nil
}

type scoreImportFixture struct {
	uc         *ScoreImportUsecase
	ranking    *RankingUsecase
	repo       *fakeRankingRepo
	events     *fakeEventRepo
	seasons    *fakeSeasonRepo
	players    *importPlayerRepo
	rec        *scoreAuditRecorder
	seasonID   uuid.UUID
	eventID    uuid.UUID
	boardID    uuid.UUID
	existingID uuid.UUID
	passportID uuid.UUID
}

func newScoreImportFixture(t *testing.T) *scoreImportFixture {
	t.Helper()
	t.Setenv("ID_CARD_HMAC_KEY", "test-secret")
	seasonID := uuid.New()
	eventID := uuid.New()
	boardID := uuid.New()
	scoreRules := `{"base_points":{"champion":100,"runner_up":80,"third":60,"elite_dancer":40,"special_gold":35,"gold":30,"silver":20},"level_weights":{"grade_a":1.0,"super":1.5},"size_bands":[{"min_players":3,"factor":1.5},{"min_players":0,"factor":1.0}]}`
	prizeRules := `{"grade_a":{"threshold":3,"high":{"champion":200000},"low":{"champion":100000}},"super":{"threshold":2,"high":{"champion":300000,"runner_up":150000},"low":{"champion":200000,"runner_up":100000}},"institution":{"top3":1000000}}`
	seasons := &fakeSeasonRepo{items: map[uuid.UUID]*seasonbiz.Season{
		seasonID: {ID: seasonID, Name: "2027 赛季", Status: seasonbiz.SeasonStatusActive},
	}}
	events := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{
		eventID: {
			ID: eventID, SeasonID: seasonID, Name: "2027 甲级赛", Level: eventbiz.EventLevelGradeA,
			ScoreRules: scoreRules, PrizeRules: prizeRules,
		},
	}}
	players := newImportPlayerRepo()
	existingID := uuid.New()
	passportID := uuid.New()
	existingHash := playerbiz.HashIDCard("110101201501011001")
	passportHash := playerbiz.HashIDCard("P1234567")
	players.items[existingID] = &playerbiz.Player{
		ID: existingID, PlayerNo: "exist001", Name: "张小雨",
		IDCardHash: &existingHash, IDType: playerbiz.IDTypeIDCard,
	}
	players.items[passportID] = &playerbiz.Player{
		ID: passportID, PlayerNo: "pass001", Name: "外籍选手",
		IDCardHash: &passportHash, IDType: playerbiz.IDTypePassport,
	}
	repo := newFakeRankingRepo()
	repo.boards[boardID] = &Board{
		ID: boardID, SeasonID: seasonID, Level: LevelU13, DanceType: DanceTypeClassical, Status: BoardStatusActive,
	}
	repo.seasonEvents = []*SeasonEvent{{
		ID: eventID, Name: "2027 甲级赛", Level: eventbiz.EventLevelGradeA,
		ScoreRules: scoreRules, PrizeRules: prizeRules,
	}}
	repo.currentSeason = &SeasonInfo{ID: seasonID, Name: "2027 赛季"}
	rec := &scoreAuditRecorder{}
	rankingUC := NewRankingUsecase(repo, seasons, events, players, nil, rec)
	playerUC := playerbiz.NewPlayerUsecase(players, nil)
	uc := NewScoreImportUsecase(rankingUC, playerUC)
	return &scoreImportFixture{
		uc: uc, ranking: rankingUC, repo: repo, events: events, seasons: seasons,
		players: players, rec: rec, seasonID: seasonID, eventID: eventID, boardID: boardID,
		existingID: existingID, passportID: passportID,
	}
}

func buildScoreXLSX(t *testing.T, headers []string, rows [][]any) []byte {
	t.Helper()
	cols := make([]excel.Column, len(headers))
	for i, h := range headers {
		cols[i] = excel.Column{Header: h}
	}
	data, err := excel.WriteWorkbook(excel.Sheet{Name: "成绩导入", Columns: cols, Rows: rows})
	if err != nil {
		t.Fatalf("生成测试 xlsx 失败: %v", err)
	}
	return data
}

func TestBuildScoreImportTemplate(t *testing.T) {
	data, err := BuildScoreImportTemplate()
	if err != nil {
		t.Fatalf("生成模板失败: %v", err)
	}
	rows, err := excel.ReadRows(data)
	if err != nil {
		t.Fatalf("解析模板失败: %v", err)
	}
	want := []string{"姓名", "证件号", "奖项", "晋级决赛", "备注"}
	if len(rows) == 0 || len(rows[0]) != len(want) {
		t.Fatalf("模板首行表头异常: %+v", rows)
	}
	for i, h := range want {
		if rows[0][i] != h {
			t.Fatalf("模板第 %d 列期望 %s，实际 %s", i+1, h, rows[0][i])
		}
	}
	f, err := excelize.OpenReader(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("打开模板工作簿失败: %v", err)
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) < 2 {
		t.Fatalf("模板应包含填写说明工作表，实际=%v", sheets)
	}
}

func TestScoreImportPreview_HeaderAliasesNoWritesAndErrorRows(t *testing.T) {
	f := newScoreImportFixture(t)
	ctx := context.Background()
	headers := []string{"备注", "奖项", "姓名", "晋级决赛", "证件号"}
	rows := [][]any{
		{"初赛第一", "冠军", "张小羽", "是", "110101201501011001"},     // 已匹配（姓名不一致产生 warning）
		{"", "third_place", "李四", "否", "110101201501011002"}, // 大陆身份证待建档
		{"", "二等奖", "王五", "是", "110101201501011003"},         // 大陆身份证待建档
		{"", "金奖", "赵六", "0", "110101201501011004"},          // 大陆身份证待建档
		{"", "冠军", "外籍选手", "否", "P1234567"},                  // 已匹配护照选手
		{"", "冠军", "未知外籍", "否", "E99999999"},                 // 护照未建档 -> 错误
		{"", "最佳人气", "钱七", "否", "110101201501011005"},        // 非法奖项 -> 错误
		{"", "冠军", "重复", "否", "110101201501011001"},          // 重复选手 -> 错误
	}
	data := buildScoreXLSX(t, headers, rows)
	before := len(f.players.items)
	preview, err := f.uc.PreviewImport(ctx, &ScoreImportInput{
		EventID: f.eventID, Level: LevelU13, DanceType: DanceTypeClassical, File: data,
	})
	if err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	if preview.TotalRows != 8 || preview.Matched != 2 || preview.Created != 3 || preview.ErrorCount != 3 {
		t.Fatalf("预览统计异常: %+v", preview)
	}
	if preview.CanImport {
		t.Fatal("存在错误行时不应允许导入")
	}
	if preview.ImportBatch == "" {
		t.Fatal("预览应返回 importBatch")
	}
	if len(preview.Errors) != 3 {
		t.Fatalf("错误明细数量异常: %+v", preview.Errors)
	}
	joined := strings.Join(preview.Errors, "|")
	for _, want := range []string{"第 7 行", "非大陆身份证", "第 8 行", "奖项不合法", "第 9 行", "重复"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("错误明细缺少 %q: %s", want, joined)
		}
	}
	if len(preview.Warnings) == 0 || !strings.Contains(strings.Join(preview.Warnings, "|"), "姓名") {
		t.Fatalf("应提示姓名与已建档档案不一致: %+v", preview.Warnings)
	}
	if f.players.createCalls != 0 || len(f.players.items) != before || f.repo.publishCalls != 0 {
		t.Fatal("预览不得建档或写成绩")
	}
	byRowNo := make(map[int]*ScoreImportRow, len(preview.Rows))
	for _, r := range preview.Rows {
		byRowNo[r.RowNo] = r
	}
	if r := byRowNo[2]; r.MatchStatus != ScoreImportMatchMatched || r.PlayerID != f.existingID || r.Award != AwardChampion || !r.AdvancedToFinal || r.Remark != "初赛第一" {
		t.Fatalf("已匹配行异常: %+v", r)
	}
	if r := byRowNo[3]; r.MatchStatus != ScoreImportMatchCreated || r.Award != AwardThird || r.AdvancedToFinal || r.IDCardNo != "110101201501011002" {
		t.Fatalf("third_place 别名行异常: %+v", r)
	}
	if r := byRowNo[4]; r.MatchStatus != ScoreImportMatchCreated || r.Award != AwardRunnerUp || !r.AdvancedToFinal {
		t.Fatalf("二等奖别名行异常: %+v", r)
	}
	if r := byRowNo[5]; r.MatchStatus != ScoreImportMatchCreated || r.Award != AwardGold || r.AdvancedToFinal {
		t.Fatalf("金奖别名行异常: %+v", r)
	}
	if r := byRowNo[6]; r.MatchStatus != ScoreImportMatchMatched || r.PlayerID != f.passportID {
		t.Fatalf("已有护照选手应能按哈希匹配: %+v", r)
	}
	if r := byRowNo[7]; r.MatchStatus != ScoreImportMatchUnmatched || r.Error == "" {
		t.Fatalf("未知护照选手应报错误: %+v", r)
	}
}

func TestScoreImportConfirm_ErrorRowsBlockCreation(t *testing.T) {
	f := newScoreImportFixture(t)
	ctx := context.Background()
	data := buildScoreXLSX(t, []string{"姓名", "证件号", "奖项"}, [][]any{
		{"李四", "110101201501011002", "冠军"},
		{"未知外籍", "E99999999", "冠军"},
	})
	_, err := f.uc.ConfirmImport(ctx, &ScoreConfirmInput{
		EventID: f.eventID, Level: LevelU13, DanceType: DanceTypeClassical, ImportBatch: "batch-bad", File: data,
	})
	requireReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())
	if f.players.createCalls != 0 || f.repo.publishCalls != 0 {
		t.Fatalf("错误行应阻止建档与发布: create=%d publish=%d", f.players.createCalls, f.repo.publishCalls)
	}

	// 榜单不存在 / 赛事不存在
	_, err = f.uc.PreviewImport(ctx, &ScoreImportInput{
		EventID: f.eventID, Level: LevelU15, DanceType: DanceTypeClassical, File: data,
	})
	requireReason(t, err, errors.Reason(ErrBoardNotFound))
	_, err = f.uc.PreviewImport(ctx, &ScoreImportInput{
		EventID: uuid.New(), Level: LevelU13, DanceType: DanceTypeClassical, File: data,
	})
	requireReason(t, err, errors.Reason(eventbiz.ErrEventNotFound))
}

func requireReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望错误 reason=%s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestScoreImportConfirm_CreatesPlayersPublishesAndRecalculates(t *testing.T) {
	f := newScoreImportFixture(t)
	ctx := context.Background()
	data := buildScoreXLSX(t, []string{"姓名", "证件号", "奖项", "晋级决赛", "备注"}, [][]any{
		{"张小雨", "110101201501011001", "冠军", "是", "初赛第一"},
		{"李四", "110101201501011002", "third_place", "否", ""},
		{"王五", "110101201501011003", "二等奖", "是", "备注"},
	})
	preview, err := f.uc.PreviewImport(ctx, &ScoreImportInput{
		EventID: f.eventID, Level: LevelU13, DanceType: DanceTypeClassical, File: data,
	})
	if err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	if !preview.CanImport || preview.Matched != 1 || preview.Created != 2 || preview.ErrorCount != 0 {
		t.Fatalf("合法文件预览异常: %+v", preview)
	}
	// 用预览行构造确认请求（模拟 JSON rows 发布）
	confirmRows := make([]*ScoreConfirmRow, 0, len(preview.Rows))
	for _, r := range preview.Rows {
		confirmRows = append(confirmRows, &ScoreConfirmRow{
			RowNo: r.RowNo, Name: r.Name, IDCardNo: r.IDCardNo,
			Award: r.Award, AdvancedToFinal: r.AdvancedToFinal, Remark: r.Remark,
		})
	}
	beforePlayers := len(f.players.items)
	result, err := f.uc.ConfirmImport(ctx, &ScoreConfirmInput{
		EventID: f.eventID, Level: LevelU13, DanceType: DanceTypeClassical,
		ImportBatch: "batch-001", Rows: confirmRows,
	})
	if err != nil {
		t.Fatalf("确认发布失败: %v", err)
	}
	if result.ImportBatch != "batch-001" || result.BoardID != f.boardID || result.TotalRows != 3 ||
		result.Matched != 1 || result.Created != 2 || result.CreatedPlayers != 2 || len(result.Results) != 3 {
		t.Fatalf("确认发布结果异常: %+v", result)
	}
	if len(f.players.items) != beforePlayers+2 || f.players.createCalls != 2 {
		t.Fatalf("应为 2 名大陆身份证选手建档且各建一次: items=%d create=%d", len(f.players.items), f.players.createCalls)
	}
	byPlayer := make(map[uuid.UUID]*Result, len(result.Results))
	for _, r := range result.Results {
		byPlayer[r.PlayerID] = r
		if r.ImportBatch == nil || *r.ImportBatch != "batch-001" {
			t.Fatalf("成绩应关联 import_batch: %+v", r)
		}
		if r.Status != ResultStatusPublished {
			t.Fatalf("成绩状态异常: %+v", r)
		}
	}
	champion := byPlayer[f.existingID]
	if champion == nil || champion.Award != AwardChampion || champion.Points != 150 || champion.PrizeAmount != 200000 ||
		!champion.AdvancedToFinal || champion.Remark == nil || *champion.Remark != "初赛第一" {
		t.Fatalf("冠军成绩计算异常: %+v", champion)
	}
	var runnerUpID, thirdID uuid.UUID
	for id, p := range f.players.items {
		if p.Name == "李四" {
			runnerUpID = id
		}
		if p.Name == "王五" {
			thirdID = id
		}
	}
	if r := byPlayer[runnerUpID]; r == nil || r.Award != AwardThird || r.Points != 90 || r.PrizeAmount != 0 {
		t.Fatalf("季军成绩计算异常: %+v", r)
	}
	if r := byPlayer[thirdID]; r == nil || r.Award != AwardRunnerUp || r.Points != 120 || !r.AdvancedToFinal || r.Remark == nil || *r.Remark != "备注" {
		t.Fatalf("亚军成绩计算异常: %+v", r)
	}
	// 触发榜单重算：积分快照、资格与赛事奖金
	if len(f.repo.savedPoints) == 0 || len(f.repo.qualCalls) == 0 {
		t.Fatalf("应触发榜单与资格重算: points=%v qual=%d", f.repo.savedPoints, len(f.repo.qualCalls))
	}
	if len(f.repo.eventPrizes) != 1 || f.repo.eventPrizes[0].PlayerID == nil || *f.repo.eventPrizes[0].PlayerID != f.existingID || f.repo.eventPrizes[0].Amount != 200000 {
		t.Fatalf("奖金重算异常: %+v", f.repo.eventPrizes)
	}
	importAudit := f.rec.find(audit.ActionRankingScoresImport)
	if importAudit == nil {
		t.Fatal("应写入 admin.ranking.import_scores 审计")
	}
	detail, ok := importAudit.Detail.(map[string]any)
	if !ok || detail["import_batch"] != "batch-001" || detail["created_players"] != 2 {
		t.Fatalf("导入审计 detail 异常: %+v", importAudit.Detail)
	}
	if f.rec.find(audit.ActionRankingScoresPublish) == nil {
		t.Fatal("应写入榜单成绩发布审计")
	}

	// 重复发布应拒绝且不得再建档
	nextXLSX := buildScoreXLSX(t, []string{"姓名", "证件号", "奖项"}, [][]any{
		{"赵六", "110101201501011009", "冠军"},
	})
	nextPreview, err := f.uc.PreviewImport(ctx, &ScoreImportInput{
		EventID: f.eventID, Level: LevelU13, DanceType: DanceTypeClassical, File: nextXLSX,
	})
	if err != nil || !nextPreview.CanImport {
		t.Fatalf("第二次预览失败: %+v err=%v", nextPreview, err)
	}
	beforeSecond := len(f.players.items)
	_, err = f.uc.ConfirmImport(ctx, &ScoreConfirmInput{
		EventID: f.eventID, Level: LevelU13, DanceType: DanceTypeClassical, File: nextXLSX,
	})
	requireReason(t, err, errors.Reason(ErrResultAlreadyPublished))
	if len(f.players.items) != beforeSecond {
		t.Fatal("重复发布被拒绝时不应创建新选手")
	}
}

func TestScoreImportConfirm_FilePathAndDuplicateIDInFile(t *testing.T) {
	f := newScoreImportFixture(t)
	ctx := context.Background()
	// 重复证件号（同一新选手）应作为错误行阻止导入
	dupData := buildScoreXLSX(t, []string{"姓名", "证件号", "奖项"}, [][]any{
		{"李四", "110101201501011002", "冠军"},
		{"李四", "110101201501011002", "亚军"},
	})
	dupPreview, err := f.uc.PreviewImport(ctx, &ScoreImportInput{
		EventID: f.eventID, Level: LevelU13, DanceType: DanceTypeClassical, File: dupData,
	})
	if err != nil {
		t.Fatalf("重复证件号预览失败: %v", err)
	}
	if dupPreview.CanImport || dupPreview.ErrorCount != 1 || !strings.Contains(strings.Join(dupPreview.Errors, "|"), "重复") {
		t.Fatalf("重复证件号应阻止导入: %+v", dupPreview)
	}
	_, err = f.uc.ConfirmImport(ctx, &ScoreConfirmInput{
		EventID: f.eventID, Level: LevelU13, DanceType: DanceTypeClassical, File: dupData,
	})
	requireReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())
	if f.players.createCalls != 0 || len(f.players.items) != 2 {
		t.Fatalf("重复证件号不应建档: create=%d items=%d", f.players.createCalls, len(f.players.items))
	}

	// 新增第二个榜单，文件确认路径 + 自动生成 import_batch
	board2 := uuid.New()
	f.repo.boards[board2] = &Board{
		ID: board2, SeasonID: f.seasonID, Level: LevelU11, DanceType: DanceTypeFolk, Status: BoardStatusActive,
	}
	goodData := buildScoreXLSX(t, []string{"姓名", "证件号", "奖项"}, [][]any{
		{"赵六", "110101201501011004", "金奖"},
	})
	res, err := f.uc.ConfirmImport(ctx, &ScoreConfirmInput{
		EventID: f.eventID, Level: LevelU11, DanceType: DanceTypeFolk, File: goodData,
	})
	if err != nil {
		t.Fatalf("文件确认发布失败: %v", err)
	}
	if res.BoardID != board2 || res.CreatedPlayers != 1 || res.ImportBatch == "" || len(res.Results) != 1 ||
		res.Results[0].Award != AwardGold || res.Results[0].ImportBatch == nil || *res.Results[0].ImportBatch != res.ImportBatch {
		t.Fatalf("文件确认结果异常: %+v", res)
	}
}

func TestExportPrizes(t *testing.T) {
	f := newScoreImportFixture(t)
	ctx := context.Background()
	grantedAt := time.Date(2027, 3, 16, 10, 0, 0, 0, time.UTC)
	note := "现场发放"
	p1ID := uuid.New()
	p2ID := uuid.New()
	p3ID := uuid.New()
	f.repo.prizes[p1ID] = &Prize{
		ID: p1ID, SeasonID: f.seasonID, EventID: &f.eventID, BoardID: &f.boardID,
		PlayerID: &f.existingID, Award: AwardChampion, Amount: 200000,
		Status: PrizeStatusPending, CreatedAt: time.Now().UTC(),
	}
	f.repo.prizes[p2ID] = &Prize{
		ID: p2ID, SeasonID: f.seasonID, EventID: &f.eventID, BoardID: &f.boardID,
		PlayerID: &f.passportID, Award: AwardRunnerUp, Amount: 150000,
		Status: PrizeStatusGranted, GrantedAt: &grantedAt, GranteeNote: &note, CreatedAt: time.Now().UTC(),
	}
	instName := "小天鹅"
	f.repo.prizes[p3ID] = &Prize{
		ID: p3ID, SeasonID: f.seasonID, InstitutionName: &instName,
		Award: "elite_institution", Amount: 1000000, Status: PrizeStatusPending, CreatedAt: time.Now().UTC(),
	}
	rows, err := f.ranking.ExportPrizes(ctx, &PrizeFilter{SeasonID: &f.seasonID})
	if err != nil {
		t.Fatalf("导出奖金失败: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("导出奖金行数异常: %d", len(rows))
	}
	byName := make(map[string]*PrizeExportRow)
	for i, r := range rows {
		if r.Seq != i+1 {
			t.Fatalf("序号应连续: %+v", r)
		}
		if r.SeasonName != "2027 赛季" {
			t.Fatalf("赛季名称缺失: %+v", r)
		}
		if r.PlayerName != "" {
			byName[r.PlayerName] = r
		} else {
			byName[r.InstitutionName] = r
		}
	}
	if r := byName["张小雨"]; r == nil || r.EventName != "2027 甲级赛" || r.Level != LevelU13 || r.DanceType != DanceTypeClassical ||
		r.Award != AwardChampion || r.Amount != 200000 || r.Status != PrizeStatusPending || r.GrantedAt != nil || r.Note != "" {
		t.Fatalf("选手待发放奖金行异常: %+v", r)
	}
	if r := byName["外籍选手"]; r == nil || r.Status != PrizeStatusGranted || r.GrantedAt == nil || !r.GrantedAt.Equal(grantedAt) || r.Note != "现场发放" || r.Amount != 150000 {
		t.Fatalf("已发放奖金行异常: %+v", r)
	}
	if r := byName["小天鹅"]; r == nil || r.EventName != "" || r.Award != "elite_institution" || r.Amount != 1000000 {
		t.Fatalf("机构奖金行异常: %+v", r)
	}
	// 按赛事与状态筛选
	eventRows, err := f.ranking.ExportPrizes(ctx, &PrizeFilter{EventID: &f.eventID, Status: PrizeStatusGranted})
	if err != nil || len(eventRows) != 1 || eventRows[0].PlayerName != "外籍选手" {
		t.Fatalf("赛事+状态筛选异常: %+v err=%v", eventRows, err)
	}
	// 状态参数校验与赛事/赛季不存在
	_, err = f.ranking.ExportPrizes(ctx, &PrizeFilter{Status: "bad"})
	requireReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())
	missing := uuid.New()
	_, err = f.ranking.ExportPrizes(ctx, &PrizeFilter{EventID: &missing})
	requireReason(t, err, errors.Reason(eventbiz.ErrEventNotFound))
	_, err = f.ranking.ExportPrizes(ctx, &PrizeFilter{SeasonID: &missing})
	requireReason(t, err, errors.Reason(seasonbiz.ErrSeasonNotFound))
}
