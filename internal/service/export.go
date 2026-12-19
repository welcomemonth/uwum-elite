package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	httpk "github.com/go-kratos/kratos/v3/transport/http"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/excel"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
)

// xlsxContentType 是 xlsx 文件的标准 MIME 类型。
const xlsxContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// ExportService 提供名单导出（原始 HTTP xlsx 响应）的传输层适配器。
// 复用各领域 biz 查询与筛选逻辑，仅 admin / super_admin 可调用，并写 admin_logs。
type ExportService struct {
	regExport   *regbiz.RegistrationExportUsecase
	orderExport *orderbiz.OrderExportUsecase
	waitlist    *waitbiz.WaitlistUsecase
	material    *materialbiz.MaterialUsecase
	audit       *systembiz.AuditUsecase
}

// NewExportService 构造导出服务。
func NewExportService(
	regExport *regbiz.RegistrationExportUsecase,
	orderExport *orderbiz.OrderExportUsecase,
	waitlist *waitbiz.WaitlistUsecase,
	material *materialbiz.MaterialUsecase,
	audit *systembiz.AuditUsecase,
) *ExportService {
	return &ExportService{
		regExport:   regExport,
		orderExport: orderExport,
		waitlist:    waitlist,
		material:    material,
		audit:       audit,
	}
}

// ExportRegistrationsHTTP 处理 GET /v1/events/{event_id}/registrations/export。
// Query 参数：include_canceled（bool，默认 false）。
func (s *ExportService) ExportRegistrationsHTTP(ctx httpk.Context) error {
	if err := requireAdminWrite(ctx); err != nil {
		return err
	}
	eventID, err := parseEventID(ctx.Vars().Get("event_id"))
	if err != nil {
		return err
	}
	includeCanceled := false
	if raw := strings.TrimSpace(ctx.Query().Get("include_canceled")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return registrationServiceParamError("include_canceled 必须是布尔值")
		}
		includeCanceled = v
	}

	reqCtx := ctx.Request().Context()
	rows, err := s.regExport.ExportRegistrations(reqCtx, eventID, includeCanceled)
	if err != nil {
		return err
	}

	dataRows := make([][]any, 0, len(rows))
	for _, r := range rows {
		dataRows = append(dataRows, []any{
			r.OrderNo,
			r.PlayerName,
			r.PlayerNo,
			r.Level,
			r.DanceType,
			r.Institution,
			fmt.Sprintf("%d/%d", r.Completed, r.Total),
			strings.Join(r.MissingItems, ","),
			r.ContactPhone,
			string(r.Status),
			r.CreatedAt,
		})
	}
	workbook, err := buildXLSX(excel.Sheet{
		Name: "报名名单",
		Columns: []excel.Column{
			{Header: "订单号"},
			{Header: "选手姓名"},
			{Header: "选手编号"},
			{Header: "组别"},
			{Header: "舞种"},
			{Header: "机构"},
			{Header: "资料完成度"},
			{Header: "缺失资料项"},
			{Header: "联系电话"},
			{Header: "报名状态"},
			{Header: "报名时间"},
		},
		Rows: dataRows,
	})
	if err != nil {
		return err
	}

	targetType := "event"
	targetID := eventID.String()
	s.recordExportAudit(reqCtx, systembiz.ActionRegistrationExport, targetType, &targetID, map[string]any{
		"event_id":         eventID.String(),
		"include_canceled": includeCanceled,
		"rows":             len(rows),
	})
	return writeXLSX(ctx, exportFilename("registrations"), workbook)
}

// ExportOrdersHTTP 处理 GET /v1/orders/export。
// Query 参数与订单列表一致：filter（AIP-160）、order_by；不含分页参数。
func (s *ExportService) ExportOrdersHTTP(ctx httpk.Context) error {
	if err := requireAdminWrite(ctx); err != nil {
		return err
	}
	q := ctx.Query()
	filterStr := q.Get("filter")
	orderByStr := q.Get("order_by")
	declarations, err := orderListDeclarations()
	if err != nil {
		return err
	}
	filter, err := filtering.ParseFilterString(filterStr, declarations)
	if err != nil {
		return invalidOrderServiceParam(fmt.Sprintf("filter 不合法: %v", err))
	}
	var orderBy ordering.OrderBy
	if err := orderBy.UnmarshalString(orderByStr); err != nil {
		return invalidOrderServiceParam(fmt.Sprintf("order_by 不合法: %v", err))
	}

	reqCtx := ctx.Request().Context()
	rows, err := s.orderExport.ListOrderExports(reqCtx, biz.ListFilter(filter), biz.ListOrderBy(orderBy))
	if err != nil {
		return err
	}

	dataRows := make([][]any, 0, len(rows))
	for _, r := range rows {
		dataRows = append(dataRows, []any{
			r.OrderNo,
			r.TransactionID,
			r.EventName,
			r.Level,
			r.DanceType,
			r.PlayerNo,
			r.PlayerName,
			r.IDType,
			excel.Money(r.Amount),
			string(r.Status),
			r.Source,
			r.PaidAt,
			r.CreatedAt,
		})
	}
	workbook, err := buildXLSX(excel.Sheet{
		Name: "订单列表",
		Columns: []excel.Column{
			{Header: "订单号"},
			{Header: "微信支付单号"},
			{Header: "赛事"},
			{Header: "组别"},
			{Header: "舞种"},
			{Header: "选手编号"},
			{Header: "选手姓名"},
			{Header: "证件类型"},
			{Header: "金额(元)"},
			{Header: "状态"},
			{Header: "来源"},
			{Header: "支付时间"},
			{Header: "创建时间"},
		},
		Rows: dataRows,
	})
	if err != nil {
		return err
	}

	s.recordExportAudit(reqCtx, systembiz.ActionOrderExport, "order", nil, map[string]any{
		"filter":   filterStr,
		"order_by": orderByStr,
		"rows":     len(rows),
	})
	return writeXLSX(ctx, exportFilename("orders"), workbook)
}

// ExportWaitlistsHTTP 处理 GET /v1/waitlists/export。
// Query 参数与候补列表一致：filter（AIP-160）、order_by；不含分页参数。
func (s *ExportService) ExportWaitlistsHTTP(ctx httpk.Context) error {
	if err := requireAdminWrite(ctx); err != nil {
		return err
	}
	q := ctx.Query()
	filterStr := q.Get("filter")
	orderByStr := q.Get("order_by")
	declarations, err := waitlistListDeclarations()
	if err != nil {
		return err
	}
	filter, err := filtering.ParseFilterString(filterStr, declarations)
	if err != nil {
		return invalidWaitlistServiceParam(fmt.Sprintf("filter 不合法: %v", err))
	}
	var orderBy ordering.OrderBy
	if err := orderBy.UnmarshalString(orderByStr); err != nil {
		return invalidWaitlistServiceParam(fmt.Sprintf("order_by 不合法: %v", err))
	}

	reqCtx := ctx.Request().Context()
	rows, err := s.waitlist.ListWaitlistExports(reqCtx, biz.ListFilter(filter), biz.ListOrderBy(orderBy))
	if err != nil {
		return err
	}

	dataRows := make([][]any, 0, len(rows))
	for _, r := range rows {
		dataRows = append(dataRows, []any{
			r.PositionNo,
			r.Name,
			r.IDCardMasked,
			r.Institution,
			r.Phone,
			string(r.Status),
			r.EventName,
			r.Level,
			r.DanceType,
			r.CreatedAt,
			r.NotifiedAt,
			r.HandledAt,
		})
	}
	workbook, err := buildXLSX(excel.Sheet{
		Name: "候补名单",
		Columns: []excel.Column{
			{Header: "队列序号"},
			{Header: "姓名"},
			{Header: "证件号(脱敏)"},
			{Header: "机构"},
			{Header: "联系电话"},
			{Header: "状态"},
			{Header: "赛事"},
			{Header: "组别"},
			{Header: "舞种"},
			{Header: "提交时间"},
			{Header: "通知时间"},
			{Header: "处理时间"},
		},
		Rows: dataRows,
	})
	if err != nil {
		return err
	}

	s.recordExportAudit(reqCtx, systembiz.ActionWaitlistExport, "waitlist", nil, map[string]any{
		"filter":   filterStr,
		"order_by": orderByStr,
		"rows":     len(rows),
	})
	return writeXLSX(ctx, exportFilename("waitlists"), workbook)
}

// ExportMissingMaterialsHTTP 处理 GET /v1/materials/missing/export。
// Query 参数与催收名单列表一致：event_id、level、dance_type、missing_item、deadline_state；不含分页参数。
func (s *ExportService) ExportMissingMaterialsHTTP(ctx httpk.Context) error {
	if err := requireAdminWrite(ctx); err != nil {
		return err
	}
	q := ctx.Query()
	eventIDRaw := strings.TrimSpace(q.Get("event_id"))
	level := strings.TrimSpace(q.Get("level"))
	danceType := strings.TrimSpace(q.Get("dance_type"))
	missingItem := strings.TrimSpace(q.Get("missing_item"))
	deadlineState := strings.TrimSpace(q.Get("deadline_state"))

	filter := &materialbiz.CandidateFilter{
		Level:     level,
		DanceType: danceType,
	}
	if eventIDRaw != "" {
		id, err := conv.ParseUUIDOrErr(eventIDRaw, eventbiz.ErrInvalidEventID)
		if err != nil {
			return err
		}
		filter.EventID = &id
	}

	reqCtx := ctx.Request().Context()
	items, _, err := s.material.ListMissingMaterials(reqCtx, &materialbiz.MissingQuery{
		Filter:        filter,
		MissingItem:   missingItem,
		DeadlineState: deadlineState,
		Offset:        0,
		Limit:         biz.UnlimitedLimit,
		Now:           time.Now().UTC(),
	})
	if err != nil {
		return err
	}

	dataRows := make([][]any, 0, len(items))
	for _, it := range items {
		contacted := "否"
		if it.Contacted {
			contacted = "是"
		}
		dataRows = append(dataRows, []any{
			it.EventName,
			it.Level,
			it.DanceType,
			it.PlayerName,
			it.PlayerNo,
			conv.DerefString(it.ContactPhone),
			fmt.Sprintf("%d/%d", it.Completed, it.Total),
			strings.Join(it.MissingItems, ","),
			it.MaterialDeadline,
			it.MaterialUpdatedAt,
			contacted,
			it.ContactedAt,
			conv.DerefString(it.OrderNo),
		})
	}
	workbook, err := buildXLSX(excel.Sheet{
		Name: "资料催收名单",
		Columns: []excel.Column{
			{Header: "赛事"},
			{Header: "组别"},
			{Header: "舞种"},
			{Header: "选手姓名"},
			{Header: "选手编号"},
			{Header: "联系电话"},
			{Header: "资料完成度"},
			{Header: "缺失项"},
			{Header: "资料截止"},
			{Header: "最后上传"},
			{Header: "已联系"},
			{Header: "联系时间"},
			{Header: "订单号"},
		},
		Rows: dataRows,
	})
	if err != nil {
		return err
	}

	s.recordExportAudit(reqCtx, systembiz.ActionMaterialExport, "material", nil, map[string]any{
		"event_id":       eventIDRaw,
		"level":          level,
		"dance_type":     danceType,
		"missing_item":   missingItem,
		"deadline_state": deadlineState,
		"rows":           len(items),
	})
	return writeXLSX(ctx, exportFilename("missing_materials"), workbook)
}

// recordExportAudit 记录导出操作日志；审计失败仅告警，不影响导出结果。
func (s *ExportService) recordExportAudit(ctx context.Context, action, targetType string, targetID *string, detail map[string]any) {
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

// buildXLSX 生成 xlsx 字节。
func buildXLSX(sheets ...excel.Sheet) ([]byte, error) {
	return excel.WriteWorkbook(sheets...)
}

// writeXLSX 以附件形式返回 xlsx 文件流。
func writeXLSX(ctx httpk.Context, filename string, data []byte) error {
	w := ctx.Response()
	w.Header().Set("Content-Type", xlsxContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, err := w.Write(data)
	return err
}

// exportFilename 生成带时间戳的导出文件名。
func exportFilename(prefix string) string {
	return fmt.Sprintf("%s_%s.xlsx", prefix, time.Now().Format("20060102_150405"))
}
