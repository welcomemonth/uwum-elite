package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strings"

	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	rankingbiz "github.com/welcomemonth/uwum-elite/internal/biz/ranking"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/excel"
)

// maxScoreImportFileBytes 与 biz 层导入上限保持一致（10MB）。
const maxScoreImportFileBytes = 10 * 1024 * 1024

// scoreImportRowDTO 是成绩导入预览行响应（camelCase）。
type scoreImportRowDTO struct {
	RowNo           int      `json:"rowNo"`
	Name            string   `json:"name"`
	IDCardNo        string   `json:"idCardNo"`
	IDCardMasked    string   `json:"idCardMasked"`
	IDType          string   `json:"idType"`
	Award           string   `json:"award"`
	AwardLabel      string   `json:"awardLabel"`
	AdvancedToFinal bool     `json:"advancedToFinal"`
	Remark          string   `json:"remark"`
	MatchStatus     string   `json:"matchStatus"`
	PlayerID        string   `json:"playerId"`
	PlayerNo        string   `json:"playerNo"`
	Error           string   `json:"error"`
	Warnings        []string `json:"warnings"`
}

// scoreImportPreviewDTO 是成绩导入预览响应。
type scoreImportPreviewDTO struct {
	TotalRows   int                  `json:"totalRows"`
	Matched     int                  `json:"matched"`
	Created     int                  `json:"created"`
	ErrorCount  int                  `json:"errorCount"`
	CanImport   bool                 `json:"canImport"`
	Errors      []string             `json:"errors"`
	Warnings    []string             `json:"warnings"`
	ImportBatch string               `json:"importBatch"`
	Rows        []*scoreImportRowDTO `json:"rows"`
}

// scoreImportResultItemDTO 是确认发布后的成绩行响应。
type scoreImportResultItemDTO struct {
	ID              string `json:"id"`
	EventID         string `json:"eventId"`
	BoardID         string `json:"boardId"`
	PlayerID        string `json:"playerId"`
	Award           string `json:"award"`
	Points          int    `json:"points"`
	PrizeAmount     int64  `json:"prizeAmount"`
	AdvancedToFinal bool   `json:"advancedToFinal"`
	Remark          string `json:"remark"`
	Status          string `json:"status"`
	ImportBatch     string `json:"importBatch"`
}

// scoreImportConfirmDTO 是确认发布响应。
type scoreImportConfirmDTO struct {
	ImportBatch    string                      `json:"importBatch"`
	EventID        string                      `json:"eventId"`
	BoardID        string                      `json:"boardId"`
	TotalRows      int                         `json:"totalRows"`
	Matched        int                         `json:"matched"`
	Created        int                         `json:"created"`
	CreatedPlayers int                         `json:"createdPlayers"`
	Results        []*scoreImportResultItemDTO `json:"results"`
}

// scoreImportConfirmRowRequest 是确认发布请求行（兼容预览行字段）。
type scoreImportConfirmRowRequest struct {
	RowNo           int    `json:"rowNo"`
	Name            string `json:"name"`
	PlayerName      string `json:"playerName"`
	IDCardNo        string `json:"idCardNo"`
	IDCard          string `json:"idCard"`
	Award           string `json:"award"`
	AdvancedToFinal bool   `json:"advancedToFinal"`
	Remark          string `json:"remark"`
}

// scoreImportConfirmRequest 是确认发布 JSON 请求体。
type scoreImportConfirmRequest struct {
	ImportBatch string                          `json:"importBatch"`
	Rows        []*scoreImportConfirmRowRequest `json:"rows"`
}

func convertScoreImportPreview(p *rankingbiz.ScoreImportPreview) *scoreImportPreviewDTO {
	out := &scoreImportPreviewDTO{
		TotalRows:   p.TotalRows,
		Matched:     p.Matched,
		Created:     p.Created,
		ErrorCount:  p.ErrorCount,
		CanImport:   p.CanImport,
		Errors:      append([]string(nil), p.Errors...),
		Warnings:    append([]string(nil), p.Warnings...),
		ImportBatch: p.ImportBatch,
		Rows:        make([]*scoreImportRowDTO, 0, len(p.Rows)),
	}
	if out.Errors == nil {
		out.Errors = []string{}
	}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	for _, r := range p.Rows {
		warnings := append([]string(nil), r.Warnings...)
		if warnings == nil {
			warnings = []string{}
		}
		out.Rows = append(out.Rows, &scoreImportRowDTO{
			RowNo:           r.RowNo,
			Name:            r.Name,
			IDCardNo:        r.IDCardNo,
			IDCardMasked:    r.IDCardMasked,
			IDType:          r.IDType,
			Award:           r.Award,
			AwardLabel:      r.AwardLabel,
			AdvancedToFinal: r.AdvancedToFinal,
			Remark:          r.Remark,
			MatchStatus:     r.MatchStatus,
			PlayerID:        uuidString(r.PlayerID),
			PlayerNo:        r.PlayerNo,
			Error:           r.Error,
			Warnings:        warnings,
		})
	}
	return out
}

func convertScoreImportResult(res *rankingbiz.ScoreImportResult) *scoreImportConfirmDTO {
	out := &scoreImportConfirmDTO{
		ImportBatch:    res.ImportBatch,
		EventID:        res.EventID.String(),
		BoardID:        res.BoardID.String(),
		TotalRows:      res.TotalRows,
		Matched:        res.Matched,
		Created:        res.Created,
		CreatedPlayers: res.CreatedPlayers,
		Results:        make([]*scoreImportResultItemDTO, 0, len(res.Results)),
	}
	for _, r := range res.Results {
		out.Results = append(out.Results, &scoreImportResultItemDTO{
			ID:              r.ID.String(),
			EventID:         r.EventID.String(),
			BoardID:         r.BoardID.String(),
			PlayerID:        r.PlayerID.String(),
			Award:           r.Award,
			Points:          r.Points,
			PrizeAmount:     r.PrizeAmount,
			AdvancedToFinal: r.AdvancedToFinal,
			Remark:          conv.DerefString(r.Remark),
			Status:          r.Status,
			ImportBatch:     conv.DerefString(r.ImportBatch),
		})
	}
	return out
}

// parseScoreImportUpload 解析 multipart/form-data 成绩 Excel 上传（字段 file，≤10MB）。
func parseScoreImportUpload(ctx httpk.Context) ([]byte, error) {
	r := ctx.Request()
	// 在业务层 10MB 之外预留 multipart 开销
	r.Body = http.MaxBytesReader(ctx.Response(), r.Body, maxScoreImportFileBytes+2*1024*1024)
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		return nil, invalidRankingServiceParam("上传内容不是合法的 multipart/form-data 或超过大小限制")
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		return nil, invalidRankingServiceParam("请上传成绩 Excel 文件（字段 file）")
	}
	defer file.Close()
	if strings.ToLower(path.Ext(header.Filename)) != ".xlsx" {
		return nil, invalidRankingServiceParam("仅支持 .xlsx 格式的 Excel 文件")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxScoreImportFileBytes+1))
	if err != nil {
		return nil, invalidRankingServiceParam("读取 Excel 文件失败")
	}
	if len(data) == 0 || len(data) > maxScoreImportFileBytes {
		return nil, invalidRankingServiceParam("Excel 文件大小必须在 1 字节到 10MB 之间")
	}
	return data, nil
}

// ScoreImportService 提供成绩模板下载、导入预览/确认与奖金发放表导出（原始 HTTP 适配器）。
type ScoreImportService struct {
	uc      *rankingbiz.ScoreImportUsecase
	ranking *rankingbiz.RankingUsecase
	audit   *systembiz.AuditUsecase
}

// NewScoreImportService 构造成绩导入与奖金导出服务。
func NewScoreImportService(
	uc *rankingbiz.ScoreImportUsecase,
	ranking *rankingbiz.RankingUsecase,
	audit *systembiz.AuditUsecase,
) *ScoreImportService {
	return &ScoreImportService{uc: uc, ranking: ranking, audit: audit}
}

// DownloadScoreTemplateHTTP 处理 GET /v1/events/{event_id}/scores/template。
// 仅 admin / super_admin，返回固定五列 xlsx 模板。
func (s *ScoreImportService) DownloadScoreTemplateHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	eventID, err := parseEventID(ctx.Vars().Get("event_id"))
	if err != nil {
		return err
	}
	data, err := s.uc.Template(ctx.Request().Context(), eventID)
	if err != nil {
		return err
	}
	return writeXLSX(ctx, fmt.Sprintf("score_import_template_%s.xlsx", eventID.String()), data)
}

// PreviewScoreImportHTTP 处理 POST /v1/events/{event_id}/scores/import（multipart）。
// Query 参数：level、dance_type、可选 import_batch。解析并返回预览，不写库、不建档。
func (s *ScoreImportService) PreviewScoreImportHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	eventID, err := parseEventID(ctx.Vars().Get("event_id"))
	if err != nil {
		return err
	}
	data, err := parseScoreImportUpload(ctx)
	if err != nil {
		return err
	}
	q := ctx.Query()
	preview, err := s.uc.PreviewImport(ctx.Request().Context(), &rankingbiz.ScoreImportInput{
		EventID: eventID, Level: q.Get("level"), DanceType: q.Get("dance_type"),
		ImportBatch: q.Get("import_batch"), File: data,
	})
	if err != nil {
		return err
	}
	return ctx.JSON(http.StatusOK, convertScoreImportPreview(preview))
}

// ConfirmScoreImportHTTP 处理 POST /v1/events/{event_id}/scores/import/confirm。
// 支持 multipart 文件（字段 file）或 JSON 预览行（{"rows":[...]}）；
// Query 参数：level、dance_type、可选 import_batch。
func (s *ScoreImportService) ConfirmScoreImportHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	eventID, err := parseEventID(ctx.Vars().Get("event_id"))
	if err != nil {
		return err
	}
	q := ctx.Query()
	input := &rankingbiz.ScoreConfirmInput{
		EventID: eventID, Level: q.Get("level"), DanceType: q.Get("dance_type"),
		ImportBatch: q.Get("import_batch"),
	}
	contentType := strings.ToLower(strings.TrimSpace(ctx.Request().Header.Get("Content-Type")))
	if strings.HasPrefix(contentType, "multipart/form-data") {
		data, err := parseScoreImportUpload(ctx)
		if err != nil {
			return err
		}
		input.File = data
	} else {
		r := ctx.Request()
		r.Body = http.MaxBytesReader(ctx.Response(), r.Body, maxScoreImportFileBytes+2*1024*1024)
		var req scoreImportConfirmRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return invalidRankingServiceParam("请求体不是合法 JSON")
		}
		if input.ImportBatch == "" {
			input.ImportBatch = strings.TrimSpace(req.ImportBatch)
		}
		for _, row := range req.Rows {
			if row == nil {
				continue
			}
			name := strings.TrimSpace(row.Name)
			if name == "" {
				name = strings.TrimSpace(row.PlayerName)
			}
			idCard := strings.TrimSpace(row.IDCardNo)
			if idCard == "" {
				idCard = strings.TrimSpace(row.IDCard)
			}
			input.Rows = append(input.Rows, &rankingbiz.ScoreConfirmRow{
				RowNo: row.RowNo, Name: name, IDCardNo: idCard, Award: row.Award,
				AdvancedToFinal: row.AdvancedToFinal, Remark: row.Remark,
			})
		}
	}
	result, err := s.uc.ConfirmImport(ctx.Request().Context(), input)
	if err != nil {
		return err
	}
	return ctx.JSON(http.StatusOK, convertScoreImportResult(result))
}

// ExportEventPrizesHTTP 处理 GET /v1/events/{event_id}/prizes/export。
// Query 参数：可选 status（pending/granted/skipped）。
func (s *ScoreImportService) ExportEventPrizesHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	eventID, err := parseEventID(ctx.Vars().Get("event_id"))
	if err != nil {
		return err
	}
	status := strings.TrimSpace(ctx.Query().Get("status"))
	reqCtx := ctx.Request().Context()
	rows, err := s.ranking.ExportPrizes(reqCtx, &rankingbiz.PrizeFilter{EventID: &eventID, Status: status})
	if err != nil {
		return err
	}
	targetID := eventID.String()
	return s.writePrizeExport(ctx, "event", &targetID, map[string]any{
		"event_id": eventID.String(), "status": status, "rows": len(rows),
	}, rows)
}

// ExportPrizesHTTP 处理 GET /v1/prizes/export。
// Query 参数与奖金列表一致：season_id、event_id、status；不含分页参数。
func (s *ScoreImportService) ExportPrizesHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	q := ctx.Query()
	seasonID, err := parseOptionalRankingID(q.Get("season_id"), "season_id")
	if err != nil {
		return err
	}
	eventID, err := parseOptionalRankingID(q.Get("event_id"), "event_id")
	if err != nil {
		return err
	}
	status := strings.TrimSpace(q.Get("status"))
	reqCtx := ctx.Request().Context()
	rows, err := s.ranking.ExportPrizes(reqCtx, &rankingbiz.PrizeFilter{
		SeasonID: seasonID, EventID: eventID, Status: status,
	})
	if err != nil {
		return err
	}
	detail := map[string]any{
		"season_id": conv.DerefString(uuidPtrString(seasonID)),
		"event_id":  conv.DerefString(uuidPtrString(eventID)),
		"status":    status,
		"rows":      len(rows),
	}
	return s.writePrizeExport(ctx, "prize", nil, detail, rows)
}

func uuidPtrString(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

// writePrizeExport 生成奖金发放表 xlsx、记录导出审计并以附件返回。
func (s *ScoreImportService) writePrizeExport(ctx httpk.Context, targetType string, targetID *string, detail map[string]any, rows []*rankingbiz.PrizeExportRow) error {
	dataRows := make([][]any, 0, len(rows))
	for _, r := range rows {
		dataRows = append(dataRows, []any{
			r.Seq,
			r.SeasonName,
			r.EventName,
			r.Level,
			r.DanceType,
			r.PlayerName,
			r.InstitutionName,
			r.Award,
			excel.Money(r.Amount),
			r.Status,
			r.GrantedAt,
			r.Note,
		})
	}
	workbook, err := buildXLSX(excel.Sheet{
		Name: "奖金发放表",
		Columns: []excel.Column{
			{Header: "序号"},
			{Header: "赛季"},
			{Header: "赛事"},
			{Header: "组别"},
			{Header: "舞种"},
			{Header: "选手姓名"},
			{Header: "机构名称"},
			{Header: "奖项"},
			{Header: "金额(元)"},
			{Header: "发放状态"},
			{Header: "发放时间"},
			{Header: "备注"},
		},
		Rows: dataRows,
	})
	if err != nil {
		return err
	}
	s.recordScoreExportAudit(ctx.Request().Context(), audit.ActionRankingPrizeExport, targetType, targetID, detail)
	return writeXLSX(ctx, exportFilename("prizes"), workbook)
}

// recordScoreExportAudit 记录导出操作日志；审计失败仅告警，不影响导出结果。
func (s *ScoreImportService) recordScoreExportAudit(ctx context.Context, action, targetType string, targetID *string, detail map[string]any) {
	if s == nil || s.audit == nil {
		return
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		slog.WarnContext(ctx, "导出审计日志序列化失败", "action", action, "error", err)
		return
	}
	detailStr := string(raw)
	tt := targetType
	if _, err := s.audit.Record(ctx, &systembiz.AdminLog{
		AdminID:    auth.AdminID(ctx),
		Action:     action,
		TargetType: &tt,
		TargetID:   targetID,
		Detail:     &detailStr,
	}); err != nil {
		slog.WarnContext(ctx, "记录导出操作日志失败", "action", action, "error", err)
	}
}
