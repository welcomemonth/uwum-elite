package service

import (
	"context"
	"strings"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertEventStudentInstitution 将归属领域模型 DO 转换为接口返回的 DTO。
func convertEventStudentInstitution(a *institutionbiz.EventStudentInstitution) *institutionv1.EventStudentInstitution {
	if a == nil {
		return nil
	}
	return &institutionv1.EventStudentInstitution{
		Id:               a.ID.String(),
		EventId:          a.EventID.String(),
		PlayerId:         a.PlayerID.String(),
		InstitutionId:    a.InstitutionID.String(),
		Source:           a.Source,
		ClaimId:          derefUUIDString(a.ClaimID),
		Status:           a.Status,
		CreatedByUserId:  derefUUIDString(a.CreatedByUserID),
		CreatedByAdminId: derefUUIDString(a.CreatedByAdminID),
		RevokedAt:        conv.TimestampOrNil(a.RevokedAt),
		RevokeReason:     conv.DerefString(a.RevokeReason),
		CreatedAt:        timestamppb.New(a.CreatedAt),
		UpdatedAt:        timestamppb.New(a.UpdatedAt),
	}
}

func parseAttributionID(id string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(id, institutionbiz.ErrInvalidAttributionID)
}

// InstitutionAttributionService 是赛事×选手机构归属（机构端与后台）的传输层适配器。
type InstitutionAttributionService struct {
	adminv1.UnimplementedInstitutionAttributionServiceServer

	uc       *institutionbiz.AttributionUsecase
	accounts *institutionbiz.InstitutionAccountUsecase
}

// NewInstitutionAttributionService 构造机构归属服务。
func NewInstitutionAttributionService(
	uc *institutionbiz.AttributionUsecase,
	accounts *institutionbiz.InstitutionAccountUsecase,
) *InstitutionAttributionService {
	return &InstitutionAttributionService{uc: uc, accounts: accounts}
}

// ListMyInstitutionAttributions 机构端查询本机构归属列表（强制按 token 机构隔离）。
func (s *InstitutionAttributionService) ListMyInstitutionAttributions(ctx context.Context, req *institutionv1.ListEventStudentInstitutionsRequest) (*institutionv1.EventStudentInstitutionSet, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.accounts.Current(ctx, ia.AccountID, ia.InstitutionID); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("event_id", filtering.TypeString),
		filtering.DeclareIdent("player_id", filtering.TypeString),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("source", filtering.TypeString),
		filtering.DeclareIdent("claim_id", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("created_by_user_id", filtering.TypeString),
		filtering.DeclareIdent("created_by_admin_id", filtering.TypeString),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("updated_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, err
	}
	clauses := make([]string, 0, 2)
	if f := strings.TrimSpace(req.Filter); f != "" {
		clauses = append(clauses, "("+f+")")
	}
	clauses = append(clauses, `institution_id = "`+ia.InstitutionID.String()+`"`)
	filter, err := filtering.ParseFilterString(strings.Join(clauses, " AND "), declarations)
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
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	list, err := s.uc.ListAttributions(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(pageSize)+1),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	hasMore := len(list) > int(pageSize)
	if hasMore {
		list = list[:pageSize]
	}
	set := &institutionv1.EventStudentInstitutionSet{
		Attributions: make([]*institutionv1.EventStudentInstitution, 0, len(list)),
	}
	for _, a := range list {
		set.Attributions = append(set.Attributions, convertEventStudentInstitution(a))
	}
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetMyInstitutionAttribution 机构端查询本机构归属详情；跨机构统一返回 NotFound。
func (s *InstitutionAttributionService) GetMyInstitutionAttribution(ctx context.Context, req *institutionv1.GetEventStudentInstitutionRequest) (*institutionv1.EventStudentInstitution, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.accounts.Current(ctx, ia.AccountID, ia.InstitutionID); err != nil {
		return nil, err
	}
	id, err := parseAttributionID(req.Id)
	if err != nil {
		return nil, err
	}
	a, err := s.uc.GetAttribution(ctx, id)
	if err != nil {
		return nil, err
	}
	if a.InstitutionID != ia.InstitutionID {
		return nil, institutionbiz.ErrAttributionNotFound
	}
	return convertEventStudentInstitution(a), nil
}

// ListEventStudentInstitutions 查询归属列表，支持 AIP 过滤、排序、分页。
func (s *InstitutionAttributionService) ListEventStudentInstitutions(ctx context.Context, req *institutionv1.ListEventStudentInstitutionsRequest) (*institutionv1.EventStudentInstitutionSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("event_id", filtering.TypeString),
		filtering.DeclareIdent("player_id", filtering.TypeString),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("source", filtering.TypeString),
		filtering.DeclareIdent("claim_id", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("created_by_user_id", filtering.TypeString),
		filtering.DeclareIdent("created_by_admin_id", filtering.TypeString),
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
	list, err := s.uc.ListAttributions(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &institutionv1.EventStudentInstitutionSet{
		Attributions: make([]*institutionv1.EventStudentInstitution, 0, len(list)),
	}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, a := range list {
		set.Attributions = append(set.Attributions, convertEventStudentInstitution(a))
	}
	return set, nil
}

// GetEventStudentInstitution 按归属 ID 查询。
func (s *InstitutionAttributionService) GetEventStudentInstitution(ctx context.Context, req *institutionv1.GetEventStudentInstitutionRequest) (*institutionv1.EventStudentInstitution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseAttributionID(req.Id)
	if err != nil {
		return nil, err
	}
	a, err := s.uc.GetAttribution(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertEventStudentInstitution(a), nil
}

// GetActiveEventStudentInstitution 按 event+player 查询当前 active 归属。
func (s *InstitutionAttributionService) GetActiveEventStudentInstitution(ctx context.Context, req *institutionv1.GetActiveEventStudentInstitutionRequest) (*institutionv1.EventStudentInstitution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	playerID, err := parsePlayerID(req.PlayerId)
	if err != nil {
		return nil, err
	}
	a, err := s.uc.GetActiveAttribution(ctx, eventID, playerID)
	if err != nil {
		return nil, err
	}
	return convertEventStudentInstitution(a), nil
}

// AssignEventStudentInstitution 后台指定归属（source=admin）并写审计日志。
func (s *InstitutionAttributionService) AssignEventStudentInstitution(ctx context.Context, req *institutionv1.AssignEventStudentInstitutionRequest) (*institutionv1.EventStudentInstitution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	playerID, err := parsePlayerID(req.PlayerId)
	if err != nil {
		return nil, err
	}
	institutionID, err := parseInstitutionID(req.InstitutionId)
	if err != nil {
		return nil, err
	}
	created, err := s.uc.Assign(ctx, eventID, playerID, institutionID, auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertEventStudentInstitution(created), nil
}

// RevokeEventStudentInstitution 撤销归属并写审计日志。
func (s *InstitutionAttributionService) RevokeEventStudentInstitution(ctx context.Context, req *institutionv1.RevokeEventStudentInstitutionRequest) (*institutionv1.EventStudentInstitution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseAttributionID(req.Id)
	if err != nil {
		return nil, err
	}
	revoked, err := s.uc.Revoke(ctx, id, req.Reason)
	if err != nil {
		return nil, err
	}
	return convertEventStudentInstitution(revoked), nil
}

// ChangeEventStudentInstitution 原子换机构（先撤销旧归属再新建）并写审计日志。
func (s *InstitutionAttributionService) ChangeEventStudentInstitution(ctx context.Context, req *institutionv1.ChangeEventStudentInstitutionRequest) (*institutionv1.EventStudentInstitution, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	playerID, err := parsePlayerID(req.PlayerId)
	if err != nil {
		return nil, err
	}
	institutionID, err := parseInstitutionID(req.InstitutionId)
	if err != nil {
		return nil, err
	}
	changed, err := s.uc.ChangeInstitution(ctx, eventID, playerID, institutionID, req.Reason, auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertEventStudentInstitution(changed), nil
}
