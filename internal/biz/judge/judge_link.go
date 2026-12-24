package judge

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/token"
)

// scoringLinkAuditView 提取评分链接审计摘要（不含 token）。
func scoringLinkAuditView(l *ScoringLink) map[string]any {
	if l == nil {
		return nil
	}
	return map[string]any{
		"event_id": l.EventID.String(), "event_name": l.EventName,
		"link_id": l.LinkID.String(), "link_status": l.LinkStatus,
	}
}

// ListLinks 查询评分链接列表，并填充在线设备数。
func (uc *Usecase) ListLinks(ctx context.Context, filter *LinkFilter, opts ...biz.ListOption) ([]*ScoringLink, error) {
	links, err := uc.repo.ListLinks(ctx, filter, opts...)
	if err != nil {
		return nil, err
	}
	cutoff := uc.nowUTC().Add(-HeartbeatTTL)
	for _, l := range links {
		if l == nil {
			continue
		}
		devices, err := uc.repo.ListActiveDevices(ctx, l.EventID, cutoff)
		if err != nil {
			return nil, err
		}
		l.OnlineDevices = len(devices)
	}
	return links, nil
}

// GetLink 按 ID 查询评分链接详情。
func (uc *Usecase) GetLink(ctx context.Context, id uuid.UUID) (*ScoringLink, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidScoringLinkID
	}
	link, err := uc.repo.FindLinkByID(ctx, id)
	if err != nil {
		return nil, err
	}
	devices, err := uc.repo.ListActiveDevices(ctx, link.EventID, uc.nowUTC().Add(-HeartbeatTTL))
	if err != nil {
		return nil, err
	}
	link.OnlineDevices = len(devices)
	return link, nil
}

// CreateLink 为赛事生成唯一的评委评分链接（幂等：已存在时返回已有链接）。
func (uc *Usecase) CreateLink(ctx context.Context, eventID uuid.UUID, adminID *uuid.UUID) (*ScoringLink, error) {
	if eventID == uuid.Nil {
		return nil, eventbiz.ErrInvalidEventID
	}
	event, err := uc.events.FindByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	existing, err := uc.repo.FindLinkByEvent(ctx, eventID)
	if err == nil && existing != nil {
		return existing, nil
	}
	if err != nil && !errors.Is(err, ErrScoringLinkNotFound) {
		return nil, err
	}
	for i := 0; i < maxTokenAttempt; i++ {
		tok, err := token.Generate()
		if err != nil {
			return nil, err
		}
		created, err := uc.repo.CreateLink(ctx, &ScoringLink{
			EventID:          eventID,
			LinkToken:        tok,
			LinkStatus:       linkbizStatusActive,
			EventName:        event.Name,
			EventStatus:      string(event.Status),
			EventDate:        event.EventDate,
			EventStartAt:     event.Timeline.StartAt,
			CreatedByAdminID: adminID,
		})
		if err == nil {
			if created.EventName == "" {
				created.EventName = event.Name
			}
			audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionJudgeLinkCreate, "judge_scoring_link", created.ID.String(),
				audit.Change(nil, scoringLinkAuditView(created))))
			return created, nil
		}
		if errors.Is(err, ErrLinkTokenConflict) {
			continue
		}
		if errors.Is(err, ErrScoringLinkAlreadyExists) {
			if existing, ferr := uc.repo.FindLinkByEvent(ctx, eventID); ferr == nil && existing != nil {
				return existing, nil
			}
		}
		return nil, err
	}
	return nil, ErrLinkTokenConflict
}

// Meta 返回 H5 页面元信息（链接不存在返回 NotFound；停用/未开始/已结束返回对应 status）。
func (uc *Usecase) Meta(ctx context.Context, rawToken string) (*H5Meta, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil, ErrScoringLinkNotFound
	}
	link, err := uc.repo.FindLinkByToken(ctx, rawToken)
	if err != nil {
		return nil, err
	}
	now := uc.nowUTC()
	devices, err := uc.repo.ListActiveDevices(ctx, link.EventID, now.Add(-HeartbeatTTL))
	if err != nil {
		return nil, err
	}
	return &H5Meta{
		EventName:     link.EventName,
		EventDate:     link.EventDate,
		Status:        pageStatus(link, now),
		ServerTime:    now,
		OnlineDevices: len(devices),
		MaxDevices:    MaxDevices,
	}, nil
}
