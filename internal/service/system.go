package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-kratos/kratos/v3/errors"
	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	systemv1 "github.com/welcomemonth/uwum-elite/api/system/v1"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func invalidSystemReason(reason, msg string) error {
	return errors.BadRequest(reason, msg)
}

func parseCSTicketID(raw string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(raw, systembiz.ErrInvalidCSTicketID)
}

func convertContent(c *systembiz.Content) *systemv1.Content {
	if c == nil {
		return nil
	}
	return &systemv1.Content{
		Key: c.Key, Value: c.Value,
		CreatedAt: conv.TimestampOrNil(c.CreatedAt), UpdatedAt: conv.TimestampOrNil(c.UpdatedAt),
	}
}

func convertAdminLog(l *systembiz.AdminLog) *systemv1.AdminLog {
	if l == nil {
		return nil
	}
	return &systemv1.AdminLog{
		Id: l.ID.String(), AdminId: derefUUIDString(l.AdminID), AdminName: l.AdminName,
		Action: l.Action, TargetType: conv.DerefString(l.TargetType),
		TargetId: conv.DerefString(l.TargetID), Detail: conv.DerefString(l.Detail),
		CreatedAt: timestamppb.New(l.CreatedAt),
	}
}

func convertCSTicket(t *systembiz.CSTicket) *systemv1.CSTicket {
	if t == nil {
		return nil
	}
	return &systemv1.CSTicket{
		Id:                    t.ID.String(),
		Type:                  t.Type,
		UserName:              conv.DerefString(t.UserName),
		PhoneMasked:           mask.Phone(t.Phone),
		Content:               t.Content,
		RelatedOrderId:        derefUUIDString(t.RelatedOrderID),
		RelatedRegistrationId: derefUUIDString(t.RelatedRegistrationID),
		Status:                t.Status,
		Remark:                conv.DerefString(t.Remark),
		CreatedByAdminId:      derefUUIDString(t.CreatedByAdminID),
		CreatedByName:         t.CreatedByName,
		CreatedAt:             timestamppb.New(t.CreatedAt),
		UpdatedAt:             timestamppb.New(t.UpdatedAt),
	}
}

// SystemService 是内容配置、操作日志与客服工单的传输层适配器。
type SystemService struct {
	adminv1.UnimplementedSystemServiceServer

	server  *conf.Server
	audit   *systembiz.AuditUsecase
	content *systembiz.ContentUsecase
	tickets *systembiz.CSTicketUsecase
}

// NewSystemService 构造系统域服务。
func NewSystemService(
	server *conf.Server,
	audit *systembiz.AuditUsecase,
	content *systembiz.ContentUsecase,
	tickets *systembiz.CSTicketUsecase,
) *SystemService {
	return &SystemService{server: server, audit: audit, content: content, tickets: tickets}
}

// GetSiteConfig 读取站点域名配置（管理端启动时加载；公开只读）。
func (s *SystemService) GetSiteConfig(_ context.Context, _ *systemv1.GetSiteConfigRequest) (*systemv1.SiteConfig, error) {
	if s.server == nil {
		return &systemv1.SiteConfig{}, nil
	}
	trim := func(v string) string { return strings.TrimRight(strings.TrimSpace(v), "/") }
	adminBase := trim(s.server.GetAdminBaseUrl())
	publicBase := trim(s.server.GetPublicBaseUrl())
	first := func(values ...string) string {
		for _, v := range values {
			if strings.TrimSpace(v) != "" {
				return trim(v)
			}
		}
		return ""
	}
	dashboardBase := first(s.server.GetDashboardBaseUrl(), adminBase, publicBase)
	institutionBase := first(s.server.GetInstitutionBaseUrl(), publicBase, adminBase)
	h5Base := first(s.server.GetH5BaseUrl(), publicBase, adminBase)
	websiteBase := first(s.server.GetWebsiteBaseUrl(), publicBase, adminBase)
	return &systemv1.SiteConfig{
		AdminBaseUrl:       adminBase,
		PublicBaseUrl:      publicBase,
		DashboardBaseUrl:   dashboardBase,
		InstitutionBaseUrl: institutionBase,
		H5BaseUrl:          h5Base,
		WebsiteBaseUrl:     websiteBase,
	}, nil
}

// GetContent 公开读取内容配置（GET 免登录）。
func (s *SystemService) GetContent(ctx context.Context, req *systemv1.GetContentRequest) (*systemv1.Content, error) {
	content, err := s.content.GetContent(ctx, req.Key)
	if err != nil {
		return nil, err
	}
	return convertContent(content), nil
}

// UpdateContent 后台更新内容配置。
func (s *SystemService) UpdateContent(ctx context.Context, req *systemv1.UpdateContentRequest) (*systemv1.Content, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	content, err := s.content.UpdateContent(ctx, req.Key, req.Value, auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertContent(content), nil
}

// ListAdminLogs 查询操作日志（admin / super_admin）。
func (s *SystemService) ListAdminLogs(ctx context.Context, req *systemv1.ListAdminLogsRequest) (*systemv1.AdminLogSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	var adminID *uuid.UUID
	if strings.TrimSpace(req.AdminId) != "" {
		parsed, err := uuid.Parse(strings.TrimSpace(req.AdminId))
		if err != nil {
			return nil, invalidSystemReason(systemv1.ErrorReason_INVALID_ADMIN_LOG_PARAMETER.String(), "admin_id 不是合法 UUID")
		}
		adminID = &parsed
	}
	logs, err := s.audit.ListLogs(ctx, &systembiz.ListLogsQuery{
		AdminID: adminID, Action: req.Action, TargetType: req.TargetType, TargetID: req.TargetId,
		Offset: int(pageToken.Offset), Limit: int(req.PageSize),
	})
	if err != nil {
		return nil, err
	}
	set := &systemv1.AdminLogSet{Logs: make([]*systemv1.AdminLog, 0, len(logs))}
	if len(logs) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, l := range logs {
		set.Logs = append(set.Logs, convertAdminLog(l))
	}
	return set, nil
}

// ListCSTickets 查询客服工单（cs 只返回自己登记的）。
func (s *SystemService) ListCSTickets(ctx context.Context, req *systemv1.ListCSTicketsRequest) (*systemv1.CSTicketSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	query := &systembiz.ListCSTicketsQuery{
		Status: req.Status, Type: req.Type, Offset: int(pageToken.Offset), Limit: int(req.PageSize),
	}
	if auth.AdminRole(ctx) == auth.AccessCS {
		query.CreatedByAdminID = auth.AdminID(ctx)
		if query.CreatedByAdminID == nil {
			return nil, auth.ErrUnauthenticated
		}
	}
	tickets, err := s.tickets.ListCSTickets(ctx, query)
	if err != nil {
		return nil, err
	}
	set := &systemv1.CSTicketSet{Tickets: make([]*systemv1.CSTicket, 0, len(tickets))}
	if len(tickets) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, t := range tickets {
		set.Tickets = append(set.Tickets, convertCSTicket(t))
	}
	return set, nil
}

// GetCSTicket 查询工单详情（cs 仅可查看自己登记的）。
func (s *SystemService) GetCSTicket(ctx context.Context, req *systemv1.GetCSTicketRequest) (*systemv1.CSTicket, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	id, err := parseCSTicketID(req.Id)
	if err != nil {
		return nil, err
	}
	ticket, err := s.tickets.GetCSTicket(ctx, id)
	if err != nil {
		return nil, err
	}
	if auth.AdminRole(ctx) == auth.AccessCS && !isOwnCSTicket(ctx, ticket) {
		return nil, systembiz.ErrCSTicketNotFound
	}
	return convertCSTicket(ticket), nil
}

// CreateCSTicket 登记客服工单（cs / admin / super_admin）。
func (s *SystemService) CreateCSTicket(ctx context.Context, req *systemv1.CreateCSTicketRequest) (*systemv1.CSTicket, error) {
	if err := requireStaffWrite(ctx); err != nil {
		return nil, err
	}
	var orderID, regID *uuid.UUID
	if strings.TrimSpace(req.RelatedOrderId) != "" {
		parsed, err := uuid.Parse(strings.TrimSpace(req.RelatedOrderId))
		if err != nil {
			return nil, invalidSystemReason(systemv1.ErrorReason_INVALID_CS_TICKET_PARAMETER.String(), "related_order_id 不是合法 UUID")
		}
		orderID = &parsed
	}
	if strings.TrimSpace(req.RelatedRegistrationId) != "" {
		parsed, err := uuid.Parse(strings.TrimSpace(req.RelatedRegistrationId))
		if err != nil {
			return nil, invalidSystemReason(systemv1.ErrorReason_INVALID_CS_TICKET_PARAMETER.String(), "related_registration_id 不是合法 UUID")
		}
		regID = &parsed
	}
	created, err := s.tickets.CreateCSTicket(ctx, &systembiz.CSTicket{
		Type: req.Type, UserName: conv.StringPtrOrNil(req.UserName), Phone: req.Phone,
		Content: req.Content, RelatedOrderID: orderID, RelatedRegistrationID: regID,
	}, auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertCSTicket(created), nil
}

// UpdateCSTicket 流转客服工单（cs 仅可更新自己登记的）。
func (s *SystemService) UpdateCSTicket(ctx context.Context, req *systemv1.UpdateCSTicketRequest) (*systemv1.CSTicket, error) {
	if err := requireStaffWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseCSTicketID(req.Id)
	if err != nil {
		return nil, err
	}
	if auth.AdminRole(ctx) == auth.AccessCS {
		ticket, err := s.tickets.GetCSTicket(ctx, id)
		if err != nil {
			return nil, err
		}
		if !isOwnCSTicket(ctx, ticket) {
			return nil, systembiz.ErrCSTicketNotFound
		}
	}
	updated, err := s.tickets.UpdateCSTicket(ctx, id, req.Status, conv.StringPtrOrNil(req.Remark), auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertCSTicket(updated), nil
}

func isOwnCSTicket(ctx context.Context, ticket *systembiz.CSTicket) bool {
	adminID := auth.AdminID(ctx)
	if adminID == nil || ticket.CreatedByAdminID == nil {
		return false
	}
	return *adminID == *ticket.CreatedByAdminID
}

// contentImageMultipartOverhead 是 multipart 请求体在文件大小上限之外预留的开销。
const contentImageMultipartOverhead = 1 * 1024 * 1024

// UploadContentImageHTTP 处理内容图片上传（multipart/form-data 字段 file）。
// 路由由 server 层按 POST /v1/contents/{key}/image 注册，仅 official_account 支持。
func (s *SystemService) UploadContentImageHTTP(ctx httpk.Context) error {
	if err := requireAdminWrite(ctx); err != nil {
		return err
	}
	key := ctx.Vars().Get("key")
	data, contentType, err := readContentImageFile(ctx, "file", systembiz.MaxContentImageSize)
	if err != nil {
		return invalidSystemReason(systemv1.ErrorReason_INVALID_CONTENT_PARAMETER.String(), err.Error())
	}
	// 鉴权信息位于原始请求上下文
	reqCtx := ctx.Request().Context()
	content, err := s.content.UploadContentImage(reqCtx, key, contentType, data, auth.AdminID(reqCtx))
	if err != nil {
		return err
	}
	return ctx.Result(http.StatusOK, convertContent(content))
}

// readContentImageFile 读取 multipart 文件字段并返回字节与声明的 Content-Type。
func readContentImageFile(ctx httpk.Context, field string, maxSize int64) ([]byte, string, error) {
	r := ctx.Request()
	r.Body = http.MaxBytesReader(ctx.Response(), r.Body, maxSize+contentImageMultipartOverhead)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return nil, "", fmt.Errorf("上传请求格式不合法或文件超过 2MB")
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile(field)
	if err != nil {
		return nil, "", fmt.Errorf("缺少文件字段 %s", field)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return nil, "", fmt.Errorf("读取上传文件失败")
	}
	if len(data) == 0 || int64(len(data)) > maxSize {
		return nil, "", fmt.Errorf("文件大小必须在 1 字节到 2MB 之间")
	}
	return data, header.Header.Get("Content-Type"), nil
}
