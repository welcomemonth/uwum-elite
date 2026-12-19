package lottery

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/excel"
	"github.com/xuri/excelize/v2"
)

// ---- 导入测试替身 ----

type fakeImportRecorder struct {
	entries []audit.Entry
}

func (r *fakeImportRecorder) Record(_ context.Context, e audit.Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

type fakeImportPlayerRepo struct {
	items       map[uuid.UUID]*playerbiz.Player
	createCalls int
}

func newFakeImportPlayerRepo() *fakeImportPlayerRepo {
	return &fakeImportPlayerRepo{items: make(map[uuid.UUID]*playerbiz.Player)}
}

func (r *fakeImportPlayerRepo) FindByID(_ context.Context, id uuid.UUID) (*playerbiz.Player, error) {
	p, ok := r.items[id]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	cp := *p
	return &cp, nil
}
func (r *fakeImportPlayerRepo) FindByPlayerNo(_ context.Context, no string) (*playerbiz.Player, error) {
	for _, p := range r.items {
		if p.PlayerNo == no {
			cp := *p
			return &cp, nil
		}
	}
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakeImportPlayerRepo) FindByIDCardHash(_ context.Context, hash string) (*playerbiz.Player, error) {
	for _, p := range r.items {
		if p.IDCardHash != nil && *p.IDCardHash == hash {
			cp := *p
			return &cp, nil
		}
	}
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakeImportPlayerRepo) ListPlayers(context.Context, ...biz.ListOption) ([]*playerbiz.Player, error) {
	return nil, nil
}
func (r *fakeImportPlayerRepo) CreatePlayer(_ context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	r.createCalls++
	if p.IDCardHash != nil {
		for _, existing := range r.items {
			if existing.IDCardHash != nil && *existing.IDCardHash == *p.IDCardHash {
				return nil, playerbiz.ErrPlayerIDCardExists
			}
		}
	}
	cp := *p
	if cp.ID == uuid.Nil {
		cp.ID = uuid.New()
	}
	if cp.IDType == "" {
		cp.IDType = playerbiz.IDTypeIDCard
	}
	r.items[cp.ID] = &cp
	out := cp
	return &out, nil
}
func (r *fakeImportPlayerRepo) UpdatePlayer(context.Context, *playerbiz.Player) (*playerbiz.Player, error) {
	return nil, nil
}

type fakeMessageLog struct {
	TargetType string
	TargetID   uuid.UUID
}

type fakeImportLotteryRepo struct {
	items        map[uuid.UUID]*LotterySession
	messageLogs  []fakeMessageLog
	createCalls  int
	replaceCalls int
}

func newFakeImportLotteryRepo() *fakeImportLotteryRepo {
	return &fakeImportLotteryRepo{items: make(map[uuid.UUID]*LotterySession)}
}

func (r *fakeImportLotteryRepo) FindSessionByID(_ context.Context, id uuid.UUID) (*LotterySession, error) {
	s, ok := r.items[id]
	if !ok {
		return nil, ErrLotterySessionNotFound
	}
	return cloneSession(s), nil
}

func (r *fakeImportLotteryRepo) ListSessions(context.Context, ...biz.ListOption) ([]*LotterySession, error) {
	out := make([]*LotterySession, 0, len(r.items))
	for _, s := range r.items {
		out = append(out, cloneSession(s))
	}
	return out, nil
}

func (r *fakeImportLotteryRepo) CreateSession(_ context.Context, s *LotterySession) (*LotterySession, error) {
	r.createCalls++
	if s.ID == uuid.Nil {
		s.ID = uuid.New()
	}
	if s.LinkID == uuid.Nil {
		s.LinkID = uuid.New()
	}
	now := time.Now().UTC()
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

func (r *fakeImportLotteryRepo) UpdateSession(context.Context, *LotterySession) (*LotterySession, error) {
	return nil, nil
}
func (r *fakeImportLotteryRepo) DeleteSession(context.Context, uuid.UUID) error { return nil }
func (r *fakeImportLotteryRepo) DrawEntry(context.Context, uuid.UUID, uuid.UUID, *string, *uuid.UUID, *uuid.UUID, time.Time) (*LotteryEntry, error) {
	return nil, nil
}
func (r *fakeImportLotteryRepo) AutoDraw(context.Context, uuid.UUID, time.Time) ([]*LotteryEntry, error) {
	return nil, nil
}

func (r *fakeImportLotteryRepo) ListDueAutoDrawSessions(context.Context, time.Time, int) ([]*LotterySession, error) {
	return nil, nil
}

func (r *fakeImportLotteryRepo) FindSessionByToken(_ context.Context, token string) (*LotterySession, error) {
	for _, s := range r.items {
		if s.LinkToken == token {
			return cloneSession(s), nil
		}
	}
	return nil, ErrLotterySessionNotFound
}

func (r *fakeImportLotteryRepo) FindSessionByEventID(_ context.Context, eventID uuid.UUID) (*LotterySession, error) {
	for _, s := range r.items {
		if s.EventID != nil && *s.EventID == eventID {
			return cloneSession(s), nil
		}
	}
	return nil, ErrLotterySessionNotFound
}

func (r *fakeImportLotteryRepo) ReplaceSession(_ context.Context, s *LotterySession) (*LotterySession, error) {
	r.replaceCalls++
	existing, ok := r.items[s.ID]
	if !ok {
		return nil, ErrLotterySessionNotFound
	}
	// 清空旧条目关联的短信记录（模拟 data 层事务）
	oldIDs := make(map[uuid.UUID]struct{}, len(existing.Entries))
	for _, e := range existing.Entries {
		oldIDs[e.ID] = struct{}{}
	}
	kept := make([]fakeMessageLog, 0, len(r.messageLogs))
	for _, log := range r.messageLogs {
		if log.TargetType == "lottery_session" && log.TargetID == s.ID {
			continue
		}
		if log.TargetType == "lottery_entry" {
			if _, old := oldIDs[log.TargetID]; old {
				continue
			}
		}
		kept = append(kept, log)
	}
	r.messageLogs = kept
	cp := cloneSession(s)
	cp.LinkID = existing.LinkID
	cp.LinkToken = existing.LinkToken
	for _, g := range cp.Groups {
		if g.ID == uuid.Nil {
			g.ID = uuid.New()
		}
		g.SessionID = cp.ID
	}
	for _, e := range cp.Entries {
		if e.ID == uuid.Nil {
			e.ID = uuid.New()
		}
		e.SessionID = cp.ID
	}
	r.items[cp.ID] = cp
	return cloneSession(cp), nil
}

// buildImportXLSX 构造测试 Excel；headerOffset 控制表头前空行/标题行数量。
func buildImportXLSX(t *testing.T, header []string, rows [][]string) []byte {
	t.Helper()
	cols := make([]excel.Column, 0, len(header))
	for _, h := range header {
		cols = append(cols, excel.Column{Header: h})
	}
	dataRows := make([][]any, 0, len(rows))
	for _, r := range rows {
		row := make([]any, 0, len(r))
		for _, c := range r {
			row = append(row, c)
		}
		dataRows = append(dataRows, row)
	}
	data, err := excel.WriteWorkbook(excel.Sheet{Name: "抽签名单", Columns: cols, Rows: dataRows})
	if err != nil {
		t.Fatalf("生成测试 xlsx 失败: %v", err)
	}
	return data
}

func buildImportXLSXWithHeaderRow(t *testing.T, titleRows [][]string, header []string, rows [][]string) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	sheet := f.GetSheetName(0)
	writeRow := func(rowNo int, cells []string) {
		for c, v := range cells {
			cell, err := excelize.CoordinatesToCellName(c+1, rowNo)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.SetCellValue(sheet, cell, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	rowNo := 1
	for _, r := range titleRows {
		writeRow(rowNo, r)
		rowNo++
	}
	writeRow(rowNo, header)
	rowNo++
	for _, r := range rows {
		writeRow(rowNo, r)
		rowNo++
	}
	var buf strings.Builder
	if err := f.Write(&buf); err != nil {
		t.Fatalf("写入测试 xlsx 失败: %v", err)
	}
	return []byte(buf.String())
}

func newImportFixture(t *testing.T) (*LotterySessionUsecase, *fakeImportLotteryRepo, *fakeImportPlayerRepo, *fakeEventRepo, *fakeImportRecorder) {
	t.Helper()
	t.Setenv("ID_CARD_HMAC_KEY", "test-secret")
	events := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{}}
	players := newFakeImportPlayerRepo()
	repo := newFakeImportLotteryRepo()
	rec := &fakeImportRecorder{}
	uc := NewLotterySessionUsecase(repo, events, &fakeRegRepo{}, players, rec)
	return uc, repo, players, events, rec
}

func seedPlayer(t *testing.T, players *fakeImportPlayerRepo, name, rawID string) *playerbiz.Player {
	t.Helper()
	normalized, idType, err := playerbiz.NormalizeIDCard(rawID)
	if err != nil {
		t.Fatal(err)
	}
	hash := playerbiz.HashIDCard(normalized)
	p, err := players.CreatePlayer(context.Background(), &playerbiz.Player{
		PlayerNo: "p" + normalized[len(normalized)-4:], Name: name, IDCardHash: &hash, IDType: idType,
	})
	if err != nil {
		t.Fatal(err)
	}
	players.createCalls = 0 // 测试用：忽略种子建档计数
	return p
}

func TestPreviewExcelImport_HeaderWarningsAndMatching(t *testing.T) {
	uc, repo, players, _, _ := newImportFixture(t)
	seedPlayer(t, players, "张小雨", "110101201501011001")

	// 表头不在首行：前两行为标题与说明，第三行才是表头；缺少「舞种」列需从组别文本识别
	titleRows := [][]string{
		{"2027 舞蹈大赛抽签名单", "", "", "", "", "", ""},
		{"请勿修改表头", "", "", "", "", "", ""},
	}
	header := []string{"序号", "姓名", "身份证号", "组别及场次", "剧目名称", "选送机构", "联系电话"}
	data := buildImportXLSXWithHeaderRow(t, titleRows, header, [][]string{
		{"1", "张小雨", "110101201501011001", "U11 古典舞", "春闺梦", "艺校", "13800138000"},
		{"2", "李四", "110101201501011002", "U13民族民间舞", "雀之灵", "舞团", "12345"},
		{"3", "王五", "110101201501011003", "11岁组 古典舞", "", "", ""},
		{"4", "赵六", "", "U11 古典舞", "", "", ""},
		{"5", "钱七", "12345678901234567A", "U11 古典舞", "", "", ""},
	})
	preview, err := uc.PreviewExcelImport(context.Background(), &LotteryImportInput{File: data})
	if err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	if !preview.CanImport {
		t.Fatalf("预览应可导入: errors=%v", preview.Errors)
	}
	if preview.TotalRows != 5 || preview.Matched != 1 || preview.Created != 2 || preview.Skipped != 2 {
		t.Fatalf("预览统计异常: total=%d matched=%d created=%d skipped=%d rows=%+v",
			preview.TotalRows, preview.Matched, preview.Created, preview.Skipped, preview.Rows)
	}
	if len(preview.Errors) != 0 || preview.ErrorCount != 0 {
		t.Fatalf("不应有错误行: %v", preview.Errors)
	}
	// 第 2 行手机号不合法仅提示；缺失/非法证件号产生 warnings
	joined := strings.Join(preview.Warnings, "\n")
	if !strings.Contains(joined, "第 5 行") || !strings.Contains(joined, "手机号不合法") {
		t.Fatalf("应包含手机号不合法 warning: %v", preview.Warnings)
	}
	if !strings.Contains(joined, "第 7 行") || !strings.Contains(joined, "缺少证件号") {
		t.Fatalf("应包含缺少证件号 warning: %v", preview.Warnings)
	}
	if !strings.Contains(joined, "第 8 行") || !strings.Contains(joined, "证件号格式不合法") {
		t.Fatalf("应包含非法证件号 warning: %v", preview.Warnings)
	}
	if !strings.Contains(joined, "少于 7 人") {
		t.Fatalf("分组过小应产生 warning: %v", preview.Warnings)
	}
	// 行号应为 Excel 真实行号（表头在第 3 行，首条数据为第 4 行）
	if preview.Rows[0].RowNo != 4 || preview.Rows[0].MatchStatus != ImportMatchMatched {
		t.Fatalf("首行解析异常: %+v", preview.Rows[0])
	}
	if preview.Rows[1].Genre != eventbiz.DanceTypeFolk || preview.Rows[1].AgeGroup != eventbiz.LevelU13 || preview.Rows[1].MatchStatus != ImportMatchCreated {
		t.Fatalf("第二行应识别为 U13/民族民间舞待建档: %+v", preview.Rows[1])
	}
	if preview.Rows[2].Genre != eventbiz.DanceTypeClassical || preview.Rows[2].AgeGroup != eventbiz.LevelU11 {
		t.Fatalf("第三行应从组别文本识别年龄组/舞种: %+v", preview.Rows[2])
	}
	if preview.Rows[0].IDCardMasked == "110101201501011001" || preview.Rows[0].IDCardMasked == "" {
		t.Fatalf("预览证件号应脱敏: %q", preview.Rows[0].IDCardMasked)
	}
	// 分类分组：古典 U11 2 人（1组）、民族 U13 1 人（1组）
	if len(preview.Groups) != 2 {
		t.Fatalf("分组数量异常: %+v", preview.Groups)
	}
	// 预览不落库、不建档
	if repo.createCalls != 0 || players.createCalls != 0 {
		t.Fatalf("预览不应写库/建档: repo=%d players=%d", repo.createCalls, players.createCalls)
	}
}

func TestConfirmExcelImport_SimpleFormatWithPassport(t *testing.T) {
	uc, _, players, _, _ := newImportFixture(t)

	// 简化格式：编号 / 姓名 / 身份证号（含护照）/ 舞种 / 组别，无其他列
	header := []string{"编号", "姓名", "身份证号", "舞种", "组别"}
	data := buildImportXLSX(t, header, [][]string{
		{"1", "张小雨", "110101201501011001", "古典舞", "U11"},
		{"2", "李四", "E12345678", "民族民间舞", "U13 "},
	})
	preview, err := uc.PreviewExcelImport(context.Background(), &LotteryImportInput{File: data})
	if err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	if !preview.CanImport || preview.Created != 2 || preview.ErrorCount != 0 {
		t.Fatalf("简化格式应可导入: %+v", preview)
	}
	if preview.Rows[0].AgeGroup != "U11" || preview.Rows[1].AgeGroup != "U13" {
		t.Fatalf("组别解析异常: %+v", preview.Rows)
	}
	if preview.Rows[1].IDType != playerbiz.IDTypePassport {
		t.Fatalf("护照号应识别为 passport: %+v", preview.Rows[1])
	}

	res, err := uc.ConfirmExcelImport(context.Background(), &LotteryImportInput{File: data, Title: "简化格式抽签"})
	if err != nil {
		t.Fatalf("确认导入失败: %v", err)
	}
	if len(res.Session.Entries) != 2 {
		t.Fatalf("条目数量异常: %d", len(res.Session.Entries))
	}
	var passportCount int
	for _, p := range players.items {
		if p.IDType == playerbiz.IDTypePassport {
			passportCount++
		}
	}
	if passportCount != 1 {
		t.Fatalf("护照号选手应按 passport 建档，实际=%d", passportCount)
	}
}

func TestConfirmExcelImport_CreatePlayersGroupsAndAudit(t *testing.T) {
	uc, _, players, _, rec := newImportFixture(t)
	seedPlayer(t, players, "张小雨", "110101201501011001")

	header := []string{"姓名", "身份证号", "组别及场次", "舞种", "剧目名称", "选送机构", "手机号"}
	data := buildImportXLSX(t, header, [][]string{
		{"张小雨", "110101201501011001", "U11", "古典舞", "春闺梦", "艺校", "13800138000"},
		{"李四", "110101201501011002", "U11", "古典舞", "雀之灵", "舞团", "13900139000"},
		{"李四", "110101201501011002", "U13", "民族民间舞", "孔雀", "舞团", "13900139000"},
	})
	title := "2027 独立抽签"
	res, err := uc.ConfirmExcelImport(context.Background(), &LotteryImportInput{
		File: data, Title: title, CompetitionTime: strPtr("2027-03-15 09:00"),
		CompetitionVenue: strPtr("上海国际舞蹈中心"), ImportBatch: "batch-001",
	})
	if err != nil {
		t.Fatalf("确认导入失败: %v", err)
	}
	if res.Session == nil || res.Session.EventName != title || res.Session.Source != SourceExcel {
		t.Fatalf("会话内容异常: %+v", res.Session)
	}
	if res.Session.LinkToken == "" || res.Session.LinkID == uuid.Nil {
		t.Fatalf("应生成链接 token: %+v", res.Session)
	}
	if len(res.Session.Entries) != 3 || len(res.Session.Groups) != 2 {
		t.Fatalf("条目/分组数量异常: entries=%d groups=%d", len(res.Session.Entries), len(res.Session.Groups))
	}
	if res.ImportBatch != "batch-001" || res.Replaced || res.Matched != 1 || res.Created != 2 {
		t.Fatalf("导入结果统计异常: %+v", res)
	}
	// 同一新证件号跨舞种只建档一次：共新增 1 名选手（李四）
	if got := len(players.items); got != 2 || players.createCalls != 1 {
		t.Fatalf("建档数量异常: players=%d createCalls=%d", got, players.createCalls)
	}
	// 审计动作 admin.lottery.import，detail 含 import_batch，不含 token
	if len(rec.entries) != 1 || rec.entries[0].Action != audit.ActionLotteryImport {
		t.Fatalf("应写导入审计日志: %+v", rec.entries)
	}
	detail := rec.entries[0].Detail.(map[string]any)
	if detail["import_batch"] != "batch-001" || detail["source"] != SourceExcel || detail["replace"] != false {
		t.Fatalf("审计 detail 异常: %+v", detail)
	}
	if _, hasToken := detail["token"]; hasToken {
		t.Fatalf("审计 detail 不应包含 token: %+v", detail)
	}
}

func TestConfirmExcelImport_RejectsErrorsWithoutSideEffects(t *testing.T) {
	uc, repo, players, _, _ := newImportFixture(t)
	header := []string{"姓名", "身份证号", "组别及场次"}
	data := buildImportXLSX(t, header, [][]string{
		{"张三", "110101201501011001", "U11 古典舞"},
		{"张三", "110101201501011001", "U11 古典舞"},
	})
	preview, err := uc.PreviewExcelImport(context.Background(), &LotteryImportInput{File: data})
	if err != nil {
		t.Fatalf("预览不应直接报错: %v", err)
	}
	if preview.CanImport || preview.ErrorCount == 0 {
		t.Fatalf("重复行应阻止导入: %+v", preview)
	}
	if !strings.Contains(strings.Join(preview.Errors, "\n"), "重复") {
		t.Fatalf("错误明细应提示重复: %v", preview.Errors)
	}
	_, err = uc.ConfirmExcelImport(context.Background(), &LotteryImportInput{File: data, Title: "错误名单"})
	if err == nil || errors.Reason(err) != "INVALID_LOTTERY_SESSION_PARAMETER" {
		t.Fatalf("确认导入应返回参数错误: %v", err)
	}
	if repo.createCalls != 0 || players.createCalls != 0 || len(players.items) != 0 {
		t.Fatalf("错误行不应建档或建会话: repo=%d players=%d", repo.createCalls, players.createCalls)
	}

	// 缺列直接返回 400 参数错误
	bad := buildImportXLSX(t, []string{"姓名", "组别及场次"}, [][]string{{"张三", "U11 古典舞"}})
	if _, err := uc.PreviewExcelImport(context.Background(), &LotteryImportInput{File: bad}); err == nil ||
		errors.Reason(err) != "INVALID_LOTTERY_SESSION_PARAMETER" {
		t.Fatalf("缺少必需列应报参数错误: %v", err)
	}
}

func TestConfirmExcelImport_ReplaceKeepsTokenAndClearsResultsAndSMS(t *testing.T) {
	uc, repo, _, events, rec := newImportFixture(t)
	eventID := uuid.New()
	events.items[eventID] = &eventbiz.Event{ID: eventID, Name: "2027 抽签测试赛", Status: eventbiz.EventStatusRegClosed}

	header := []string{"姓名", "身份证号", "组别及场次"}
	first := buildImportXLSX(t, header, [][]string{
		{"张三", "110101201501011001", "U11 古典舞"},
		{"李四", "110101201501011002", "U11 古典舞"},
	})
	res1, err := uc.ConfirmExcelImport(context.Background(), &LotteryImportInput{File: first, EventID: &eventID})
	if err != nil {
		t.Fatalf("首次导入失败: %v", err)
	}
	if res1.Session.EventName != "2027 抽签测试赛" {
		t.Fatalf("关联赛事应使用赛事名称: %s", res1.Session.EventName)
	}
	token1 := res1.Session.LinkToken
	// 模拟已有抽签结果与短信记录
	stored := repo.items[res1.Session.ID]
	letter := "A"
	slot := 1
	now := time.Now().UTC()
	stored.Entries[0].GroupLetter = &letter
	stored.Entries[0].SlotNo = &slot
	stored.Entries[0].DrawnAt = &now
	stored.Entries[0].AutoDrawn = true
	repo.messageLogs = append(repo.messageLogs,
		fakeMessageLog{TargetType: "lottery_entry", TargetID: stored.Entries[0].ID},
		fakeMessageLog{TargetType: "lottery_entry", TargetID: stored.Entries[1].ID},
		fakeMessageLog{TargetType: "lottery_session", TargetID: res1.Session.ID},
		// 其他会话的短信记录不应被清空
		fakeMessageLog{TargetType: "lottery_entry", TargetID: uuid.New()},
	)

	// 未勾选覆盖：409 冲突
	if _, err := uc.ConfirmExcelImport(context.Background(), &LotteryImportInput{File: first, EventID: &eventID}); err == nil ||
		errors.Reason(err) != "LOTTERY_SESSION_EXISTS" {
		t.Fatalf("已有抽签未覆盖应返回冲突: %v", err)
	}

	// 覆盖重导入：清空结果与短信记录，沿用 token，条目重置
	second := buildImportXLSX(t, header, [][]string{
		{"王五", "110101201501011003", "U13 民族民间舞"},
	})
	res2, err := uc.ConfirmExcelImport(context.Background(), &LotteryImportInput{
		File: second, EventID: &eventID, Replace: true, ImportBatch: "batch-replace",
	})
	if err != nil {
		t.Fatalf("覆盖导入失败: %v", err)
	}
	if !res2.Replaced || res2.Session.ID != res1.Session.ID || res2.Session.LinkToken != token1 {
		t.Fatalf("覆盖后应沿用原会话与 token: old=%+v new=%+v", res1.Session, res2.Session)
	}
	if repo.replaceCalls != 1 || repo.createCalls != 1 {
		t.Fatalf("覆盖应走 ReplaceSession 且不新建会话: replace=%d create=%d", repo.replaceCalls, repo.createCalls)
	}
	if len(res2.Session.Entries) != 1 || res2.Session.Entries[0].NameSnapshot != "王五" {
		t.Fatalf("覆盖后条目应更新: %+v", res2.Session.Entries)
	}
	if res2.Session.Entries[0].DrawnAt != nil || res2.Session.Entries[0].SlotNo != nil || res2.Session.Entries[0].GroupLetter != nil {
		t.Fatalf("覆盖后抽签结果应清空: %+v", res2.Session.Entries[0])
	}
	if len(repo.messageLogs) != 1 || repo.messageLogs[0].TargetType != "lottery_entry" {
		t.Fatalf("应仅清理旧会话/条目的短信记录: %+v", repo.messageLogs)
	}
	// 审计应记录 replace=true
	last := rec.entries[len(rec.entries)-1]
	detail := last.Detail.(map[string]any)
	if last.Action != audit.ActionLotteryImport || detail["replace"] != true || detail["import_batch"] != "batch-replace" {
		t.Fatalf("覆盖导入审计异常: %+v", last)
	}
}

func TestExportLotterySession_RowsMasksAndAudit(t *testing.T) {
	uc, repo, players, events, rec := newImportFixture(t)
	eventID := uuid.New()
	events.items[eventID] = &eventbiz.Event{ID: eventID, Name: "2027 抽签测试赛", Status: eventbiz.EventStatusRegClosed}
	header := []string{"姓名", "身份证号", "组别及场次"}
	data := buildImportXLSX(t, header, [][]string{
		{"张三", "110101201501011001", "U11 古典舞"},
		{"李四", "110101201501011002", "U11 古典舞"},
	})
	res, err := uc.ConfirmExcelImport(context.Background(), &LotteryImportInput{File: data, EventID: &eventID})
	if err != nil {
		t.Fatal(err)
	}
	stored := repo.items[res.Session.ID]
	letter := "A"
	slot := 2
	now := time.Date(2027, 3, 1, 2, 3, 4, 0, time.UTC)
	stored.Entries[0].GroupLetter = &letter
	stored.Entries[0].SlotNo = &slot
	stored.Entries[0].DrawnAt = &now
	stored.Entries[0].AutoDrawn = false
	stored.Entries[1].GroupLetter = &letter
	stored.Entries[1].SlotNo = intPtr(1)
	stored.Entries[1].DrawnAt = &now
	stored.Entries[1].AutoDrawn = true

	// 支持按 token 导出
	exported, err := uc.ExportLotterySession(context.Background(), res.Session.LinkToken)
	if err != nil {
		t.Fatalf("按 token 导出失败: %v", err)
	}
	if exported.Session.ID != res.Session.ID || len(exported.Rows) != 2 || exported.DrawnCount != 2 {
		t.Fatalf("导出结果异常: %+v", exported)
	}
	r0 := exported.Rows[0]
	if r0.Seq != 1 || r0.Name != "张三" || r0.AgeGroup != "U11" || r0.Genre != "古典舞" ||
		r0.GroupLetter != "A" || r0.SlotNo == nil || *r0.SlotNo != 2 || r0.DrawOrder != "A2" ||
		r0.DrawMethod != "本人抽取" || r0.IDCard != "******" {
		t.Fatalf("导出行 0 异常: %+v", r0)
	}
	r1 := exported.Rows[1]
	if r1.DrawMethod != "系统自动分配" || r1.DrawOrder != "A1" || r1.Genre != "古典舞" {
		t.Fatalf("导出行 1 异常: %+v", r1)
	}
	// 赛事来源导出证件号显示「（报名库无明文）」
	stored.Source = SourceEvent
	exp2, err := uc.ExportLotterySession(context.Background(), res.Session.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	if exp2.Rows[0].IDCard != "（报名库无明文）" {
		t.Fatalf("赛事来源证件号列异常: %q", exp2.Rows[0].IDCard)
	}
	// 审计 admin.lottery.export
	found := false
	for _, e := range rec.entries {
		if e.Action == audit.ActionLotteryExport {
			found = true
			d := e.Detail.(map[string]any)
			if d["rows"] != 2 || d["source"] == nil {
				t.Fatalf("导出审计 detail 异常: %+v", d)
			}
		}
	}
	if !found {
		t.Fatalf("缺少 admin.lottery.export 审计: %+v", rec.entries)
	}
	_ = players
}

func intPtr(v int) *int { return &v }
