package service

import (
	"context"
	"github.com/welcomemonth/uwum-elite/pkg/conv"

	"github.com/google/uuid"
	addonv1 "github.com/welcomemonth/uwum-elite/api/addon/v1"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	addonbiz "github.com/welcomemonth/uwum-elite/internal/biz/addon"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertAddOnService 将增值服务领域模型 DO 转换为接口返回的 DTO。
func convertAddOnService(s *addonbiz.AddOnService) *addonv1.AddOnService {
	return &addonv1.AddOnService{
		Id:        s.ID.String(),
		Name:      s.Name,
		Price:     s.Price,
		Summary:   s.Summary,
		Detail:    s.Detail,
		Enabled:   s.Enabled,
		CreatedAt: timestamppb.New(s.CreatedAt),
		UpdatedAt: timestamppb.New(s.UpdatedAt),
	}
}

// parseAddOnServiceID 将接口 ID 解析为 UUID，非法时返回领域错误。
func parseAddOnServiceID(id string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(id, addonbiz.ErrInvalidAddOnServiceID)
}

// AddOnServiceService 是后台增值服务目录管理服务的传输层适配器。
type AddOnServiceService struct {
	adminv1.UnimplementedAddOnServiceServiceServer

	uc *addonbiz.AddOnServiceUsecase
}

// NewAddOnServiceService 构造增值服务后台服务。
func NewAddOnServiceService(uc *addonbiz.AddOnServiceUsecase) *AddOnServiceService {
	return &AddOnServiceService{uc: uc}
}

// ListAddOnServices 实现增值服务列表查询，支持 AIP 过滤、排序、分页。
func (s *AddOnServiceService) ListAddOnServices(ctx context.Context, req *addonv1.ListAddOnServicesRequest) (*addonv1.AddOnServiceSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("name", filtering.TypeString),
		filtering.DeclareIdent("enabled", filtering.TypeBool),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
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
	list, err := s.uc.ListAddOnServices(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &addonv1.AddOnServiceSet{
		AddOnServices: make([]*addonv1.AddOnService, 0, len(list)),
	}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, item := range list {
		set.AddOnServices = append(set.AddOnServices, convertAddOnService(item))
	}
	return set, nil
}

// GetAddOnService 实现增值服务详情查询。
func (s *AddOnServiceService) GetAddOnService(ctx context.Context, req *addonv1.GetAddOnServiceRequest) (*addonv1.AddOnService, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	id, err := parseAddOnServiceID(req.Id)
	if err != nil {
		return nil, err
	}
	item, err := s.uc.GetAddOnService(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertAddOnService(item), nil
}

// CreateAddOnService 实现增值服务创建，enabled 缺省为 true。
func (s *AddOnServiceService) CreateAddOnService(ctx context.Context, req *addonv1.CreateAddOnServiceRequest) (*addonv1.AddOnService, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	created, err := s.uc.CreateAddOnService(ctx, &addonbiz.AddOnService{
		Name:    req.Name,
		Price:   req.Price,
		Summary: req.Summary,
		Detail:  req.Detail,
		Enabled: enabled,
	})
	if err != nil {
		return nil, err
	}
	return convertAddOnService(created), nil
}

// UpdateAddOnService 实现增值服务更新，enabled 缺省保持原值。
func (s *AddOnServiceService) UpdateAddOnService(ctx context.Context, req *addonv1.UpdateAddOnServiceRequest) (*addonv1.AddOnService, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseAddOnServiceID(req.Id)
	if err != nil {
		return nil, err
	}
	existing, err := s.uc.GetAddOnService(ctx, id)
	if err != nil {
		return nil, err
	}
	enabled := existing.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	updated, err := s.uc.UpdateAddOnService(ctx, &addonbiz.AddOnService{
		ID:      id,
		Name:    req.Name,
		Price:   req.Price,
		Summary: req.Summary,
		Detail:  req.Detail,
		Enabled: enabled,
	})
	if err != nil {
		return nil, err
	}
	return convertAddOnService(updated), nil
}

// DeleteAddOnService 实现增值服务删除。
func (s *AddOnServiceService) DeleteAddOnService(ctx context.Context, req *addonv1.DeleteAddOnServiceRequest) (*emptypb.Empty, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseAddOnServiceID(req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteAddOnService(ctx, id); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}
