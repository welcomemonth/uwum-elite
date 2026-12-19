package service

import (
	"context"
	"time"

	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	seasonv1 "github.com/welcomemonth/uwum-elite/api/season/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	"github.com/welcomemonth/uwum-elite/pkg/auth"

	"github.com/google/uuid"
	"go.einride.tech/aip/fieldmask"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertSeason 将领域模型 DO 转换为接口返回的 DTO。
func convertSeason(s *seasonbiz.Season) *seasonv1.Season {
	return &seasonv1.Season{
		Id:         s.ID.String(),
		Name:       s.Name,
		StartDate:  seasonTimestampOrNil(s.StartDate),
		EndDate:    seasonTimestampOrNil(s.EndDate),
		Status:     string(s.Status),
		GroupRules: s.GroupRules,
		ArchivedAt: seasonTimestampOrNil(s.ArchivedAt),
		CreatedAt:  timestamppb.New(s.CreatedAt),
		UpdatedAt:  timestamppb.New(s.UpdatedAt),
	}
}

// seasonTimestampOrNil 把可空时间转换为 proto Timestamp，nil 保持 nil。
func seasonTimestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// seasonTimeOrNil 把 proto Timestamp 转换为可空时间，nil 保持 nil。
func seasonTimeOrNil(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	v := t.AsTime()
	return &v
}

// convertSeasonDO 将请求 DTO 解析为领域模型。
// group_rules 与 status 为只读/服务端维护字段，不接受客户端传入：
// status 由 biz 的状态机设置，group_rules 在更新时由 biz 从当前记录继承。
func convertSeasonDO(m *seasonv1.Season) *seasonbiz.Season {
	if m == nil {
		return &seasonbiz.Season{}
	}
	return &seasonbiz.Season{
		Name:      m.Name,
		StartDate: seasonTimeOrNil(m.StartDate),
		EndDate:   seasonTimeOrNil(m.EndDate),
	}
}

// parseSeasonID 将接口 ID 解析为 UUID，非法时返回领域错误。
func parseSeasonID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, seasonbiz.ErrInvalidSeasonID
	}
	return parsed, nil
}

// requireAdmin 校验当前请求携带的管理员身份且具备管理员权限。
// 与 admin.go 中的鉴权逻辑一致，后续可以抽成公共 helper。
func requireAdmin(ctx context.Context) error {
	a, ok := auth.FromContext(ctx)
	if !ok {
		return auth.ErrUnauthenticated
	}
	if !a.HasAdminAccess() {
		return auth.ErrPermissionDenied
	}
	return nil
}

// SeasonService 是后台赛季管理服务的传输层适配器。
type SeasonService struct {
	adminv1.UnimplementedSeasonServiceServer

	uc *seasonbiz.SeasonUsecase
}

// NewSeasonService 构造赛季后台服务。
func NewSeasonService(uc *seasonbiz.SeasonUsecase) *SeasonService {
	return &SeasonService{uc: uc}
}

// ListSeasons 实现赛季列表查询，支持 AIP 过滤、排序、分页。
func (s *SeasonService) ListSeasons(ctx context.Context, req *seasonv1.ListSeasonsRequest) (*seasonv1.SeasonSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	// 声明允许过滤的字段，前端传入未声明字段会被 AIP 解析拒绝
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("name", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("start_date", filtering.TypeTimestamp),
		filtering.DeclareIdent("end_date", filtering.TypeTimestamp),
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
	seasons, err := s.uc.ListSeasons(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &seasonv1.SeasonSet{
		Seasons: make([]*seasonv1.Season, 0, len(seasons)),
	}
	if len(seasons) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, season := range seasons {
		set.Seasons = append(set.Seasons, convertSeason(season))
	}
	return set, nil
}

// GetSeason 实现赛季详情查询。
func (s *SeasonService) GetSeason(ctx context.Context, req *seasonv1.GetSeasonRequest) (*seasonv1.Season, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseSeasonID(req.Id)
	if err != nil {
		return nil, err
	}
	season, err := s.uc.GetSeason(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertSeason(season), nil
}

// CreateSeason 实现赛季创建。
func (s *SeasonService) CreateSeason(ctx context.Context, req *seasonv1.CreateSeasonRequest) (*seasonv1.Season, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	created, err := s.uc.CreateSeason(ctx, convertSeasonDO(req.Season))
	if err != nil {
		return nil, err
	}
	return convertSeason(created), nil
}

// UpdateSeason 实现赛季更新，支持 field mask 局部更新。
func (s *SeasonService) UpdateSeason(ctx context.Context, req *seasonv1.UpdateSeasonRequest) (*seasonv1.Season, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseSeasonID(req.Id)
	if err != nil {
		return nil, err
	}
	existing, err := s.uc.GetSeason(ctx, id)
	if err != nil {
		return nil, err
	}
	// 先把当前记录转成 DTO，再按 update_mask 合并客户端提交的字段
	merged := convertSeason(existing)
	if req.Season != nil {
		if req.UpdateMask != nil && len(req.UpdateMask.Paths) > 0 {
			fieldmask.Update(req.UpdateMask, merged, req.Season)
		} else {
			merged = req.Season
		}
	}
	// 路径中的 ID 为准，防止 body 覆盖
	merged.Id = id.String()

	do := convertSeasonDO(merged)
	do.ID = id
	updated, err := s.uc.UpdateSeason(ctx, do)
	if err != nil {
		return nil, err
	}
	return convertSeason(updated), nil
}

// DeleteSeason 实现赛季删除。
func (s *SeasonService) DeleteSeason(ctx context.Context, req *seasonv1.DeleteSeasonRequest) (*emptypb.Empty, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseSeasonID(req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteSeason(ctx, id); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// ActivateSeason 将赛季置为 active，并自动归档原 active 赛季。
func (s *SeasonService) ActivateSeason(ctx context.Context, req *seasonv1.ActivateSeasonRequest) (*seasonv1.Season, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseSeasonID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.ActivateSeason(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertSeason(updated), nil
}

// ArchiveSeason 将赛季置为 archived。
func (s *SeasonService) ArchiveSeason(ctx context.Context, req *seasonv1.ArchiveSeasonRequest) (*seasonv1.Season, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseSeasonID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.ArchiveSeason(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertSeason(updated), nil
}
