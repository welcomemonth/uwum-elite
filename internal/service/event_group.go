package service

import (
	"context"
	"fmt"
	"github.com/welcomemonth/uwum-elite/pkg/conv"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertEventGroup 将赛事组别领域模型 DO 转换为接口返回的 DTO。
func convertEventGroup(g *eventbiz.EventGroup) *eventv1.EventGroup {
	return &eventv1.EventGroup{
		Id:            g.ID.String(),
		EventId:       g.EventID.String(),
		Level:         g.Level,
		DanceType:     g.DanceType,
		BirthYearFrom: int32(g.BirthYearFrom),
		BirthYearTo:   int32(g.BirthYearTo),
		Quota:         int32(g.Quota),
		Taken:         int32(g.Taken),
		Remaining:     int32(g.Remaining()),
		Enabled:       g.Enabled,
		CreatedAt:     timestamppb.New(g.CreatedAt),
		UpdatedAt:     timestamppb.New(g.UpdatedAt),
	}
}

// parseEventGroupID 将接口组别 ID 解析为 UUID，非法时返回领域错误。
func parseEventGroupID(id string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(id, eventbiz.ErrInvalidEventGroupID)
}

// invalidGroupServiceParam 构造服务层组别参数校验错误。
func invalidGroupServiceParam(format string, args ...any) error {
	return errors.BadRequest(
		eventv1.ErrorReason_INVALID_EVENT_GROUP_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// EventGroupService 是后台赛事组别管理服务的传输层适配器。
type EventGroupService struct {
	adminv1.UnimplementedEventGroupServiceServer

	uc *eventbiz.EventGroupUsecase
}

// NewEventGroupService 构造赛事组别后台服务。
func NewEventGroupService(uc *eventbiz.EventGroupUsecase) *EventGroupService {
	return &EventGroupService{uc: uc}
}

// ListEventGroups 查询指定赛事下的全部组别。
func (s *EventGroupService) ListEventGroups(ctx context.Context, req *eventv1.ListEventGroupsRequest) (*eventv1.EventGroupSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	groups, err := s.uc.ListEventGroups(ctx, eventID)
	if err != nil {
		return nil, err
	}
	set := &eventv1.EventGroupSet{Groups: make([]*eventv1.EventGroup, 0, len(groups))}
	for _, g := range groups {
		set.Groups = append(set.Groups, convertEventGroup(g))
	}
	return set, nil
}

// GetEventGroup 查询指定赛事下的单个组别。
func (s *EventGroupService) GetEventGroup(ctx context.Context, req *eventv1.GetEventGroupRequest) (*eventv1.EventGroup, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	groupID, err := parseEventGroupID(req.Id)
	if err != nil {
		return nil, err
	}
	group, err := s.uc.GetEventGroup(ctx, eventID, groupID)
	if err != nil {
		return nil, err
	}
	return convertEventGroup(group), nil
}

// CreateEventGroup 为指定赛事新增组别。
func (s *EventGroupService) CreateEventGroup(ctx context.Context, req *eventv1.CreateEventGroupRequest) (*eventv1.EventGroup, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	if req.Group == nil {
		return nil, invalidGroupServiceParam("组别信息不能为空")
	}
	if req.Group.Level == "" || req.Group.DanceType == "" {
		return nil, invalidGroupServiceParam("组别与舞种不能为空")
	}
	if req.Group.Quota <= 0 {
		return nil, invalidGroupServiceParam("名额必须为正整数")
	}
	do := &eventbiz.EventGroup{
		Level:         req.Group.Level,
		DanceType:     req.Group.DanceType,
		BirthYearFrom: int(req.Group.BirthYearFrom),
		BirthYearTo:   int(req.Group.BirthYearTo),
		Quota:         int(req.Group.Quota),
	}
	created, err := s.uc.CreateEventGroup(ctx, eventID, do)
	if err != nil {
		return nil, err
	}
	return convertEventGroup(created), nil
}

// DeleteEventGroup 删除指定赛事下的组别。
func (s *EventGroupService) DeleteEventGroup(ctx context.Context, req *eventv1.DeleteEventGroupRequest) (*emptypb.Empty, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	groupID, err := parseEventGroupID(req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteEventGroup(ctx, eventID, groupID); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// UpdateEventGroupQuota 调整组别名额。
func (s *EventGroupService) UpdateEventGroupQuota(ctx context.Context, req *eventv1.UpdateEventGroupQuotaRequest) (*eventv1.UpdateEventGroupQuotaResponse, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	groupID, err := parseEventGroupID(req.Id)
	if err != nil {
		return nil, err
	}
	if req.Quota <= 0 {
		return nil, invalidGroupServiceParam("名额必须为正整数")
	}
	updated, err := s.uc.UpdateEventGroupQuota(ctx, eventID, groupID, int(req.Quota))
	if err != nil {
		return nil, err
	}
	return &eventv1.UpdateEventGroupQuotaResponse{
		GroupId:    updated.ID.String(),
		Quota:      int32(updated.Quota),
		Registered: int32(updated.Taken),
		Remaining:  int32(updated.Remaining()),
	}, nil
}

// CloseEventGroup 关闭组别。
func (s *EventGroupService) CloseEventGroup(ctx context.Context, req *eventv1.CloseEventGroupRequest) (*eventv1.EventGroupEnabledResponse, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	groupID, err := parseEventGroupID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.CloseEventGroup(ctx, eventID, groupID)
	if err != nil {
		return nil, err
	}
	return &eventv1.EventGroupEnabledResponse{GroupId: updated.ID.String(), Enabled: updated.Enabled}, nil
}

// ReopenEventGroup 重新开放组别。
func (s *EventGroupService) ReopenEventGroup(ctx context.Context, req *eventv1.ReopenEventGroupRequest) (*eventv1.EventGroupEnabledResponse, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	groupID, err := parseEventGroupID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.ReopenEventGroup(ctx, eventID, groupID)
	if err != nil {
		return nil, err
	}
	return &eventv1.EventGroupEnabledResponse{GroupId: updated.ID.String(), Enabled: updated.Enabled}, nil
}
