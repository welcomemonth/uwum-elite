package service

import (
	"context"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	waitlistv1 "github.com/welcomemonth/uwum-elite/api/waitlist/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertWaitlist 将候补领域模型 DO 转换为接口返回的 DTO。
func convertWaitlist(w *waitbiz.Waitlist) *waitlistv1.Waitlist {
	out := &waitlistv1.Waitlist{
		Id:         w.ID.String(),
		EventId:    w.EventID.String(),
		GroupId:    w.GroupID.String(),
		DanceType:  w.DanceType,
		Name:       w.Name,
		Phone:      w.Phone,
		Status:     string(w.Status),
		PositionNo: int32(w.PositionNo),
		NotifiedAt: waitlistTimestampOrNil(w.NotifiedAt),
		HandledAt:  waitlistTimestampOrNil(w.HandledAt),
		CreatedAt:  timestamppb.New(w.CreatedAt),
		UpdatedAt:  timestamppb.New(w.UpdatedAt),
	}
	if w.UserID != nil {
		out.UserId = w.UserID.String()
	}
	if w.PlayerID != nil {
		out.PlayerId = w.PlayerID.String()
	}
	if w.Institution != nil {
		out.Institution = *w.Institution
	}
	if w.ConvertedRegistrationID != nil {
		out.ConvertedRegistrationId = w.ConvertedRegistrationID.String()
	}
	return out
}

// waitlistTimestampOrNil 把可空时间转换为 proto Timestamp。
func waitlistTimestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// invalidWaitlistServiceParam 构造服务层候补参数校验错误。
func invalidWaitlistServiceParam(msg string) error {
	return errors.BadRequest(waitlistv1.ErrorReason_INVALID_WAITLIST_PARAMETER.String(), msg)
}

// parseWaitlistID 将接口候补 ID 解析为 UUID，非法时返回领域错误。
func parseWaitlistID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, waitbiz.ErrInvalidWaitlistID
	}
	return parsed, nil
}

// WaitlistService 是后台候补管理服务的传输层适配器。
type WaitlistService struct {
	adminv1.UnimplementedWaitlistServiceServer

	uc *waitbiz.WaitlistUsecase
}

// NewWaitlistService 构造候补后台服务。
func NewWaitlistService(uc *waitbiz.WaitlistUsecase) *WaitlistService {
	return &WaitlistService{uc: uc}
}

// ListWaitlists 实现候补列表查询，支持 AIP 过滤、排序、分页。
func (s *WaitlistService) ListWaitlists(ctx context.Context, req *waitlistv1.ListWaitlistsRequest) (*waitlistv1.WaitlistSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("event_id", filtering.TypeString),
		filtering.DeclareIdent("group_id", filtering.TypeString),
		filtering.DeclareIdent("user_id", filtering.TypeString),
		filtering.DeclareIdent("player_id", filtering.TypeString),
		filtering.DeclareIdent("dance_type", filtering.TypeString),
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
	list, err := s.uc.ListWaitlists(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &waitlistv1.WaitlistSet{
		Waitlists: make([]*waitlistv1.Waitlist, 0, len(list)),
	}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, w := range list {
		set.Waitlists = append(set.Waitlists, convertWaitlist(w))
	}
	return set, nil
}

// GetWaitlist 实现候补详情查询。
func (s *WaitlistService) GetWaitlist(ctx context.Context, req *waitlistv1.GetWaitlistRequest) (*waitlistv1.Waitlist, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseWaitlistID(req.Id)
	if err != nil {
		return nil, err
	}
	w, err := s.uc.GetWaitlist(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertWaitlist(w), nil
}

// CreateWaitlist 实现后台登记候补。
func (s *WaitlistService) CreateWaitlist(ctx context.Context, req *waitlistv1.CreateWaitlistRequest) (*waitlistv1.Waitlist, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	groupID, err := parseEventGroupID(req.GroupId)
	if err != nil {
		return nil, err
	}
	var userID *uuid.UUID
	if req.UserId != "" {
		parsed, err := parsePlayerID(req.UserId)
		if err != nil {
			return nil, invalidWaitlistServiceParam("user_id 必须是合法 UUID")
		}
		userID = &parsed
	}
	var playerID *uuid.UUID
	if req.PlayerId != "" {
		parsed, err := parsePlayerID(req.PlayerId)
		if err != nil {
			return nil, err
		}
		playerID = &parsed
	}
	var institution *string
	if req.Institution != "" {
		v := req.Institution
		institution = &v
	}
	created, err := s.uc.CreateWaitlist(ctx, &waitbiz.Waitlist{
		EventID:     eventID,
		GroupID:     groupID,
		UserID:      userID,
		PlayerID:    playerID,
		Name:        req.Name,
		Institution: institution,
		Phone:       req.Phone,
	})
	if err != nil {
		return nil, err
	}
	return convertWaitlist(created), nil
}

// NotifyWaitlist 标记候补已通知。
func (s *WaitlistService) NotifyWaitlist(ctx context.Context, req *waitlistv1.NotifyWaitlistRequest) (*waitlistv1.Waitlist, error) {
	id, err := s.requireWaitlistID(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.NotifyWaitlist(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertWaitlist(updated), nil
}

// RemoveWaitlist 将候补移出队列。
func (s *WaitlistService) RemoveWaitlist(ctx context.Context, req *waitlistv1.RemoveWaitlistRequest) (*waitlistv1.Waitlist, error) {
	id, err := s.requireWaitlistID(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.RemoveWaitlist(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertWaitlist(updated), nil
}

// GiveUpWaitlist 将候补标记为放弃。
func (s *WaitlistService) GiveUpWaitlist(ctx context.Context, req *waitlistv1.GiveUpWaitlistRequest) (*waitlistv1.Waitlist, error) {
	id, err := s.requireWaitlistID(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.GiveUpWaitlist(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertWaitlist(updated), nil
}

// ConvertWaitlist 将候补关联到正式报名单。
func (s *WaitlistService) ConvertWaitlist(ctx context.Context, req *waitlistv1.ConvertWaitlistRequest) (*waitlistv1.Waitlist, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseWaitlistID(req.Id)
	if err != nil {
		return nil, err
	}
	registrationID, err := parseRegistrationID(req.RegistrationId)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.ConvertWaitlist(ctx, id, registrationID)
	if err != nil {
		return nil, err
	}
	return convertWaitlist(updated), nil
}

// requireWaitlistID 鉴权并解析候补 ID。
func (s *WaitlistService) requireWaitlistID(ctx context.Context, raw string) (uuid.UUID, error) {
	if err := requireAdmin(ctx); err != nil {
		return uuid.Nil, err
	}
	return parseWaitlistID(raw)
}
