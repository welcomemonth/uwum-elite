package lottery

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/excel"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
	"github.com/welcomemonth/uwum-elite/pkg/token"
)

// 抽签导入上限与匹配状态常量。
const (
	maxLotteryExcelBytes = 30 * 1024 * 1024
	maxLotteryTitleRunes = 100

	ImportMatchMatched = "matched"
	ImportMatchCreated = "created"
	ImportMatchSkipped = "skipped"
)

// ErrLotterySessionExists 表示关联赛事已有抽签会话且未勾选覆盖。
var ErrLotterySessionExists = errors.Conflict("LOTTERY_SESSION_EXISTS", "该赛事已有抽签会话，需勾选覆盖后重新导入")

// phonePattern 是抽签导入手机号校验口径（与资料/报名保持一致）。
var phonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

// 表头/组别解析正则。
var (
	bracketUAgePattern = regexp.MustCompile(`(?i)U\s*0*(11|13|15)`)
	bracketYearsAge    = regexp.MustCompile(`(11|13|15)\s*岁`)
)

// LotteryImportRow 是导入预览中的一行解析结果。
type LotteryImportRow struct {
	RowNo            int
	Name             string
	IDCardMasked     string
	NormalizedIDCard string
	IDType           string
	Genre            string
	AgeGroup         string
	Institution      string
	Program          string
	ContactPhone     string
	PhoneRaw         string
	MatchStatus      string
	PlayerID         uuid.UUID
	PlayerNo         string
	Error            string
	Warnings         []string
}

// LotteryImportPreview 是抽签 Excel 导入预览结果（不落库）。
type LotteryImportPreview struct {
	TotalRows   int
	Matched     int
	Created     int
	Skipped     int
	ErrorCount  int
	CanImport   bool
	Rows        []*LotteryImportRow
	Warnings    []string
	Errors      []string
	Groups      []*LotteryGroup
	ImportBatch string
}

// LotteryImportInput 是抽签 Excel 导入/预览的输入。
type LotteryImportInput struct {
	File                []byte
	EventID             *uuid.UUID
	Title               string
	StartAt             *time.Time
	EndAt               *time.Time
	RemindBeforeMinutes int
	SMSRemindTemplate   *string
	SMSResultTemplate   *string
	CompetitionTime     *string
	CompetitionVenue    *string
	Replace             bool
	ImportBatch         string
}

// LotteryImportResult 是确认导入的结果。
type LotteryImportResult struct {
	Session     *LotterySession
	Warnings    []string
	ImportBatch string
	Replaced    bool
	Matched     int
	Created     int
	Skipped     int
}

// LotteryManageRepo 是抽签导入覆盖重导入所需的扩展持久化接口。
// 单独声明避免破坏已有 LotterySessionRepo 的测试替身。
type LotteryManageRepo interface {
	FindSessionByEventID(context.Context, uuid.UUID) (*LotterySession, error)
	// ReplaceSession 沿用原会话与链接 token，清空旧分组/条目/短信记录后写入新数据。
	ReplaceSession(context.Context, *LotterySession) (*LotterySession, error)
}

// LotteryExportRow 是抽签结果导出的单行 DO。
type LotteryExportRow struct {
	Seq           int
	Name          string
	IDCard        string
	AgeGroup      string
	Genre         string
	GroupLetter   string
	SlotNo        *int
	DrawOrder     string
	DrawnAt       *time.Time
	DrawMethod    string
	DrawnOpenID   string
	DrawnNickname string
}

// LotteryExportResult 是抽签结果导出聚合结果。
type LotteryExportResult struct {
	Session    *LotterySession
	Rows       []*LotteryExportRow
	DrawnCount int
}

// importParseResult 是内部解析产物，关联预览行与待写入条目。
type importParseResult struct {
	preview    *LotteryImportPreview
	entries    []*LotteryEntry
	entryRows  []*LotteryImportRow
	previewRow []*LotteryImportRow
}

// normalizeHeaderText 归一化表头：去 BOM、全部空白，便于按名称定位列。
func normalizeHeaderText(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n', '\u3000':
			return -1
		}
		return r
	}, s)
}

func locateColumn(headers map[string]int, aliases ...string) int {
	for _, alias := range aliases {
		if idx, ok := headers[normalizeHeaderText(alias)]; ok {
			return idx
		}
	}
	return -1
}

func cellValue(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

// parseAgeGroup 从「组别及场次」文本识别 U11/U13/U15。
func parseAgeGroup(text string) string {
	upper := strings.ToUpper(strings.TrimSpace(text))
	if m := bracketUAgePattern.FindStringSubmatch(upper); len(m) == 2 {
		return "U" + m[1]
	}
	if m := bracketYearsAge.FindStringSubmatch(text); len(m) == 2 {
		return "U" + m[1]
	}
	return ""
}

// parseGenreText 从文本识别舞种：古典舞/民族民间舞。
func parseGenreText(text string) string {
	lower := strings.ToLower(strings.TrimSpace(text))
	switch {
	case lower == "":
		return ""
	case strings.Contains(lower, "古典") || lower == eventbiz.DanceTypeClassical:
		return eventbiz.DanceTypeClassical
	case strings.Contains(lower, "民族") || strings.Contains(lower, "民间") || lower == eventbiz.DanceTypeFolk:
		return eventbiz.DanceTypeFolk
	default:
		return ""
	}
}

// maskIDCardPreview 对预览响应中的证件号脱敏，避免返回明文。
func maskIDCardPreview(normalized string) string {
	runes := []rune(normalized)
	if len(runes) == 0 {
		return ""
	}
	if len(runes) >= 10 {
		return string(runes[:3]) + "***********" + string(runes[len(runes)-4:])
	}
	return strings.Repeat("*", len(runes))
}

// buildAutoGroups 按「年龄组 × 舞种」独立编号自动生成字母分组。
// 组数 = max(N/10, N/15 + 1)，各组人数相差不超过 1，余数补给靠后的组；
// 任一组少于 7 人时产生不阻断的 warnings。
func buildAutoGroups(entries []*LotteryEntry) ([]*LotteryGroup, []string) {
	type groupKey struct{ genre, age string }
	counts := make(map[groupKey]int)
	keys := make([]groupKey, 0)
	for _, e := range entries {
		k := groupKey{genre: e.Genre, age: e.AgeGroup}
		if _, ok := counts[k]; !ok {
			keys = append(keys, k)
		}
		counts[k]++
	}
	// 固定顺序：古典舞优先，其次年龄组升序，保证分组字母稳定。
	genreOrder := func(g string) int {
		if g == eventbiz.DanceTypeClassical {
			return 0
		}
		return 1
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].genre != keys[j].genre {
			return genreOrder(keys[i].genre) < genreOrder(keys[j].genre)
		}
		return keys[i].age < keys[j].age
	})

	groups := make([]*LotteryGroup, 0)
	warnings := make([]string, 0)
	for _, k := range keys {
		n := counts[k]
		if n == 0 {
			continue
		}
		groupCount := int(math.Max(float64(n/10), float64(n/15+1)))
		if groupCount < 1 {
			groupCount = 1
		}
		base := n / groupCount
		rem := n % groupCount
		for i := 0; i < groupCount; i++ {
			size := base
			if i >= groupCount-rem {
				size++
			}
			letter := string(rune('A' + i))
			groups = append(groups, &LotteryGroup{
				Genre: k.genre, AgeGroup: k.age, Letter: letter, Size: size,
			})
			if size < 7 {
				warnings = append(warnings, fmt.Sprintf("分组 %s/%s/%s 仅 %d 人（少于 7 人）",
					genreLabel(k.genre), k.age, letter, size))
			}
		}
	}
	return groups, warnings
}

func genreLabel(genre string) string {
	switch genre {
	case eventbiz.DanceTypeClassical:
		return "古典舞"
	case eventbiz.DanceTypeFolk:
		return "民族民间舞"
	default:
		return genre
	}
}

// newImportBatch 生成导入批次号（未在抽签表建列，记录于响应与审计 detail）。
func newImportBatch(now time.Time) string {
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	return "lottery-" + now.UTC().Format("20060102150405") + "-" + suffix
}

// parseExcelImport 解析 Excel 并按 HMAC 匹配已有选手（不落库、不建档）。
func (uc *LotterySessionUsecase) parseExcelImport(ctx context.Context, input *LotteryImportInput) (*importParseResult, error) {
	if input == nil || len(input.File) == 0 {
		return nil, invalidLotteryParam("请上传抽签名单 Excel 文件")
	}
	if len(input.File) > maxLotteryExcelBytes {
		return nil, invalidLotteryParam("Excel 文件不能超过 30MB")
	}
	rows, err := excel.ReadRows(input.File)
	if err != nil {
		return nil, invalidLotteryParam("Excel 文件无法解析：%v", err)
	}

	// 表头按名称定位：扫描前若干行，找到同时包含必需列的一行
	headerRow := -1
	var colName, colID, colGroup, colGenre, colProgram, colInstitution, colPhone int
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
		cn := locateColumn(headers, "姓名")
		ci := locateColumn(headers, "身份证号", "身份证号码", "证件号", "证件号码")
		cg := locateColumn(headers, "组别及场次", "组别/场次", "组别和场次", "组别场次")
		if cn >= 0 && ci >= 0 && cg >= 0 {
			headerRow = i
			colName, colID, colGroup = cn, ci, cg
			colGenre = locateColumn(headers, "舞种")
			colProgram = locateColumn(headers, "剧目名称", "剧目")
			colInstitution = locateColumn(headers, "选送机构", "机构", "选送单位")
			colPhone = locateColumn(headers, "手机号", "手机", "联系电话", "家长手机号", "家长手机")
			break
		}
	}
	if headerRow < 0 {
		return nil, invalidLotteryParam("Excel 缺少必需列：姓名、身份证号、组别及场次")
	}
	if headerRow == len(rows)-1 {
		return nil, invalidLotteryParam("Excel 中没有数据行")
	}

	preview := &LotteryImportPreview{
		Rows:     make([]*LotteryImportRow, 0),
		Warnings: make([]string, 0),
		Errors:   make([]string, 0),
	}
	parsed := &importParseResult{preview: preview}
	seen := make(map[string]int)
	type candidate struct {
		row   *LotteryImportRow
		entry *LotteryEntry
	}
	candidates := make([]candidate, 0)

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
		preview.TotalRows++
		rowNo := ri + 1 // Excel 真实行号（1 基）
		r := &LotteryImportRow{
			RowNo:       rowNo,
			Name:        cellValue(raw, colName),
			PhoneRaw:    cellValue(raw, colPhone),
			Institution: cellValue(raw, colInstitution),
			Program:     cellValue(raw, colProgram),
			Warnings:    make([]string, 0),
		}
		preview.Rows = append(preview.Rows, r)

		// 姓名必填
		if r.Name == "" {
			r.Error = "姓名不能为空"
			preview.Errors = append(preview.Errors, fmt.Sprintf("第 %d 行：%s", rowNo, r.Error))
			preview.ErrorCount++
			continue
		}

		// 证件号：缺失/非法只产生 warnings 并跳过该行，不阻断其余行导入
		rawID := cellValue(raw, colID)
		if rawID == "" {
			w := "缺少证件号，已跳过该行"
			r.Warnings = append(r.Warnings, w)
			preview.Warnings = append(preview.Warnings, fmt.Sprintf("第 %d 行：%s", rowNo, w))
			r.MatchStatus = ImportMatchSkipped
			r.Genre = ""
			continue
		}
		normalized, idType, nerr := playerbiz.NormalizeIDCard(rawID)
		if nerr != nil || normalized == "" {
			w := "证件号格式不合法，已跳过该行"
			r.Warnings = append(r.Warnings, w)
			preview.Warnings = append(preview.Warnings, fmt.Sprintf("第 %d 行：%s", rowNo, w))
			r.MatchStatus = ImportMatchSkipped
			continue
		}
		r.NormalizedIDCard = normalized
		r.IDType = idType
		r.IDCardMasked = maskIDCardPreview(normalized)

		// 组别及场次 → 年龄组；舞种列优先，缺列/空值时从组别文本识别
		groupText := cellValue(raw, colGroup)
		if groupText == "" {
			r.Error = "组别及场次不能为空"
			preview.Errors = append(preview.Errors, fmt.Sprintf("第 %d 行：%s", rowNo, r.Error))
			preview.ErrorCount++
			continue
		}
		ageGroup := parseAgeGroup(groupText)
		if ageGroup == "" {
			r.Error = "组别及场次无法识别年龄组（U11/U13/U15）"
			preview.Errors = append(preview.Errors, fmt.Sprintf("第 %d 行：%s", rowNo, r.Error))
			preview.ErrorCount++
			continue
		}
		r.AgeGroup = ageGroup

		genreRaw := cellValue(raw, colGenre)
		genre := ""
		if genreRaw != "" {
			genre = parseGenreText(genreRaw)
			if genre == "" {
				r.Error = "舞种无法识别（仅支持古典舞/民族民间舞）"
				preview.Errors = append(preview.Errors, fmt.Sprintf("第 %d 行：%s", rowNo, r.Error))
				preview.ErrorCount++
				continue
			}
		} else {
			genre = parseGenreText(groupText)
			if genre == "" {
				r.Error = "无法识别舞种（请在舞种列填写或于组别文本中包含舞种）"
				preview.Errors = append(preview.Errors, fmt.Sprintf("第 %d 行：%s", rowNo, r.Error))
				preview.ErrorCount++
				continue
			}
		}
		r.Genre = genre

		// 手机号不合法仅提示不阻断，忽略该号码
		if r.PhoneRaw != "" {
			if phonePattern.MatchString(r.PhoneRaw) {
				r.ContactPhone = r.PhoneRaw
			} else {
				w := "手机号不合法，已忽略"
				r.Warnings = append(r.Warnings, w)
				preview.Warnings = append(preview.Warnings, fmt.Sprintf("第 %d 行：%s", rowNo, w))
			}
		}

		// 按证件号 HMAC 匹配已有选手；大陆身份证未建档标记为待建档（预览不写库）
		hash := playerbiz.HashIDCard(normalized)
		player, findErr := uc.players.FindByIDCardHash(ctx, hash)
		switch {
		case findErr == nil && player != nil:
			r.MatchStatus = ImportMatchMatched
			r.PlayerID = player.ID
			r.PlayerNo = player.PlayerNo
		case findErr == nil || errors.Is(findErr, playerbiz.ErrPlayerNotFound):
			if idType != playerbiz.IDTypeIDCard {
				r.Error = "非大陆身份证选手需先人工建档"
				preview.Errors = append(preview.Errors, fmt.Sprintf("第 %d 行：%s", rowNo, r.Error))
				preview.ErrorCount++
				continue
			}
			r.MatchStatus = ImportMatchCreated
		default:
			return nil, findErr
		}

		// 同一场同选手同舞种重复校验（新建选手按证件号归并）
		identity := r.NormalizedIDCard
		if r.MatchStatus == ImportMatchMatched {
			identity = "id:" + r.PlayerID.String()
		}
		dupKey := identity + ":" + r.Genre
		if prev, ok := seen[dupKey]; ok {
			r.Error = fmt.Sprintf("与第 %d 行重复（同一选手同一舞种）", prev)
			r.MatchStatus = ""
			preview.Errors = append(preview.Errors, fmt.Sprintf("第 %d 行：%s", rowNo, r.Error))
			preview.ErrorCount++
			continue
		}
		seen[dupKey] = rowNo

		entry := &LotteryEntry{
			PlayerID:        r.PlayerID,
			Genre:           r.Genre,
			AgeGroup:        r.AgeGroup,
			NameSnapshot:    r.Name,
			ContactPhone:    stringPtrOrNil(r.ContactPhone),
			ProgramSnapshot: stringPtrOrNil(r.Program),
		}
		if r.Institution != "" {
			inst := r.Institution
			entry.InstitutionSnapshot = &inst
		}
		candidates = append(candidates, candidate{row: r, entry: entry})
	}

	// 整理有效候选条目与分组
	entries := make([]*LotteryEntry, 0, len(candidates))
	entryRows := make([]*LotteryImportRow, 0, len(candidates))
	for _, c := range candidates {
		if c.row.Error != "" {
			continue
		}
		entries = append(entries, c.entry)
		entryRows = append(entryRows, c.row)
	}

	if len(entries) == 0 {
		msg := "没有可导入的有效数据"
		preview.Errors = append(preview.Errors, msg)
		preview.ErrorCount++
	} else {
		groups, warnings := buildAutoGroups(entries)
		preview.Groups = groups
		preview.Warnings = append(preview.Warnings, warnings...)
	}

	// 统计最终行状态
	for _, r := range preview.Rows {
		if r.Error != "" {
			continue
		}
		switch r.MatchStatus {
		case ImportMatchMatched:
			preview.Matched++
		case ImportMatchCreated:
			preview.Created++
		case ImportMatchSkipped:
			preview.Skipped++
		}
	}
	preview.CanImport = preview.ErrorCount == 0 && len(entries) > 0
	if input.ImportBatch != "" {
		preview.ImportBatch = input.ImportBatch
	} else {
		preview.ImportBatch = newImportBatch(time.Now())
	}
	parsed.entries = entries
	parsed.entryRows = entryRows
	return parsed, nil
}

func stringPtrOrNil(v string) *string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	return &v
}

// PreviewExcelImport 解析抽签 Excel 并返回预览（不写库、不建档）。
func (uc *LotterySessionUsecase) PreviewExcelImport(ctx context.Context, input *LotteryImportInput) (*LotteryImportPreview, error) {
	if input != nil && input.EventID != nil {
		if _, err := uc.events.FindByID(ctx, *input.EventID); err != nil {
			return nil, err
		}
	}
	parsed, err := uc.parseExcelImport(ctx, input)
	if err != nil {
		return nil, err
	}
	return parsed.preview, nil
}

// createImportedPlayer 为大陆身份证新选手建档，复用 Player 证件号 HMAC 口径。
func (uc *LotterySessionUsecase) createImportedPlayer(ctx context.Context, name, normalized string) (*playerbiz.Player, error) {
	hash := playerbiz.HashIDCard(normalized)
	for i := 0; i < 5; i++ {
		no, err := playerbiz.GeneratePlayerNo()
		if err != nil {
			return nil, err
		}
		created, err := uc.players.CreatePlayer(ctx, &playerbiz.Player{
			PlayerNo:   no,
			Name:       name,
			IDCardHash: &hash,
			IDType:     playerbiz.IDTypeIDCard,
		})
		if err == nil {
			return created, nil
		}
		if errors.Is(err, playerbiz.ErrPlayerIDCardExists) {
			if existing, ferr := uc.players.FindByIDCardHash(ctx, hash); ferr == nil {
				return existing, nil
			}
			return nil, err
		}
		if errors.Is(err, playerbiz.ErrPlayerNoConflict) {
			continue
		}
		return nil, err
	}
	return nil, playerbiz.ErrPlayerNoConflict
}

// ConfirmExcelImport 确认发布抽签导入：校验通过后建档缺失选手并创建/覆盖抽签会话。
// 关联赛事已有抽签时必须 Replace=true，覆盖会清空旧结果与短信记录并沿用原 token。
func (uc *LotterySessionUsecase) ConfirmExcelImport(ctx context.Context, input *LotteryImportInput) (*LotteryImportResult, error) {
	if input == nil {
		return nil, invalidLotteryParam("导入参数不能为空")
	}
	var eventName string
	title := strings.TrimSpace(input.Title)
	if utf8.RuneCountInString(title) > maxLotteryTitleRunes {
		return nil, invalidLotteryParam("抽签名称不能超过 100 字")
	}
	if input.EventID != nil {
		event, err := uc.events.FindByID(ctx, *input.EventID)
		if err != nil {
			return nil, err
		}
		if title != "" {
			eventName = title
		} else {
			eventName = strings.TrimSpace(event.Name)
		}
	} else {
		if title == "" {
			return nil, invalidLotteryParam("未关联赛事时抽签名称不能为空")
		}
		eventName = title
	}
	if input.RemindBeforeMinutes < 0 {
		return nil, invalidLotteryParam("提醒分钟数不能为负数")
	}
	if input.StartAt != nil && input.EndAt != nil && input.EndAt.Before(*input.StartAt) {
		return nil, invalidLotteryParam("抽签结束时间不能早于开始时间")
	}
	if input.CompetitionTime != nil && utf8.RuneCountInString(strings.TrimSpace(*input.CompetitionTime)) > 300 {
		return nil, invalidLotteryParam("比赛时间不能超过 300 字")
	}
	if input.CompetitionVenue != nil && utf8.RuneCountInString(strings.TrimSpace(*input.CompetitionVenue)) > 100 {
		return nil, invalidLotteryParam("比赛地点不能超过 100 字")
	}

	parsed, err := uc.parseExcelImport(ctx, input)
	if err != nil {
		return nil, err
	}
	preview := parsed.preview
	if !preview.CanImport || len(parsed.entries) == 0 {
		msg := "导入数据校验失败"
		if len(preview.Errors) > 0 {
			msg += "：" + strings.Join(preview.Errors, "；")
		}
		return nil, invalidLotteryParam("%s", msg)
	}

	// 为待建档行创建选手（同一证件号多舞种仅建档一次）；所有行校验通过后才开始建档
	createdCache := make(map[string]uuid.UUID)
	createdCount := 0
	for i, row := range parsed.entryRows {
		entry := parsed.entries[i]
		if row.PlayerID != uuid.Nil {
			entry.PlayerID = row.PlayerID
			continue
		}
		if pid, ok := createdCache[row.NormalizedIDCard]; ok {
			entry.PlayerID = pid
			row.PlayerID = pid
			continue
		}
		player, err := uc.createImportedPlayer(ctx, row.Name, row.NormalizedIDCard)
		if err != nil {
			return nil, err
		}
		createdCache[row.NormalizedIDCard] = player.ID
		row.PlayerID = player.ID
		row.PlayerNo = player.PlayerNo
		entry.PlayerID = player.ID
		createdCount++
	}

	remind := input.RemindBeforeMinutes
	if remind == 0 {
		remind = 120
	}
	session := &LotterySession{
		EventID:             input.EventID,
		EventName:           eventName,
		Source:              SourceExcel,
		StartAt:             input.StartAt,
		EndAt:               input.EndAt,
		RemindBeforeMinutes: remind,
		SMSRemindTemplate:   trimStringPtr(input.SMSRemindTemplate),
		SMSResultTemplate:   trimStringPtr(input.SMSResultTemplate),
		CompetitionTime:     trimStringPtr(input.CompetitionTime),
		CompetitionVenue:    trimStringPtr(input.CompetitionVenue),
		CreatedByAdminID:    audit.AdminID(ctx),
		Groups:              preview.Groups,
		Entries:             parsed.entries,
	}
	if err := validateGroups(session.Groups); err != nil {
		return nil, err
	}
	// validateEntries 会校验选手存在、分组匹配并清理抽签结果字段
	if err := uc.validateEntries(ctx, session.Groups, session.Entries); err != nil {
		return nil, err
	}

	batch := strings.TrimSpace(input.ImportBatch)
	if batch == "" {
		batch = newImportBatch(time.Now())
	}

	replaced := false
	var saved *LotterySession
	if session.EventID != nil {
		manage, ok := uc.repo.(LotteryManageRepo)
		if !ok {
			return nil, fmt.Errorf("lottery repo does not support replace")
		}
		existing, err := manage.FindSessionByEventID(ctx, *session.EventID)
		if err != nil && !errors.Is(err, ErrLotterySessionNotFound) {
			return nil, err
		}
		if err == nil && existing != nil {
			if !input.Replace {
				return nil, ErrLotterySessionExists
			}
			// 覆盖重导入：沿用原会话 ID、public_link 与 token，清空旧结果与短信记录
			session.ID = existing.ID
			session.LinkID = existing.LinkID
			session.LinkToken = existing.LinkToken
			session.CreatedByAdminID = existing.CreatedByAdminID
			saved, err = manage.ReplaceSession(ctx, session)
			if err != nil {
				return nil, err
			}
			replaced = true
		}
	}

	if !replaced {
		session.LinkID = uuid.New()
		for i := 0; i < 5; i++ {
			tok, err := token.Generate()
			if err != nil {
				return nil, err
			}
			session.LinkToken = tok
			saved, err = uc.repo.CreateSession(ctx, session)
			if err == nil {
				break
			}
			if errors.Is(err, linkbiz.ErrPublicLinkTokenConflict) {
				continue
			}
			return nil, err
		}
		if saved == nil {
			return nil, linkbiz.ErrPublicLinkTokenConflict
		}
	}

	detail := map[string]any{
		"event_id":        eventIDValue(session.EventID),
		"players":         len(session.Entries),
		"source":          SourceExcel,
		"replace":         replaced,
		"import_batch":    batch,
		"matched":         preview.Matched,
		"created":         preview.Created,
		"skipped":         preview.Skipped,
		"created_players": createdCount,
		"group_count":     len(session.Groups),
		"warning_count":   len(preview.Warnings),
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionLotteryImport, "lottery_session", saved.ID.String(), detail))
	return &LotteryImportResult{
		Session:     saved,
		Warnings:    preview.Warnings,
		ImportBatch: batch,
		Replaced:    replaced,
		Matched:     preview.Matched,
		Created:     preview.Created,
		Skipped:     preview.Skipped,
	}, nil
}

func eventIDValue(id *uuid.UUID) any {
	if id == nil {
		return ""
	}
	return id.String()
}

func trimStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	s := strings.TrimSpace(*v)
	if s == "" {
		return nil
	}
	return &s
}

// FindSessionByIdentifier 按会话 ID 或 public_links.token 查找抽签会话。
func (uc *LotterySessionUsecase) FindSessionByIdentifier(ctx context.Context, identifier string) (*LotterySession, error) {
	identifier = strings.TrimSpace(identifier)
	if identifier == "" {
		return nil, ErrLotterySessionNotFound
	}
	if id, err := uuid.Parse(identifier); err == nil {
		return uc.repo.FindSessionByID(ctx, id)
	}
	sessions, err := uc.repo.ListSessions(ctx, biz.ListUnlimited())
	if err != nil {
		return nil, err
	}
	for _, s := range sessions {
		if s.LinkToken == identifier {
			return s, nil
		}
	}
	return nil, ErrLotterySessionNotFound
}

// ExportLotterySession 生成抽签结果导出行并写 admin.lottery.export 审计日志。
// 证件号仅系统保存 HMAC 哈希：Excel 来源输出脱敏占位，赛事报名来源输出「（报名库无明文）」。
func (uc *LotterySessionUsecase) ExportLotterySession(ctx context.Context, identifier string) (*LotteryExportResult, error) {
	session, err := uc.FindSessionByIdentifier(ctx, identifier)
	if err != nil {
		return nil, err
	}
	rows := make([]*LotteryExportRow, 0, len(session.Entries))
	drawnCount := 0
	for i, e := range session.Entries {
		row := &LotteryExportRow{
			Seq:         i + 1,
			Name:        e.NameSnapshot,
			AgeGroup:    e.AgeGroup,
			Genre:       genreLabel(e.Genre),
			GroupLetter: "",
			DrawMethod:  "未抽签",
			DrawOrder:   "未抽签",
		}
		if e.GroupLetter != nil {
			row.GroupLetter = *e.GroupLetter
		}
		if e.SlotNo != nil {
			row.SlotNo = e.SlotNo
		}
		if e.GroupLetter != nil && e.SlotNo != nil {
			row.DrawOrder = fmt.Sprintf("%s%d", *e.GroupLetter, *e.SlotNo)
		}
		if e.DrawnAt != nil {
			drawnCount++
			t := *e.DrawnAt
			row.DrawnAt = &t
			if e.AutoDrawn {
				row.DrawMethod = "系统自动分配"
			} else {
				row.DrawMethod = "本人抽取"
			}
		}
		// 查询选手证件号哈希用于脱敏展示
		var hash *string
		if player, perr := uc.players.FindByID(ctx, e.PlayerID); perr == nil && player != nil {
			hash = player.IDCardHash
		} else if perr != nil && !errors.Is(perr, playerbiz.ErrPlayerNotFound) {
			return nil, perr
		}
		if session.Source == SourceEvent {
			if hash != nil && strings.TrimSpace(*hash) != "" {
				row.IDCard = "（报名库无明文）"
			}
		} else {
			row.IDCard = mask.IDCardMaskedFromHash(hash)
		}
		rows = append(rows, row)
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionLotteryExport, "lottery_session", session.ID.String(),
		map[string]any{
			"session_id":  session.ID.String(),
			"event_id":    eventIDValue(session.EventID),
			"source":      session.Source,
			"rows":        len(rows),
			"drawn_count": drawnCount,
		}))
	return &LotteryExportResult{Session: session, Rows: rows, DrawnCount: drawnCount}, nil
}
