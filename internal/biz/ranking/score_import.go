package ranking

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/excel"
)

// 成绩导入匹配状态与文件大小上限。
const (
	ScoreImportMatchMatched   = "matched"
	ScoreImportMatchCreated   = "created"
	ScoreImportMatchUnmatched = "unmatched"

	maxScoreImportExcelBytes = 10 * 1024 * 1024
)

// awardAliasMap 是奖项别名映射（键已去除空白、连字符与下划线并转小写）。
var awardAliasMap = map[string]string{
	"champion":    AwardChampion,
	"冠军":          AwardChampion,
	"第一名":         AwardChampion,
	"一等奖":         AwardChampion,
	"first":       AwardChampion,
	"1st":         AwardChampion,
	"firstprize":  AwardChampion,
	"runnerup":    AwardRunnerUp,
	"亚军":          AwardRunnerUp,
	"第二名":         AwardRunnerUp,
	"二等奖":         AwardRunnerUp,
	"second":      AwardRunnerUp,
	"2nd":         AwardRunnerUp,
	"secondprize": AwardRunnerUp,
	"third":       AwardThird,
	"thirdplace":  AwardThird,
	"季军":          AwardThird,
	"第三名":         AwardThird,
	"三等奖":         AwardThird,
	"3rd":         AwardThird,
	"thirdprize":  AwardThird,
	"elitedancer": AwardEliteDancer,
	"菁英舞者":        AwardEliteDancer,
	"精英舞者":        AwardEliteDancer,
	"specialgold": AwardSpecialGold,
	"特金奖":         AwardSpecialGold,
	"特别金奖":        AwardSpecialGold,
	"特等金奖":        AwardSpecialGold,
	"gold":        AwardGold,
	"金奖":          AwardGold,
	"金牌":          AwardGold,
	"silver":      AwardSilver,
	"银奖":          AwardSilver,
	"银牌":          AwardSilver,
}

// normalizeAwardKey 归一化奖项别名键：小写、去空白与连字符/下划线。
func normalizeAwardKey(raw string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' || r == '_' || r == '－' || r == '—' {
			return -1
		}
		return unicode.ToLower(r)
	}, strings.TrimSpace(raw))
}

// parseAwardAlias 解析奖项文本为规范枚举，兼容 third_place 及中英文别名。
func parseAwardAlias(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", invalidRankingParam("奖项不能为空")
	}
	if v, ok := awardAliasMap[normalizeAwardKey(raw)]; ok {
		return v, nil
	}
	return "", invalidRankingParam("奖项不合法：%s", raw)
}

// BuildScoreImportTemplate 生成成绩导入模板（xlsx）：固定五列 + 填写说明工作表。
func BuildScoreImportTemplate() ([]byte, error) {
	return excel.WriteWorkbook(
		excel.Sheet{
			Name: "成绩导入模板",
			Columns: []excel.Column{
				{Header: "姓名", Width: 16},
				{Header: "证件号", Width: 24, Text: true},
				{Header: "奖项", Width: 14},
				{Header: "晋级决赛", Width: 12},
				{Header: "备注", Width: 28},
			},
			Rows: [][]any{},
		},
		excel.Sheet{
			Name: "填写说明",
			Columns: []excel.Column{
				{Header: "列名", Width: 12},
				{Header: "是否必填", Width: 10},
				{Header: "说明", Width: 72},
				{Header: "示例", Width: 24},
			},
			Rows: [][]any{
				{"姓名", "是", "选手姓名", "张小雨"},
				{"证件号", "是", "18 位大陆居民身份证号；护照等非大陆证件需先人工报名建档", "110101201501011001"},
				{"奖项", "是", "champion/runner_up/third/elite_dancer/special_gold/gold/silver；兼容 third_place 及 冠军/亚军/季军、一等奖/二等奖/三等奖、金奖/银奖等", "冠军"},
				{"晋级决赛", "否", "是/否、true/false、1/0，留空按否处理", "是"},
				{"备注", "否", "附加说明，最长 500 字", "初赛第一名"},
			},
		},
	)
}

// ScoreImportInput 是成绩上传解析预览输入。
type ScoreImportInput struct {
	EventID     uuid.UUID
	Level       string
	DanceType   string
	ImportBatch string
	File        []byte
}

// ScoreImportRow 是预览行 DO。
type ScoreImportRow struct {
	RowNo           int
	Name            string
	IDCardNo        string
	IDCardMasked    string
	IDType          string
	Award           string
	AwardLabel      string
	AdvancedToFinal bool
	Remark          string
	MatchStatus     string
	PlayerID        uuid.UUID
	PlayerNo        string
	Error           string
	Warnings        []string
}

// ScoreImportPreview 是成绩导入预览聚合结果（不落库）。
type ScoreImportPreview struct {
	TotalRows   int
	Matched     int
	Created     int
	ErrorCount  int
	CanImport   bool
	Errors      []string
	Warnings    []string
	ImportBatch string
	Rows        []*ScoreImportRow
}

// ScoreConfirmRow 是确认发布时提交的行（来自预览或 Excel 解析）。
type ScoreConfirmRow struct {
	RowNo           int
	Name            string
	IDCardNo        string
	Award           string
	AdvancedToFinal bool
	Remark          string
}

// ScoreConfirmInput 是确认发布输入，支持重新上传文件或提交预览行。
type ScoreConfirmInput struct {
	EventID     uuid.UUID
	Level       string
	DanceType   string
	ImportBatch string
	File        []byte
	Rows        []*ScoreConfirmRow
}

// ScoreImportResult 是确认发布结果。
type ScoreImportResult struct {
	EventID        uuid.UUID
	BoardID        uuid.UUID
	ImportBatch    string
	TotalRows      int
	Matched        int
	Created        int
	CreatedPlayers int
	Results        []*Result
}

// ScoreImportUsecase 负责成绩 Excel 解析预览、选手匹配/建档与确认发布。
// 复用 RankingUsecase 的发布与重算逻辑，以及 PlayerUsecase 的证件号标准化/HMAC 匹配。
type ScoreImportUsecase struct {
	ranking *RankingUsecase
	players *playerbiz.PlayerUsecase
}

// NewScoreImportUsecase 创建成绩导入用例。
func NewScoreImportUsecase(ranking *RankingUsecase, players *playerbiz.PlayerUsecase) *ScoreImportUsecase {
	return &ScoreImportUsecase{ranking: ranking, players: players}
}

// Template 校验赛事存在后返回成绩导入模板字节。
func (uc *ScoreImportUsecase) Template(ctx context.Context, eventID uuid.UUID) ([]byte, error) {
	if _, err := uc.ranking.events.FindByID(ctx, eventID); err != nil {
		return nil, err
	}
	return BuildScoreImportTemplate()
}

// rawScoreRow 是 Excel/请求行的中间解析结果。
type rawScoreRow struct {
	RowNo           int
	Name            string
	IDCardNo        string
	Award           string
	AdvancedToFinal bool
	Remark          string
	ParseErr        string
}

// normalizeHeaderText 归一化表头文本：去 BOM、去全部空白，便于按名称定位列。
func normalizeHeaderText(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

func locateScoreColumn(headers map[string]int, aliases ...string) int {
	for _, alias := range aliases {
		if idx, ok := headers[normalizeHeaderText(alias)]; ok {
			return idx
		}
	}
	return -1
}

func scoreCellValue(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

func parseAdvancedToFinal(raw string) (bool, error) {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", "否", "no", "n", "false", "0":
		return false, nil
	case "是", "yes", "y", "true", "1":
		return true, nil
	default:
		return false, fmt.Errorf("晋级决赛取值不合法（应为 是/否、true/false 或 1/0）")
	}
}

// parseScoreWorkbookFile 按表头定位解析成绩 Excel 文件为原始行。
func parseScoreWorkbookFile(data []byte) ([]*rawScoreRow, error) {
	if len(data) == 0 {
		return nil, invalidRankingParam("请上传成绩 Excel 文件")
	}
	if len(data) > maxScoreImportExcelBytes {
		return nil, invalidRankingParam("Excel 文件不能超过 10MB")
	}
	rows, err := excel.ReadRows(data)
	if err != nil {
		return nil, invalidRankingParam("Excel 文件无法解析：%v", err)
	}
	headerRow := -1
	var colName, colID, colAward, colAdvanced, colRemark int
	for i, row := range rows {
		headers := make(map[string]int, len(row))
		for c, cell := range row {
			h := normalizeHeaderText(cell)
			if h == "" {
				continue
			}
			if _, exists := headers[h]; !exists {
				headers[h] = c
			}
		}
		cn := locateScoreColumn(headers, "姓名", "选手姓名")
		ci := locateScoreColumn(headers, "证件号", "证件号码", "身份证号", "身份证号码")
		ca := locateScoreColumn(headers, "奖项", "获奖奖项", "名次")
		if cn >= 0 && ci >= 0 && ca >= 0 {
			headerRow = i
			colName, colID, colAward = cn, ci, ca
			colAdvanced = locateScoreColumn(headers, "晋级决赛", "是否晋级决赛")
			colRemark = locateScoreColumn(headers, "备注", "说明")
			break
		}
	}
	if headerRow < 0 {
		return nil, invalidRankingParam("Excel 缺少必需列：姓名、证件号、奖项")
	}
	out := make([]*rawScoreRow, 0)
	for ri := headerRow + 1; ri < len(rows); ri++ {
		raw := rows[ri]
		allEmpty := true
		for _, c := range raw {
			if strings.TrimSpace(c) != "" {
				allEmpty = false
				break
			}
		}
		if allEmpty {
			continue
		}
		r := &rawScoreRow{
			RowNo:    ri + 1,
			Name:     scoreCellValue(raw, colName),
			IDCardNo: scoreCellValue(raw, colID),
			Award:    scoreCellValue(raw, colAward),
			Remark:   scoreCellValue(raw, colRemark),
		}
		if colAdvanced >= 0 {
			adv, perr := parseAdvancedToFinal(scoreCellValue(raw, colAdvanced))
			if perr != nil {
				r.ParseErr = perr.Error()
			} else {
				r.AdvancedToFinal = adv
			}
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, invalidRankingParam("Excel 中没有数据行")
	}
	return out, nil
}

func newScoreImportBatch(now time.Time) string {
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	return "score-" + now.UTC().Format("20060102150405") + "-" + suffix
}

func maskScoreIDCard(normalized string) string {
	runes := []rune(normalized)
	if len(runes) == 0 {
		return ""
	}
	if len(runes) >= 10 {
		return string(runes[:3]) + "***********" + string(runes[len(runes)-4:])
	}
	return strings.Repeat("*", len(runes))
}

// resolveEventBoard 校验赛事与榜单（赛季 × 组别 × 舞种）归属关系。
func (uc *ScoreImportUsecase) resolveEventBoard(ctx context.Context, eventID uuid.UUID, level, danceType string) (*Board, error) {
	level = strings.TrimSpace(level)
	danceType = strings.TrimSpace(danceType)
	switch level {
	case LevelU11, LevelU13, LevelU15:
	default:
		return nil, invalidRankingParam("组别必须是 U11、U13、U15 之一")
	}
	switch danceType {
	case DanceTypeClassical, DanceTypeFolk:
	default:
		return nil, invalidRankingParam("舞种必须是 classical、folk 之一")
	}
	event, err := uc.ranking.events.FindByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	board, err := uc.ranking.repo.FindBoardByKey(ctx, event.SeasonID, level, danceType)
	if err != nil {
		return nil, err
	}
	if board.SeasonID != event.SeasonID {
		return nil, invalidRankingParam("榜单与赛事不属于同一赛季")
	}
	return board, nil
}

// buildPreview 逐行校验原始成绩行、匹配已有选手并返回预览（不写库、不建档）。
func (uc *ScoreImportUsecase) buildPreview(ctx context.Context, board *Board, rawRows []*rawScoreRow, importBatch string) *ScoreImportPreview {
	preview := &ScoreImportPreview{
		Errors:   make([]string, 0),
		Warnings: make([]string, 0),
		Rows:     make([]*ScoreImportRow, 0, len(rawRows)),
	}
	seen := make(map[string]int)
	addError := func(row *ScoreImportRow, msg string) {
		if row.Error != "" {
			return
		}
		row.Error = msg
		preview.Errors = append(preview.Errors, fmt.Sprintf("第 %d 行：%s", row.RowNo, msg))
		preview.ErrorCount++
	}
	for _, raw := range rawRows {
		if raw == nil {
			continue
		}
		preview.TotalRows++
		row := &ScoreImportRow{
			RowNo:           raw.RowNo,
			Name:            strings.TrimSpace(raw.Name),
			IDCardNo:        strings.TrimSpace(raw.IDCardNo),
			Award:           raw.Award,
			AdvancedToFinal: raw.AdvancedToFinal,
			Remark:          strings.TrimSpace(raw.Remark),
			Warnings:        make([]string, 0),
		}
		preview.Rows = append(preview.Rows, row)
		if raw.ParseErr != "" {
			addError(row, raw.ParseErr)
			continue
		}
		if row.Name == "" {
			addError(row, "姓名不能为空")
			continue
		}
		if row.IDCardNo == "" {
			addError(row, "证件号不能为空")
			continue
		}
		normalized, idType, nerr := playerbiz.NormalizeIDCard(row.IDCardNo)
		if nerr != nil || normalized == "" {
			addError(row, "证件号格式不合法")
			continue
		}
		row.IDCardNo = normalized
		row.IDType = idType
		row.IDCardMasked = maskScoreIDCard(normalized)
		award, aerr := parseAwardAlias(raw.Award)
		if aerr != nil {
			addError(row, aerr.Error())
			continue
		}
		row.Award = award
		row.AwardLabel = awardLabel(award)

		// 按证件号 HMAC 匹配已有选手；未建档的大陆身份证标记待建档，其他证件需人工建档
		hash := playerbiz.HashIDCard(normalized)
		player, findErr := uc.players.FindByIDCardHash(ctx, hash)
		switch {
		case findErr == nil && player != nil:
			row.MatchStatus = ScoreImportMatchMatched
			row.PlayerID = player.ID
			row.PlayerNo = player.PlayerNo
			if strings.TrimSpace(player.Name) != row.Name {
				w := fmt.Sprintf("姓名与已建档档案不一致（档案姓名：%s）", player.Name)
				row.Warnings = append(row.Warnings, w)
				preview.Warnings = append(preview.Warnings, fmt.Sprintf("第 %d 行：%s", row.RowNo, w))
			}
		case findErr == nil || errors.Is(findErr, playerbiz.ErrPlayerNotFound):
			if idType != playerbiz.IDTypeIDCard {
				row.MatchStatus = ScoreImportMatchUnmatched
				addError(row, "非大陆身份证选手需先人工建档（护照等非大陆证件请先人工报名建档）")
				continue
			}
			row.MatchStatus = ScoreImportMatchCreated
		default:
			addError(row, fmt.Sprintf("查询选手档案失败：%v", findErr))
			continue
		}

		// 同一选手在文件内重复出现会阻止导入
		identity := row.IDCardNo
		if prev, ok := seen[identity]; ok {
			addError(row, fmt.Sprintf("与第 %d 行重复（同一选手）", prev))
			continue
		}
		seen[identity] = row.RowNo
	}
	for _, r := range preview.Rows {
		if r.Error != "" {
			continue
		}
		switch r.MatchStatus {
		case ScoreImportMatchMatched:
			preview.Matched++
		case ScoreImportMatchCreated:
			preview.Created++
		}
	}
	batch := strings.TrimSpace(importBatch)
	if batch == "" {
		batch = newScoreImportBatch(time.Now())
	}
	preview.ImportBatch = batch
	preview.CanImport = preview.ErrorCount == 0 && preview.TotalRows > 0
	_ = board
	return preview
}

// PreviewImport 解析上传的成绩 Excel 并返回预览（不落库）。
func (uc *ScoreImportUsecase) PreviewImport(ctx context.Context, input *ScoreImportInput) (*ScoreImportPreview, error) {
	if input == nil {
		return nil, invalidRankingParam("导入参数不能为空")
	}
	rawRows, err := parseScoreWorkbookFile(input.File)
	if err != nil {
		return nil, err
	}
	board, err := uc.resolveEventBoard(ctx, input.EventID, input.Level, input.DanceType)
	if err != nil {
		return nil, err
	}
	return uc.buildPreview(ctx, board, rawRows, input.ImportBatch), nil
}

// ConfirmImport 确认发布：校验归属与全部行，无错误时建档缺失选手并发布成绩、触发重算。
func (uc *ScoreImportUsecase) ConfirmImport(ctx context.Context, input *ScoreConfirmInput) (*ScoreImportResult, error) {
	if input == nil {
		return nil, invalidRankingParam("导入参数不能为空")
	}
	board, err := uc.resolveEventBoard(ctx, input.EventID, input.Level, input.DanceType)
	if err != nil {
		return nil, err
	}
	var rawRows []*rawScoreRow
	if len(input.File) > 0 {
		rawRows, err = parseScoreWorkbookFile(input.File)
		if err != nil {
			return nil, err
		}
	} else {
		for i, r := range input.Rows {
			if r == nil {
				continue
			}
			rowNo := r.RowNo
			if rowNo <= 0 {
				rowNo = i + 1
			}
			rawRows = append(rawRows, &rawScoreRow{
				RowNo: rowNo, Name: r.Name, IDCardNo: r.IDCardNo,
				Award: r.Award, AdvancedToFinal: r.AdvancedToFinal, Remark: r.Remark,
			})
		}
		if len(rawRows) == 0 {
			return nil, invalidRankingParam("成绩行不能为空")
		}
	}
	preview := uc.buildPreview(ctx, board, rawRows, input.ImportBatch)
	if preview.ErrorCount > 0 {
		return nil, invalidRankingParam("导入数据校验失败：%s", strings.Join(preview.Errors, "；"))
	}
	if !preview.CanImport {
		return nil, invalidRankingParam("没有可导入的有效数据")
	}

	// 发布前预检，避免重复发布时已为本批新选手建档
	eventID, boardID := input.EventID, board.ID
	existing, err := uc.ranking.repo.ListResults(ctx, &ResultFilter{
		EventID: &eventID, BoardID: &boardID, Status: ResultStatusPublished,
	})
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		return nil, ErrResultAlreadyPublished
	}

	createdCache := make(map[string]uuid.UUID)
	createdPlayers := 0
	publishRows := make([]*ScorePublishRow, 0, len(preview.Rows))
	for _, r := range preview.Rows {
		if r.Error != "" {
			continue
		}
		playerID := r.PlayerID
		if playerID == uuid.Nil {
			if cached, ok := createdCache[r.IDCardNo]; ok {
				playerID = cached
			} else {
				hash := playerbiz.HashIDCard(r.IDCardNo)
				existingPlayer, findErr := uc.players.FindByIDCardHash(ctx, hash)
				switch {
				case findErr == nil && existingPlayer != nil:
					playerID = existingPlayer.ID
					r.PlayerID = existingPlayer.ID
					r.PlayerNo = existingPlayer.PlayerNo
				case findErr == nil || errors.Is(findErr, playerbiz.ErrPlayerNotFound):
					if r.IDType != playerbiz.IDTypeIDCard {
						return nil, invalidRankingParam("第 %d 行：非大陆身份证选手需先人工建档", r.RowNo)
					}
					created, cerr := uc.players.CreatePlayer(ctx, &playerbiz.Player{
						Name: r.Name, IDType: r.IDType,
					}, r.IDCardNo)
					if cerr != nil {
						if errors.Is(cerr, playerbiz.ErrPlayerIDCardExists) {
							again, ferr := uc.players.FindByIDCardHash(ctx, hash)
							if ferr != nil {
								return nil, cerr
							}
							playerID = again.ID
							r.PlayerID = again.ID
							r.PlayerNo = again.PlayerNo
						} else {
							return nil, cerr
						}
					} else {
						playerID = created.ID
						r.PlayerID = created.ID
						r.PlayerNo = created.PlayerNo
						createdPlayers++
					}
				default:
					return nil, findErr
				}
				createdCache[r.IDCardNo] = playerID
			}
		}
		var remark *string
		if r.Remark != "" {
			v := r.Remark
			remark = &v
		}
		publishRows = append(publishRows, &ScorePublishRow{
			PlayerID:        playerID,
			Award:           r.Award,
			AdvancedToFinal: r.AdvancedToFinal,
			Remark:          remark,
		})
	}

	batch := preview.ImportBatch
	batchPtr := batch
	results, err := uc.ranking.PublishEventScores(ctx, eventID, boardID, publishRows, &batchPtr, audit.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.ranking.recorder, audit.Entry{
		AdminID: audit.AdminID(ctx), Action: audit.ActionRankingScoresImport,
		TargetType: "event", TargetID: eventID.String(),
		Detail: map[string]any{
			"event_id":        eventID.String(),
			"board_id":        boardID.String(),
			"level":           board.Level,
			"dance_type":      board.DanceType,
			"import_batch":    batch,
			"total_rows":      preview.TotalRows,
			"matched":         preview.Matched,
			"created":         preview.Created,
			"created_players": createdPlayers,
			"result_count":    len(results),
		},
	})
	return &ScoreImportResult{
		EventID: eventID, BoardID: boardID, ImportBatch: batch,
		TotalRows: preview.TotalRows, Matched: preview.Matched, Created: preview.Created,
		CreatedPlayers: createdPlayers, Results: results,
	}, nil
}
