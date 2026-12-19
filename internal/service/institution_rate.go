package service

import (
	"context"

	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertInstitutionEventRate 将赛事专属返点比例 DO 转换为接口 DTO。
func convertInstitutionEventRate(r *institutionbiz.InstitutionEventRate) *institutionv1.InstitutionEventRate {
	if r == nil {
		return nil
	}
	createdBy := ""
	if r.CreatedByAdminID != nil {
		createdBy = r.CreatedByAdminID.String()
	}
	return &institutionv1.InstitutionEventRate{
		Id:               r.ID.String(),
		EventId:          r.EventID.String(),
		InstitutionId:    r.InstitutionID.String(),
		CommissionRate:   int32(r.CommissionRate),
		CreatedByAdminId: createdBy,
		CreatedAt:        timestamppb.New(r.CreatedAt),
		UpdatedAt:        timestamppb.New(r.UpdatedAt),
	}
}

// InstitutionRateService 是赛事专属返点比例后台管理的传输层适配器。
type InstitutionRateService struct {
	adminv1.UnimplementedInstitutionRateServiceServer

	uc *institutionbiz.InstitutionRateUsecase
}

// NewInstitutionRateService 构造赛事专属返点比例后台服务。
func NewInstitutionRateService(uc *institutionbiz.InstitutionRateUsecase) *InstitutionRateService {
	return &InstitutionRateService{uc: uc}
}

// GetInstitutionEventRate 查询单个赛事×机构的专属比例。
func (s *InstitutionRateService) GetInstitutionEventRate(ctx context.Context, req *institutionv1.GetInstitutionEventRateRequest) (*institutionv1.InstitutionEventRate, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	institutionID, err := parseInstitutionID(req.InstitutionId)
	if err != nil {
		return nil, err
	}
	rate, err := s.uc.GetRate(ctx, eventID, institutionID)
	if err != nil {
		return nil, err
	}
	return convertInstitutionEventRate(rate), nil
}

// ListInstitutionEventRatesByEvent 查询某赛事下的全部机构专属比例。
func (s *InstitutionRateService) ListInstitutionEventRatesByEvent(ctx context.Context, req *institutionv1.ListInstitutionEventRatesByEventRequest) (*institutionv1.InstitutionEventRateSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	rates, err := s.uc.ListRatesByEvent(ctx, eventID)
	if err != nil {
		return nil, err
	}
	return buildInstitutionEventRateSet(rates), nil
}

// ListInstitutionEventRatesByInstitution 查询某机构下的全部赛事专属比例。
func (s *InstitutionRateService) ListInstitutionEventRatesByInstitution(ctx context.Context, req *institutionv1.ListInstitutionEventRatesByInstitutionRequest) (*institutionv1.InstitutionEventRateSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	institutionID, err := parseInstitutionID(req.InstitutionId)
	if err != nil {
		return nil, err
	}
	rates, err := s.uc.ListRatesByInstitution(ctx, institutionID)
	if err != nil {
		return nil, err
	}
	return buildInstitutionEventRateSet(rates), nil
}

// SetInstitutionEventRate 按赛事×机构设置（upsert）专属返点比例并写审计日志。
func (s *InstitutionRateService) SetInstitutionEventRate(ctx context.Context, req *institutionv1.SetInstitutionEventRateRequest) (*institutionv1.InstitutionEventRate, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	institutionID, err := parseInstitutionID(req.InstitutionId)
	if err != nil {
		return nil, err
	}
	rate, err := s.uc.SetRate(ctx, eventID, institutionID, int(req.CommissionRate))
	if err != nil {
		return nil, err
	}
	return convertInstitutionEventRate(rate), nil
}

// DeleteInstitutionEventRate 删除赛事×机构的专属比例并写审计日志。
func (s *InstitutionRateService) DeleteInstitutionEventRate(ctx context.Context, req *institutionv1.DeleteInstitutionEventRateRequest) (*emptypb.Empty, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	institutionID, err := parseInstitutionID(req.InstitutionId)
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteRate(ctx, eventID, institutionID); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// buildInstitutionEventRateSet 将 DO 列表转换为接口集合 DTO。
func buildInstitutionEventRateSet(rates []*institutionbiz.InstitutionEventRate) *institutionv1.InstitutionEventRateSet {
	set := &institutionv1.InstitutionEventRateSet{Rates: make([]*institutionv1.InstitutionEventRate, 0, len(rates))}
	for _, r := range rates {
		set.Rates = append(set.Rates, convertInstitutionEventRate(r))
	}
	return set
}
