package service

import (
	"encoding/json"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	lotbiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	"github.com/welcomemonth/uwum-elite/pkg/excel"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
	"google.golang.org/protobuf/encoding/protojson"
)

// maxLotteryImportFileBytes 与 biz 层导入上限保持一致（30MB）。
const maxLotteryImportFileBytes = 30 * 1024 * 1024

// lotteryImportGroupDTO 是导入预览中的分组展示信息。
type lotteryImportGroupDTO struct {
	Genre      string `json:"genre"`
	GenreLabel string `json:"genreLabel"`
	AgeGroup   string `json:"ageGroup"`
	Letter     string `json:"letter"`
	Size       int    `json:"size"`
}

// lotteryImportRowDTO 是预览行响应（证件号/手机号脱敏）。
type lotteryImportRowDTO struct {
	RowNo        int      `json:"rowNo"`
	Name         string   `json:"name"`
	IDCardMasked string   `json:"idCardMasked"`
	Genre        string   `json:"genre"`
	GenreLabel   string   `json:"genreLabel"`
	AgeGroup     string   `json:"ageGroup"`
	Institution  string   `json:"institution"`
	Program      string   `json:"program"`
	PhoneMasked  string   `json:"phoneMasked"`
	MatchStatus  string   `json:"matchStatus"`
	PlayerID     string   `json:"playerId"`
	PlayerNo     string   `json:"playerNo"`
	Error        string   `json:"error"`
	Warnings     []string `json:"warnings"`
}

// lotteryImportPreviewDTO 是导入预览响应。
type lotteryImportPreviewDTO struct {
	TotalRows   int                      `json:"totalRows"`
	Matched     int                      `json:"matched"`
	Created     int                      `json:"created"`
	Skipped     int                      `json:"skipped"`
	ErrorCount  int                      `json:"errorCount"`
	CanImport   bool                     `json:"canImport"`
	Rows        []*lotteryImportRowDTO   `json:"rows"`
	Warnings    []string                 `json:"warnings"`
	Errors      []string                 `json:"errors"`
	Groups      []*lotteryImportGroupDTO `json:"groups"`
	ImportBatch string                   `json:"importBatch"`
}

func genreDisplayLabel(genre string) string {
	switch genre {
	case "classical":
		return "古典舞"
	case "folk":
		return "民族民间舞"
	default:
		return genre
	}
}

func convertImportPreview(p *lotbiz.LotteryImportPreview) *lotteryImportPreviewDTO {
	out := &lotteryImportPreviewDTO{
		TotalRows:   p.TotalRows,
		Matched:     p.Matched,
		Created:     p.Created,
		Skipped:     p.Skipped,
		ErrorCount:  p.ErrorCount,
		CanImport:   p.CanImport,
		Rows:        make([]*lotteryImportRowDTO, 0, len(p.Rows)),
		Warnings:    append([]string(nil), p.Warnings...),
		Errors:      append([]string(nil), p.Errors...),
		Groups:      make([]*lotteryImportGroupDTO, 0, len(p.Groups)),
		ImportBatch: p.ImportBatch,
	}
	for _, r := range p.Rows {
		out.Rows = append(out.Rows, &lotteryImportRowDTO{
			RowNo:        r.RowNo,
			Name:         r.Name,
			IDCardMasked: r.IDCardMasked,
			Genre:        r.Genre,
			GenreLabel:   genreDisplayLabel(r.Genre),
			AgeGroup:     r.AgeGroup,
			Institution:  r.Institution,
			Program:      r.Program,
			PhoneMasked:  mask.Phone(r.ContactPhone),
			MatchStatus:  r.MatchStatus,
			PlayerID:     uuidString(r.PlayerID),
			PlayerNo:     r.PlayerNo,
			Error:        r.Error,
			Warnings:     append([]string(nil), r.Warnings...),
		})
	}
	for _, g := range p.Groups {
		out.Groups = append(out.Groups, &lotteryImportGroupDTO{
			Genre: g.Genre, GenreLabel: genreDisplayLabel(g.Genre),
			AgeGroup: g.AgeGroup, Letter: g.Letter, Size: g.Size,
		})
	}
	return out
}

func uuidString(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

// parseLotteryImportTime 解析导入表单时间：支持 RFC3339 / ISO 8601 或无时区的 YYYY-MM-DD HH:mm。
func parseLotteryImportTime(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			utc := t.UTC()
			return &utc, nil
		}
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05", "2006-01-02 15:04",
		"2006-01-02T15:04:05", "2006-01-02T15:04",
	} {
		if t, err := time.ParseInLocation(layout, raw, excel.DefaultLocation); err == nil {
			utc := t.UTC()
			return &utc, nil
		}
	}
	return nil, invalidLotteryServiceParam("时间格式不合法，需为 YYYY-MM-DD HH:mm 或 ISO 8601：" + raw)
}

// parseLotteryImportRequest 解析 multipart/form-data 抽签导入请求。
func parseLotteryImportRequest(ctx httpk.Context) (*lotbiz.LotteryImportInput, error) {
	r := ctx.Request()
	// 在业务层 30MB 之外预留 multipart 开销
	r.Body = http.MaxBytesReader(ctx.Response(), r.Body, maxLotteryImportFileBytes+2*1024*1024)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return nil, invalidLotteryServiceParam("上传内容不是合法的 multipart/form-data 或超过大小限制")
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	get := func(key string) string {
		if r.MultipartForm == nil {
			return ""
		}
		if vs := r.MultipartForm.Value[key]; len(vs) > 0 {
			return strings.TrimSpace(vs[0])
		}
		return ""
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		return nil, invalidLotteryServiceParam("请上传抽签名单 Excel 文件（字段 file）")
	}
	defer file.Close()
	if strings.ToLower(path.Ext(header.Filename)) != ".xlsx" {
		return nil, invalidLotteryServiceParam("仅支持 .xlsx 格式的 Excel 文件")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxLotteryImportFileBytes+1))
	if err != nil {
		return nil, invalidLotteryServiceParam("读取 Excel 文件失败")
	}
	if len(data) == 0 || len(data) > maxLotteryImportFileBytes {
		return nil, invalidLotteryServiceParam("Excel 文件大小必须在 1 字节到 30MB 之间")
	}

	input := &lotbiz.LotteryImportInput{File: data, Title: get("title"), ImportBatch: get("import_batch")}
	if raw := get("event_id"); raw != "" {
		id, err := parseEventID(raw)
		if err != nil {
			return nil, err
		}
		input.EventID = &id
	}
	if input.StartAt, err = parseLotteryImportTime(get("start_at")); err != nil {
		return nil, err
	}
	if input.EndAt, err = parseLotteryImportTime(get("end_at")); err != nil {
		return nil, err
	}
	if raw := get("remind_before_minutes"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil {
			return nil, invalidLotteryServiceParam("remind_before_minutes 必须是整数")
		}
		input.RemindBeforeMinutes = v
	}
	if raw := get("replace"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return nil, invalidLotteryServiceParam("replace 必须是布尔值")
		}
		input.Replace = v
	}
	input.SMSRemindTemplate = optionalString(get("sms_remind_template"))
	input.SMSResultTemplate = optionalString(get("sms_result_template"))
	input.CompetitionTime = optionalString(get("competition_time"))
	input.CompetitionVenue = optionalString(get("competition_venue"))
	return input, nil
}

func optionalString(v string) *string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	return &v
}

// PreviewLotteryImportHTTP 处理 POST /v1/lottery-sessions/import/preview（multipart/form-data）。
// 仅解析并返回预览（不写库、不建档）；错误行以 rows[].error 与 errors 返回。
func (s *LotterySessionService) PreviewLotteryImportHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	input, err := parseLotteryImportRequest(ctx)
	if err != nil {
		return err
	}
	preview, err := s.uc.PreviewExcelImport(ctx.Request().Context(), input)
	if err != nil {
		return err
	}
	return ctx.JSON(http.StatusOK, convertImportPreview(preview))
}

// ConfirmLotteryImportHTTP 处理 POST /v1/lottery-sessions/import（multipart/form-data）。
// 校验通过后建档缺失选手并创建/覆盖抽签会话，返回会话字段 + warnings/importBatch/replaced。
func (s *LotterySessionService) ConfirmLotteryImportHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	input, err := parseLotteryImportRequest(ctx)
	if err != nil {
		return err
	}
	result, err := s.uc.ConfirmExcelImport(ctx.Request().Context(), input)
	if err != nil {
		return err
	}
	// 复用 protojson 输出会话结构，保持与现有抽签接口字段命名一致（camelCase）
	raw, err := protojson.Marshal(convertLotterySession(result.Session))
	if err != nil {
		return err
	}
	payload := make(map[string]any)
	if err := json.Unmarshal(raw, &payload); err != nil {
		return err
	}
	payload["warnings"] = append([]string(nil), result.Warnings...)
	payload["importBatch"] = result.ImportBatch
	payload["replaced"] = result.Replaced
	payload["matched"] = result.Matched
	payload["created"] = result.Created
	payload["skipped"] = result.Skipped
	return ctx.JSON(http.StatusOK, payload)
}

// ExportLotterySessionHTTP 处理 GET /v1/lottery-sessions/{id}/export。
// {id} 兼容抽签会话 UUID 或 public_links.token；仅 admin / super_admin 可导出。
func (s *LotterySessionService) ExportLotterySessionHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	identifier := ctx.Vars().Get("id")
	reqCtx := ctx.Request().Context()
	result, err := s.uc.ExportLotterySession(reqCtx, identifier)
	if err != nil {
		return err
	}
	rows := make([][]any, 0, len(result.Rows))
	for _, r := range result.Rows {
		slot := any("")
		if r.SlotNo != nil {
			slot = *r.SlotNo
		}
		rows = append(rows, []any{
			r.Seq, r.Name, r.IDCard, r.AgeGroup, r.Genre, r.GroupLetter, slot,
			r.DrawOrder, r.DrawnAt, r.DrawMethod, r.DrawnOpenID, r.DrawnNickname,
		})
	}
	data, err := excel.WriteWorkbook(excel.Sheet{
		Name: "抽签结果",
		Columns: []excel.Column{
			{Header: "序号"},
			{Header: "姓名"},
			{Header: "证件号", Text: true},
			{Header: "年龄组"},
			{Header: "舞种"},
			{Header: "分组"},
			{Header: "组内序号"},
			{Header: "出场顺序"},
			{Header: "抽签时间"},
			{Header: "抽签方式"},
			{Header: "抽签微信标识"},
			{Header: "抽签微信昵称"},
		},
		Rows: rows,
	})
	if err != nil {
		return err
	}
	return writeXLSX(ctx, exportFilename("lottery_results"), data)
}
