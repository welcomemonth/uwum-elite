package service

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"go.einride.tech/aip/fieldmask"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// 机构后台管理审计动作。
const (
	actionInstitutionCreate = "admin.institution.create"
	actionInstitutionUpdate = "admin.institution.update"
	actionInstitutionStatus = "admin.institution.status"
)

// convertInstitution 将机构领域模型 DO 转换为接口返回的 DTO。
func convertInstitution(in *institutionbiz.Institution) *institutionv1.Institution {
	if in == nil {
		return nil
	}
	return &institutionv1.Institution{
		Id:             in.ID.String(),
		Name:           in.Name,
		ShortName:      conv.DerefString(in.ShortName),
		ContactName:    conv.DerefString(in.ContactName),
		ContactPhone:   conv.DerefString(in.ContactPhone),
		ReferralCode:   conv.DerefString(in.ReferralCode),
		CommissionRate: int32(in.CommissionRate),
		Status:         in.Status,
		CreatedAt:      timestamppb.New(in.CreatedAt),
		UpdatedAt:      timestamppb.New(in.UpdatedAt),
	}
}

// convertInstitutionDO 将请求 DTO 解析为机构领域模型；status/时间戳为只读字段不映射。
func convertInstitutionDO(m *institutionv1.Institution) *institutionbiz.Institution {
	if m == nil {
		return &institutionbiz.Institution{}
	}
	return &institutionbiz.Institution{
		Name:           m.Name,
		ShortName:      conv.StringPtrOrNil(m.ShortName),
		ContactName:    conv.StringPtrOrNil(m.ContactName),
		ContactPhone:   conv.StringPtrOrNil(m.ContactPhone),
		ReferralCode:   conv.StringPtrOrNil(m.ReferralCode),
		CommissionRate: int(m.CommissionRate),
	}
}

// parseInstitutionID 将接口 ID 解析为 UUID，非法时返回领域错误。
func parseInstitutionID(id string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(id, institutionbiz.ErrInvalidInstitutionID)
}

// institutionSnapshot 是写入 admin_logs.detail 的机构变更快照。
type institutionSnapshot struct {
	ID             string  `json:"id"`
	Name           string  `json:"name"`
	ShortName      *string `json:"short_name"`
	ContactName    *string `json:"contact_name"`
	ContactPhone   *string `json:"contact_phone"`
	ReferralCode   *string `json:"referral_code"`
	CommissionRate int     `json:"commission_rate"`
	Status         string  `json:"status"`
}

func snapshotInstitution(in *institutionbiz.Institution) *institutionSnapshot {
	if in == nil {
		return nil
	}
	return &institutionSnapshot{
		ID:             in.ID.String(),
		Name:           in.Name,
		ShortName:      in.ShortName,
		ContactName:    in.ContactName,
		ContactPhone:   in.ContactPhone,
		ReferralCode:   in.ReferralCode,
		CommissionRate: in.CommissionRate,
		Status:         in.Status,
	}
}

// InstitutionService 是机构后台管理的传输层适配器。
type InstitutionService struct {
	adminv1.UnimplementedInstitutionServiceServer

	uc     *institutionbiz.InstitutionUsecase
	audit  *systembiz.AuditUsecase
	logger *slog.Logger
}

// NewInstitutionService 构造机构后台管理服务。
func NewInstitutionService(uc *institutionbiz.InstitutionUsecase, audit *systembiz.AuditUsecase, logger *slog.Logger) *InstitutionService {
	return &InstitutionService{uc: uc, audit: audit, logger: logger}
}

// recordAudit 写入机构操作日志；审计失败只记录告警，不影响主流程。
func (s *InstitutionService) recordAudit(ctx context.Context, action, targetID string, before, after *institutionbiz.Institution) {
	if s.audit == nil {
		return
	}
	logger := s.logger
	if logger == nil {
		logger = slog.Default()
	}
	detailBytes, err := json.Marshal(struct {
		Before *institutionSnapshot `json:"before"`
		After  *institutionSnapshot `json:"after"`
	}{
		Before: snapshotInstitution(before),
		After:  snapshotInstitution(after),
	})
	if err != nil {
		logger.Warn("序列化机构操作日志详情失败", "action", action, "target_id", targetID, "err", err)
		return
	}
	detail := string(detailBytes)
	targetType := "institution"
	if _, err := s.audit.Record(ctx, &systembiz.AdminLog{
		AdminID:    auth.AdminID(ctx),
		Action:     action,
		TargetType: &targetType,
		TargetID:   &targetID,
		Detail:     &detail,
	}); err != nil {
		logger.Warn("写入机构操作日志失败", "action", action, "target_id", targetID, "err", err)
	}
}

// ListInstitutions 查询机构列表，支持 AIP 过滤、排序、分页。
func (s *InstitutionService) ListInstitutions(ctx context.Context, req *institutionv1.ListInstitutionsRequest) (*institutionv1.InstitutionSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("name", filtering.TypeString),
		filtering.DeclareIdent("short_name", filtering.TypeString),
		filtering.DeclareIdent("contact_name", filtering.TypeString),
		filtering.DeclareIdent("contact_phone", filtering.TypeString),
		filtering.DeclareIdent("referral_code", filtering.TypeString),
		filtering.DeclareIdent("commission_rate", filtering.TypeInt),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("updated_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, err
	}
	filter, err := filtering.ParseFilter(req, declarations)
	if err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	orderBy, err := ordering.ParseOrderBy(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	list, err := s.uc.ListInstitutions(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &institutionv1.InstitutionSet{Institutions: make([]*institutionv1.Institution, 0, len(list))}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, in := range list {
		set.Institutions = append(set.Institutions, convertInstitution(in))
	}
	return set, nil
}

// GetInstitution 查询机构详情。
func (s *InstitutionService) GetInstitution(ctx context.Context, req *institutionv1.GetInstitutionRequest) (*institutionv1.Institution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionID(req.Id)
	if err != nil {
		return nil, err
	}
	in, err := s.uc.GetInstitution(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertInstitution(in), nil
}

// GetInstitutionByReferralCode 按推荐码查询机构（不限制状态）。
func (s *InstitutionService) GetInstitutionByReferralCode(ctx context.Context, req *institutionv1.GetInstitutionByReferralCodeRequest) (*institutionv1.Institution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	in, err := s.uc.GetByReferralCode(ctx, req.ReferralCode)
	if err != nil {
		return nil, err
	}
	return convertInstitution(in), nil
}

// CreateInstitution 创建机构（初始状态 pending）并写审计日志。
func (s *InstitutionService) CreateInstitution(ctx context.Context, req *institutionv1.CreateInstitutionRequest) (*institutionv1.Institution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	rate := institutionbiz.DefaultCommissionRate
	if req.CommissionRate != nil {
		rate = int(*req.CommissionRate)
	}
	created, err := s.uc.CreateInstitution(ctx, &institutionbiz.Institution{
		Name:           req.Name,
		ShortName:      conv.StringPtrOrNil(req.ShortName),
		ContactName:    conv.StringPtrOrNil(req.ContactName),
		ContactPhone:   conv.StringPtrOrNil(req.ContactPhone),
		ReferralCode:   conv.StringPtrOrNil(req.ReferralCode),
		CommissionRate: rate,
	})
	if err != nil {
		return nil, err
	}
	s.recordAudit(ctx, actionInstitutionCreate, created.ID.String(), nil, created)
	return convertInstitution(created), nil
}

// UpdateInstitution 编辑机构基础信息（支持 fieldmask 局部更新）并写审计日志。
func (s *InstitutionService) UpdateInstitution(ctx context.Context, req *institutionv1.UpdateInstitutionRequest) (*institutionv1.Institution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionID(req.Id)
	if err != nil {
		return nil, err
	}
	existing, err := s.uc.GetInstitution(ctx, id)
	if err != nil {
		return nil, err
	}
	merged := convertInstitution(existing)
	if req.Institution != nil {
		if req.UpdateMask != nil && len(req.UpdateMask.Paths) > 0 {
			fieldmask.Update(req.UpdateMask, merged, req.Institution)
		} else {
			merged = req.Institution
		}
	}
	// 路径中的 ID 为准，防止 body 覆盖
	merged.Id = id.String()
	do := convertInstitutionDO(merged)
	do.ID = id
	updated, err := s.uc.UpdateInstitution(ctx, do)
	if err != nil {
		return nil, err
	}
	s.recordAudit(ctx, actionInstitutionUpdate, id.String(), existing, updated)
	return convertInstitution(updated), nil
}

// UpdateInstitutionStatus 审核通过/停用/重新启用机构并写审计日志。
func (s *InstitutionService) UpdateInstitutionStatus(ctx context.Context, req *institutionv1.UpdateInstitutionStatusRequest) (*institutionv1.Institution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionID(req.Id)
	if err != nil {
		return nil, err
	}
	existing, err := s.uc.GetInstitution(ctx, id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateInstitutionStatus(ctx, id, strings.TrimSpace(req.Status))
	if err != nil {
		return nil, err
	}
	s.recordAudit(ctx, actionInstitutionStatus, id.String(), existing, updated)
	return convertInstitution(updated), nil
}
