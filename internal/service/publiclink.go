package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	publiclinkv1 "github.com/welcomemonth/uwum-elite/api/publiclink/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertPublicLink 将公共链接领域模型 DO 转换为接口返回的 DTO。
func convertPublicLink(l *linkbiz.PublicLink) *publiclinkv1.PublicLink {
	out := &publiclinkv1.PublicLink{
		Id:         l.ID.String(),
		Token:      l.Token,
		Kind:       l.Kind,
		AuthPolicy: l.AuthPolicy,
		Status:     l.Status,
		StartAt:    publicLinkTimestampOrNil(l.StartAt),
		EndAt:      publicLinkTimestampOrNil(l.EndAt),
		CreatedAt:  timestamppb.New(l.CreatedAt),
		UpdatedAt:  timestamppb.New(l.UpdatedAt),
	}
	if l.Title != nil {
		out.Title = *l.Title
	}
	if l.ShareDesc != nil {
		out.ShareDesc = *l.ShareDesc
	}
	if l.ShareImage != nil {
		out.ShareImage = *l.ShareImage
	}
	if l.Config != nil {
		out.Config = *l.Config
	}
	if l.CreatedByAdminID != nil {
		out.CreatedByAdminId = l.CreatedByAdminID.String()
	}
	return out
}

// publicLinkTimestampOrNil 把可空时间转换为 proto Timestamp。
func publicLinkTimestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// publicLinkTimeOrNil 把 proto Timestamp 转换为可空时间。
func publicLinkTimeOrNil(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	v := t.AsTime()
	return &v
}

// parsePublicLinkID 将接口链接 ID 解析为 UUID，非法时返回领域错误。
func parsePublicLinkID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, linkbiz.ErrInvalidPublicLinkID
	}
	return parsed, nil
}

// PublicLinkService 是后台公共链接管理服务的传输层适配器。
type PublicLinkService struct {
	adminv1.UnimplementedPublicLinkServiceServer

	uc *linkbiz.PublicLinkUsecase
}

// NewPublicLinkService 构造公共链接后台服务。
func NewPublicLinkService(uc *linkbiz.PublicLinkUsecase) *PublicLinkService {
	return &PublicLinkService{uc: uc}
}

// ListPublicLinks 实现公共链接列表查询，支持 AIP 过滤、排序、分页。
func (s *PublicLinkService) ListPublicLinks(ctx context.Context, req *publiclinkv1.ListPublicLinksRequest) (*publiclinkv1.PublicLinkSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("token", filtering.TypeString),
		filtering.DeclareIdent("kind", filtering.TypeString),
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
	list, err := s.uc.ListPublicLinks(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &publiclinkv1.PublicLinkSet{PublicLinks: make([]*publiclinkv1.PublicLink, 0, len(list))}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, l := range list {
		set.PublicLinks = append(set.PublicLinks, convertPublicLink(l))
	}
	return set, nil
}

// GetPublicLink 实现公共链接详情查询。
func (s *PublicLinkService) GetPublicLink(ctx context.Context, req *publiclinkv1.GetPublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	l, err := s.uc.GetPublicLink(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(l), nil
}

// ResolvePublicLink 按 token 解析可用链接。
func (s *PublicLinkService) ResolvePublicLink(ctx context.Context, req *publiclinkv1.ResolvePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	l, err := s.uc.ResolvePublicLink(ctx, req.Token)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(l), nil
}

// CreatePublicLink 实现公共链接创建。
func (s *PublicLinkService) CreatePublicLink(ctx context.Context, req *publiclinkv1.CreatePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	var adminID *uuid.UUID
	if a, ok := auth.FromContext(ctx); ok {
		id := a.UserID
		adminID = &id
	}
	created, err := s.uc.CreatePublicLink(ctx, &linkbiz.PublicLink{
		Kind:             req.Kind,
		Title:            stringPtrOrNil(req.Title),
		AuthPolicy:       req.AuthPolicy,
		StartAt:          publicLinkTimeOrNil(req.StartAt),
		EndAt:            publicLinkTimeOrNil(req.EndAt),
		ShareDesc:        stringPtrOrNil(req.ShareDesc),
		ShareImage:       stringPtrOrNil(req.ShareImage),
		Config:           stringPtrOrNil(req.Config),
		CreatedByAdminID: adminID,
	})
	if err != nil {
		return nil, err
	}
	return convertPublicLink(created), nil
}

// UpdatePublicLink 实现公共链接更新。
func (s *PublicLinkService) UpdatePublicLink(ctx context.Context, req *publiclinkv1.UpdatePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdatePublicLink(ctx, &linkbiz.PublicLink{
		ID:         id,
		Title:      stringPtrOrNil(req.Title),
		StartAt:    publicLinkTimeOrNil(req.StartAt),
		EndAt:      publicLinkTimeOrNil(req.EndAt),
		ShareDesc:  stringPtrOrNil(req.ShareDesc),
		ShareImage: stringPtrOrNil(req.ShareImage),
		Config:     stringPtrOrNil(req.Config),
	})
	if err != nil {
		return nil, err
	}
	return convertPublicLink(updated), nil
}

// DisablePublicLink 实现停用公共链接。
func (s *PublicLinkService) DisablePublicLink(ctx context.Context, req *publiclinkv1.DisablePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.DisablePublicLink(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(updated), nil
}

// EnablePublicLink 实现启用公共链接。
func (s *PublicLinkService) EnablePublicLink(ctx context.Context, req *publiclinkv1.EnablePublicLinkRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.EnablePublicLink(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(updated), nil
}

// RegeneratePublicLinkToken 实现重新生成 token。
func (s *PublicLinkService) RegeneratePublicLinkToken(ctx context.Context, req *publiclinkv1.RegeneratePublicLinkTokenRequest) (*publiclinkv1.PublicLink, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePublicLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.RegenerateToken(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPublicLink(updated), nil
}
