package service

import (
	"context"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	playerv1 "github.com/welcomemonth/uwum-elite/api/player/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	"go.einride.tech/aip/fieldmask"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertPlayer 将选手档案领域模型 DO 转换为接口返回的 DTO。
// 证件号哈希等敏感字段不对外暴露。
func convertPlayer(p *playerbiz.Player) *playerv1.Player {
	out := &playerv1.Player{
		Id:        p.ID.String(),
		PlayerNo:  p.PlayerNo,
		Name:      p.Name,
		IdType:    p.IDType,
		BirthDate: playerTimestampOrNil(p.BirthDate),
		CreatedAt: timestamppb.New(p.CreatedAt),
		UpdatedAt: timestamppb.New(p.UpdatedAt),
	}
	if p.Gender != nil {
		out.Gender = *p.Gender
	}
	if p.Nationality != nil {
		out.Nationality = *p.Nationality
	}
	if p.AvatarPath != nil {
		out.AvatarPath = *p.AvatarPath
	}
	if p.MergedInto != nil {
		out.MergedInto = p.MergedInto.String()
	}
	return out
}

// playerTimestampOrNil 把可空时间转换为 proto Timestamp。
func playerTimestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// playerTimeOrNil 把 proto Timestamp 转换为可空时间。
func playerTimeOrNil(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	v := t.AsTime()
	return &v
}

// playerStringPtr 将未设置的字符串转为 nil，否则返回指针。
func playerStringPtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// convertPlayerDO 将请求 DTO 解析为领域的选手档案模型。
func convertPlayerDO(m *playerv1.Player) *playerbiz.Player {
	if m == nil {
		return &playerbiz.Player{}
	}
	return &playerbiz.Player{
		Name:        m.Name,
		IDType:      m.IdType,
		Gender:      playerStringPtr(m.Gender),
		BirthDate:   playerTimeOrNil(m.BirthDate),
		Nationality: playerStringPtr(m.Nationality),
		AvatarPath:  playerStringPtr(m.AvatarPath),
	}
}

// parsePlayerID 将接口 ID 解析为 UUID，非法时返回领域错误。
func parsePlayerID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, playerbiz.ErrInvalidPlayerID
	}
	return parsed, nil
}

// invalidPlayerServiceParam 构造服务层参数校验错误。
func invalidPlayerServiceParam(msg string) error {
	return errors.BadRequest(playerv1.ErrorReason_INVALID_PLAYER_PARAMETER.String(), msg)
}

// PlayerService 是后台选手档案管理服务的传输层适配器。
type PlayerService struct {
	adminv1.UnimplementedPlayerServiceServer

	uc *playerbiz.PlayerUsecase
}

// NewPlayerService 构造选手档案后台服务。
func NewPlayerService(uc *playerbiz.PlayerUsecase) *PlayerService {
	return &PlayerService{uc: uc}
}

// ListPlayers 实现选手列表查询，支持 AIP 过滤、排序、分页。
func (s *PlayerService) ListPlayers(ctx context.Context, req *playerv1.ListPlayersRequest) (*playerv1.PlayerSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("name", filtering.TypeString),
		filtering.DeclareIdent("player_no", filtering.TypeString),
		filtering.DeclareIdent("id_type", filtering.TypeString),
		filtering.DeclareIdent("gender", filtering.TypeString),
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
	players, err := s.uc.ListPlayers(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &playerv1.PlayerSet{
		Players: make([]*playerv1.Player, 0, len(players)),
	}
	if len(players) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, p := range players {
		set.Players = append(set.Players, convertPlayer(p))
	}
	return set, nil
}

// GetPlayer 实现选手档案详情查询。
func (s *PlayerService) GetPlayer(ctx context.Context, req *playerv1.GetPlayerRequest) (*playerv1.Player, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePlayerID(req.Id)
	if err != nil {
		return nil, err
	}
	p, err := s.uc.GetPlayer(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertPlayer(p), nil
}

// CreatePlayer 实现选手档案创建。
func (s *PlayerService) CreatePlayer(ctx context.Context, req *playerv1.CreatePlayerRequest) (*playerv1.Player, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if req.Player == nil {
		return nil, invalidPlayerServiceParam("选手信息不能为空")
	}
	created, err := s.uc.CreatePlayer(ctx, convertPlayerDO(req.Player), req.IdCard)
	if err != nil {
		return nil, err
	}
	return convertPlayer(created), nil
}

// UpdatePlayer 实现选手档案更新，支持 field mask 局部更新。
func (s *PlayerService) UpdatePlayer(ctx context.Context, req *playerv1.UpdatePlayerRequest) (*playerv1.Player, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePlayerID(req.Id)
	if err != nil {
		return nil, err
	}
	existing, err := s.uc.GetPlayer(ctx, id)
	if err != nil {
		return nil, err
	}
	merged := convertPlayer(existing)
	if req.Player != nil {
		if req.UpdateMask != nil && len(req.UpdateMask.Paths) > 0 {
			fieldmask.Update(req.UpdateMask, merged, req.Player)
		} else {
			merged = req.Player
		}
	}
	merged.Id = id.String()
	do := convertPlayerDO(merged)
	do.ID = id
	updated, err := s.uc.UpdatePlayer(ctx, do, req.IdCard)
	if err != nil {
		return nil, err
	}
	return convertPlayer(updated), nil
}

// MergePlayer 实现重复选手档案合并。
func (s *PlayerService) MergePlayer(ctx context.Context, req *playerv1.MergePlayerRequest) (*playerv1.MergePlayerResponse, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePlayerID(req.Id)
	if err != nil {
		return nil, err
	}
	targetID, err := parsePlayerID(req.TargetPlayerId)
	if err != nil {
		return nil, err
	}
	merged, err := s.uc.MergePlayer(ctx, id, targetID)
	if err != nil {
		return nil, err
	}
	return &playerv1.MergePlayerResponse{
		PlayerId:   merged.ID.String(),
		MergedInto: targetID.String(),
	}, nil
}
