package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	v1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	adminbiz "github.com/welcomemonth/uwum-elite/internal/biz/admin"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"go.einride.tech/aip/fieldmask"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func convertAdmin(m *adminbiz.Admin) *v1.Admin {
	if m == nil {
		return nil
	}
	return &v1.Admin{
		Id:          m.ID.String(),
		Username:    m.Username,
		Name:        m.Name,
		Role:        m.Role,
		Status:      m.Status,
		LastLoginAt: conv.TimestampOrNil(m.LastLoginAt),
		CreatedAt:   timestamppb.New(m.CreatedAt),
		UpdatedAt:   timestamppb.New(m.UpdatedAt),
	}
}

func parseAdminID(id string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(id, adminbiz.ErrInvalidAdminID)
}

// adminTokenTTL 是后台管理员 JWT 有效期（与 API 文档默认 2 小时一致）。
const adminTokenTTL = 2 * time.Hour

// AdminService 是后台管理员账号服务的传输层适配器。
type AdminService struct {
	v1.UnimplementedAdminServiceServer

	uc *adminbiz.AdminUsecase
}

// NewAdminService 构造管理员服务。
func NewAdminService(uc *adminbiz.AdminUsecase) *AdminService {
	return &AdminService{uc: uc}
}

// Current 返回当前登录管理员（super_admin / admin / cs 均可）。
func (s *AdminService) Current(ctx context.Context, req *emptypb.Empty) (*v1.Admin, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	a, ok := auth.FromContext(ctx)
	if !ok {
		return nil, auth.ErrUnauthenticated
	}
	admin, err := s.uc.GetAdmin(ctx, a.UserID)
	if err != nil {
		return nil, err
	}
	return convertAdmin(admin), nil
}

// Login 账号密码登录并写入 cookie（含失败锁定与来源 IP 辅助限制）。
func (s *AdminService) Login(ctx context.Context, req *v1.LoginRequest) (*v1.Admin, error) {
	admin, err := s.uc.LoginByUsernameWithIP(ctx, req.Username, req.Password, clientIPFromContext(ctx))
	if err != nil {
		return nil, err
	}
	if err := auth.SetCookie(ctx, admin.ID, admin.Role, time.Now().Add(adminTokenTTL)); err != nil {
		return nil, err
	}
	return convertAdmin(admin), nil
}

// Logout 退出登录并吊销当前 token。
func (s *AdminService) Logout(ctx context.Context, req *emptypb.Empty) (*emptypb.Empty, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	a, ok := auth.FromContext(ctx)
	if !ok {
		return nil, auth.ErrUnauthenticated
	}
	if err := s.uc.Logout(ctx, a.UserID); err != nil {
		return nil, err
	}
	if err := auth.DeleteCookie(ctx); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// CreateAdmin 创建管理员账号（仅 super_admin）。
func (s *AdminService) CreateAdmin(ctx context.Context, req *v1.CreateAdminRequest) (*v1.Admin, error) {
	if err := auth.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if req.Admin == nil {
		return nil, adminbiz.ErrInvalidAdminParameter
	}
	admin, err := s.uc.CreateAdmin(ctx, &adminbiz.Admin{
		Username: req.Admin.Username,
		Name:     req.Admin.Name,
		Role:     req.Admin.Role,
		Password: req.Admin.Password,
	})
	if err != nil {
		return nil, err
	}
	return convertAdmin(admin), nil
}

// UpdateAdmin 更新管理员账号（仅 super_admin）。
func (s *AdminService) UpdateAdmin(ctx context.Context, req *v1.UpdateAdminRequest) (*v1.Admin, error) {
	if err := auth.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	if req.Admin == nil {
		return nil, adminbiz.ErrInvalidAdminParameter
	}
	id, err := parseAdminID(req.Admin.Id)
	if err != nil {
		return nil, err
	}
	existing, err := s.uc.GetAdmin(ctx, id)
	if err != nil {
		return nil, err
	}
	merged := convertAdmin(existing)
	if req.UpdateMask != nil && len(req.UpdateMask.Paths) > 0 {
		fieldmask.Update(req.UpdateMask, merged, req.Admin)
	} else {
		merged = req.Admin
	}
	merged.Id = id.String()
	updated, err := s.uc.UpdateAdmin(ctx, &adminbiz.Admin{
		ID:       id,
		Username: merged.Username,
		Name:     merged.Name,
		Role:     merged.Role,
		Password: merged.Password,
		Status:   merged.Status,
	})
	if err != nil {
		return nil, err
	}
	return convertAdmin(updated), nil
}

// DeleteAdmin 停用管理员账号（仅 super_admin）。
func (s *AdminService) DeleteAdmin(ctx context.Context, req *v1.DeleteAdminRequest) (*emptypb.Empty, error) {
	if err := auth.RequireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseAdminID(req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteAdmin(ctx, id); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// GetAdmin 查询管理员详情。
func (s *AdminService) GetAdmin(ctx context.Context, req *v1.GetAdminRequest) (*v1.Admin, error) {
	if err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseAdminID(req.Id)
	if err != nil {
		return nil, err
	}
	admin, err := s.uc.GetAdmin(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertAdmin(admin), nil
}

// ListAdmins 查询管理员列表。
func (s *AdminService) ListAdmins(ctx context.Context, req *v1.ListAdminsRequest) (*v1.AdminSet, error) {
	if err := requireSuperAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("username", filtering.TypeString),
		filtering.DeclareIdent("name", filtering.TypeString),
		filtering.DeclareIdent("role", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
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
	admins, err := s.uc.ListAdmins(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &v1.AdminSet{Admins: make([]*v1.Admin, 0, len(admins))}
	if len(admins) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, admin := range admins {
		set.Admins = append(set.Admins, convertAdmin(admin))
	}
	return set, nil
}
