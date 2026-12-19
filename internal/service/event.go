package service

import (
	"context"
	"time"

	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	"go.einride.tech/aip/fieldmask"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertEvent 将赛事领域模型 DO 转换为接口返回的 DTO。
func convertEvent(e *eventbiz.Event) *eventv1.Event {
	return &eventv1.Event{
		Id:                 e.ID.String(),
		SeasonId:           e.SeasonID.String(),
		Name:               e.Name,
		Level:              e.Level,
		City:               e.City,
		Venue:              e.Venue,
		EventDate:          eventTimestampOrNil(e.EventDate),
		Fee:                e.Fee,
		CoverPath:          e.CoverPath,
		RegStartAt:         eventTimestampOrNil(e.Timeline.RegStartAt),
		RegEndAt:           eventTimestampOrNil(e.Timeline.RegEndAt),
		LotteryAt:          eventTimestampOrNil(e.Timeline.LotteryAt),
		MaterialCheckAt:    eventTimestampOrNil(e.Timeline.MaterialCheckAt),
		StartAt:            eventTimestampOrNil(e.Timeline.StartAt),
		Status:             string(e.Status),
		ScoreRules:         e.ScoreRules,
		PrizeRules:         e.PrizeRules,
		RefundPolicy:       e.RefundPolicy,
		WorkDurationLimit:  e.WorkDurationLimit,
		ProcessDesc:        e.ProcessDesc,
		HonorDesc:          e.HonorDesc,
		ExcludeFromPrize:   e.ExcludeFromPrize,
		MaterialsCleanedAt: eventTimestampOrNil(e.MaterialsCleanedAt),
		CreatedAt:          timestamppb.New(e.CreatedAt),
		UpdatedAt:          timestamppb.New(e.UpdatedAt),
	}
}

// eventTimestampOrNil 把可空时间转换为 proto Timestamp。
func eventTimestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// eventTimeOrNil 把 proto Timestamp 转换为可空时间。
func eventTimeOrNil(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	v := t.AsTime()
	return &v
}

// convertEventDO 将请求 DTO 解析为赛事领域模型。
func convertEventDO(m *eventv1.Event) (*eventbiz.Event, error) {
	if m == nil {
		return nil, eventbiz.ErrInvalidEventID
	}
	seasonID, err := uuid.Parse(m.SeasonId)
	if err != nil {
		return nil, errors.BadRequest(
			eventv1.ErrorReason_INVALID_EVENT_PARAMETER.String(),
			"season_id 必须是合法 UUID",
		)
	}
	return &eventbiz.Event{
		SeasonID:  seasonID,
		Name:      m.Name,
		Level:     m.Level,
		City:      m.City,
		Venue:     m.Venue,
		EventDate: eventTimeOrNil(m.EventDate),
		Fee:       m.Fee,
		CoverPath: m.CoverPath,
		Timeline: eventbiz.EventTimeline{
			RegStartAt:      eventTimeOrNil(m.RegStartAt),
			RegEndAt:        eventTimeOrNil(m.RegEndAt),
			LotteryAt:       eventTimeOrNil(m.LotteryAt),
			MaterialCheckAt: eventTimeOrNil(m.MaterialCheckAt),
			StartAt:         eventTimeOrNil(m.StartAt),
		},
		Status:             eventbiz.EventStatus(m.Status),
		ScoreRules:         m.ScoreRules,
		PrizeRules:         m.PrizeRules,
		RefundPolicy:       m.RefundPolicy,
		WorkDurationLimit:  m.WorkDurationLimit,
		ProcessDesc:        m.ProcessDesc,
		HonorDesc:          m.HonorDesc,
		ExcludeFromPrize:   m.ExcludeFromPrize,
		MaterialsCleanedAt: eventTimeOrNil(m.MaterialsCleanedAt),
	}, nil
}

// parseEventID 将接口 ID 解析为 UUID，非法时返回领域错误。
func parseEventID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, eventbiz.ErrInvalidEventID
	}
	return parsed, nil
}

// EventService 是后台赛事管理服务的传输层适配器。
type EventService struct {
	adminv1.UnimplementedEventServiceServer

	uc *eventbiz.EventUsecase
}

// NewEventService 构造赛事后台服务。
func NewEventService(uc *eventbiz.EventUsecase) *EventService {
	return &EventService{uc: uc}
}

// ListEvents 实现赛事列表查询，支持 AIP 过滤、排序、分页。
func (s *EventService) ListEvents(ctx context.Context, req *eventv1.ListEventsRequest) (*eventv1.EventSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("name", filtering.TypeString),
		filtering.DeclareIdent("level", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("city", filtering.TypeString),
		filtering.DeclareIdent("event_date", filtering.TypeTimestamp),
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
	events, err := s.uc.ListEvents(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &eventv1.EventSet{
		Events: make([]*eventv1.Event, 0, len(events)),
	}
	if len(events) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, e := range events {
		set.Events = append(set.Events, convertEvent(e))
	}
	return set, nil
}

// GetEvent 实现赛事详情查询。
func (s *EventService) GetEvent(ctx context.Context, req *eventv1.GetEventRequest) (*eventv1.Event, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseEventID(req.Id)
	if err != nil {
		return nil, err
	}
	e, err := s.uc.GetEvent(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertEvent(e), nil
}

// CreateEvent 实现赛事创建。
func (s *EventService) CreateEvent(ctx context.Context, req *eventv1.CreateEventRequest) (*eventv1.Event, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	do, err := convertEventDO(req.Event)
	if err != nil {
		return nil, err
	}
	created, err := s.uc.CreateEvent(ctx, do)
	if err != nil {
		return nil, err
	}
	return convertEvent(created), nil
}

// UpdateEvent 实现赛事更新，支持 field mask 局部更新。
func (s *EventService) UpdateEvent(ctx context.Context, req *eventv1.UpdateEventRequest) (*eventv1.Event, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseEventID(req.Id)
	if err != nil {
		return nil, err
	}
	existing, err := s.uc.GetEvent(ctx, id)
	if err != nil {
		return nil, err
	}
	// 先把当前记录转成 DTO，再按 update_mask 合并客户端提交的字段
	merged := convertEvent(existing)
	if req.Event != nil {
		if req.UpdateMask != nil && len(req.UpdateMask.Paths) > 0 {
			fieldmask.Update(req.UpdateMask, merged, req.Event)
		} else {
			merged = req.Event
		}
	}
	// 路径中的 ID 为准，防止 body 覆盖
	merged.Id = id.String()

	do, err := convertEventDO(merged)
	if err != nil {
		return nil, err
	}
	do.ID = id
	updated, err := s.uc.UpdateEvent(ctx, do)
	if err != nil {
		return nil, err
	}
	return convertEvent(updated), nil
}

// DeleteEvent 实现赛事删除。
func (s *EventService) DeleteEvent(ctx context.Context, req *eventv1.DeleteEventRequest) (*emptypb.Empty, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseEventID(req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteEvent(ctx, id); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// PublishEvent 将赛事置为 registering。
func (s *EventService) PublishEvent(ctx context.Context, req *eventv1.PublishEventRequest) (*eventv1.Event, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseEventID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.PublishEvent(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertEvent(updated), nil
}

// OfflineEvent 将赛事下架为 offline。
func (s *EventService) OfflineEvent(ctx context.Context, req *eventv1.OfflineEventRequest) (*eventv1.Event, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseEventID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.OfflineEvent(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertEvent(updated), nil
}
