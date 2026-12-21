package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/transport"
	addonv1 "github.com/welcomemonth/uwum-elite/api/addon/v1"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	addonbiz "github.com/welcomemonth/uwum-elite/internal/biz/addon"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"google.golang.org/protobuf/proto"
)

// convertPublicGroupSummary 将组别热度 DO 转换为公开 DTO。
func convertPublicGroupSummary(g *miniappbiz.GroupSummary) *miniappv1.PublicGroupSummary {
	if g == nil {
		return nil
	}
	return &miniappv1.PublicGroupSummary{
		Level: g.Level, DanceType: g.DanceType,
		Registered: int32(g.Registered), Quota: int32(g.Quota), Remaining: int32(g.Remaining),
	}
}

// convertPublicEventSummary 将赛事摘要 DO 转换为公开 DTO。
func convertPublicEventSummary(e *miniappbiz.EventSummary) *miniappv1.PublicEventSummary {
	if e == nil || e.Event == nil {
		return nil
	}
	ev := e.Event
	out := &miniappv1.PublicEventSummary{
		Id:             ev.ID.String(),
		SeasonId:       ev.SeasonID.String(),
		SeasonName:     e.SeasonName,
		Name:           ev.Name,
		Level:          ev.Level,
		Status:         e.DisplayStatus,
		City:           ev.City,
		Venue:          ev.Venue,
		EventDate:      conv.TimestampOrNil(ev.EventDate),
		CoverUrl:       e.CoverURL,
		Fee:            ev.Fee,
		RegEndAt:       conv.TimestampOrNil(ev.Timeline.RegEndAt),
		ProcessDesc:    ev.ProcessDesc,
		HonorDesc:      ev.HonorDesc,
		GroupSummary:   make([]*miniappv1.PublicGroupSummary, 0, len(e.GroupSummary)),
		RegisteredByMe: e.RegisteredByMe,
	}
	for _, g := range e.GroupSummary {
		out.GroupSummary = append(out.GroupSummary, convertPublicGroupSummary(g))
	}
	return out
}

// convertPublicEventDetail 将赛事详情 DO 转换为公开 DTO。
func convertPublicEventDetail(d *miniappbiz.EventDetail) *miniappv1.PublicEventDetail {
	if d == nil || d.Event == nil {
		return nil
	}
	ev := d.Event
	out := &miniappv1.PublicEventDetail{
		Id:         ev.ID.String(),
		SeasonId:   ev.SeasonID.String(),
		SeasonName: d.SeasonName,
		Name:       ev.Name,
		Level:      ev.Level,
		Status:     d.DisplayStatus,
		City:       ev.City,
		Venue:      ev.Venue,
		EventDate:  conv.TimestampOrNil(ev.EventDate),
		CoverUrl:   d.CoverURL,
		Fee:        ev.Fee,
		Timeline: &miniappv1.PublicEventTimeline{
			RegStartAt:      conv.TimestampOrNil(ev.Timeline.RegStartAt),
			RegEndAt:        conv.TimestampOrNil(ev.Timeline.RegEndAt),
			LotteryAt:       conv.TimestampOrNil(ev.Timeline.LotteryAt),
			MaterialCheckAt: conv.TimestampOrNil(ev.Timeline.MaterialCheckAt),
			StartAt:         conv.TimestampOrNil(ev.Timeline.StartAt),
		},
		Groups:            make([]*miniappv1.PublicEventGroup, 0, len(d.Groups)),
		RefundPolicy:      ev.RefundPolicy,
		WorkDurationLimit: ev.WorkDurationLimit,
		ProcessDesc:       ev.ProcessDesc,
		HonorDesc:         ev.HonorDesc,
		RegisteredByMe:    d.RegisteredByMe,
	}
	for _, g := range d.Groups {
		if g == nil {
			continue
		}
		out.Groups = append(out.Groups, &miniappv1.PublicEventGroup{
			GroupId:       g.ID.String(),
			Level:         g.Level,
			DanceType:     g.DanceType,
			BirthYearFrom: int32(g.BirthYearFrom),
			BirthYearTo:   int32(g.BirthYearTo),
			Quota:         int32(g.Quota),
			Registered:    int32(g.Taken),
			Remaining:     int32(g.Remaining()),
			Enabled:       g.Enabled,
		})
	}
	return out
}

func convertConfigOptions(options []miniappbiz.Option) []*miniappv1.ConfigOption {
	out := make([]*miniappv1.ConfigOption, 0, len(options))
	for _, opt := range options {
		out = append(out, &miniappv1.ConfigOption{Value: opt.Value, Label: opt.Label})
	}
	return out
}

// MiniappService 是小程序公开只读接口的传输层适配器。
type MiniappService struct {
	miniappv1.UnimplementedMiniappServiceServer

	uc     *miniappbiz.Usecase
	addons *addonbiz.AddOnServiceUsecase
}

// NewMiniappService 构造小程序公开只读服务。
func NewMiniappService(uc *miniappbiz.Usecase, addons *addonbiz.AddOnServiceUsecase) *MiniappService {
	return &MiniappService{uc: uc, addons: addons}
}

// ListAddOns 查询小程序公开增值服务目录，仅返回启用项。
func (s *MiniappService) ListAddOns(ctx context.Context, _ *miniappv1.ListPublicAddOnsRequest) (*miniappv1.ListPublicAddOnsResponse, error) {
	items, err := s.addons.ListAddOnServices(ctx, biz.ListUnlimited())
	if err != nil {
		return nil, err
	}
	out := &miniappv1.ListPublicAddOnsResponse{
		List: make([]*addonv1.AddOnService, 0, len(items)),
	}
	for _, item := range items {
		if item == nil || !item.Enabled {
			continue
		}
		out.List = append(out.List, &addonv1.AddOnService{
			Id:        item.ID.String(),
			Name:      item.Name,
			Price:     item.Price,
			Summary:   item.Summary,
			Detail:    item.Detail,
			Enabled:   item.Enabled,
			CreatedAt: conv.TimestampOrNil(&item.CreatedAt),
			UpdatedAt: conv.TimestampOrNil(&item.UpdatedAt),
		})
	}
	return out, nil
}

// ListEvents 查询公开赛事列表（GET 免登录，可选用户 token 标记已报名）。
func (s *MiniappService) ListEvents(ctx context.Context, req *miniappv1.ListPublicEventsRequest) (*miniappv1.PublicEventSet, error) {
	res, err := s.uc.ListEvents(ctx, &miniappbiz.ListEventsQuery{
		Status:   req.GetStatus(),
		Page:     int(req.GetPage()),
		PageSize: int(req.GetPageSize()),
		UserID:   auth.UserID(ctx),
	})
	if err != nil {
		return nil, err
	}
	set := &miniappv1.PublicEventSet{
		List:     make([]*miniappv1.PublicEventSummary, 0, len(res.List)),
		Total:    int64(res.Total),
		Page:     int32(res.Page),
		PageSize: int32(res.PageSize),
	}
	for _, item := range res.List {
		set.List = append(set.List, convertPublicEventSummary(item))
	}
	return set, nil
}

// GetEvent 查询公开赛事详情（GET 免登录，草稿/下架赛事按不存在处理）。
func (s *MiniappService) GetEvent(ctx context.Context, req *miniappv1.GetPublicEventRequest) (*miniappv1.PublicEventDetail, error) {
	id, err := conv.ParseUUIDOrErr(strings.TrimSpace(req.GetId()), eventbiz.ErrInvalidEventID)
	if err != nil {
		return nil, err
	}
	detail, err := s.uc.GetEvent(ctx, id, auth.UserID(ctx))
	if err != nil {
		return nil, err
	}
	return convertPublicEventDetail(detail), nil
}

// convertContentSummaries 将公开内容摘要 DO 转换为 DTO。
func convertContentSummaries(items []*miniappbiz.ContentSummary) []*miniappv1.PublicContentSummary {
	out := make([]*miniappv1.PublicContentSummary, 0, len(items))
	for _, item := range items {
		if item == nil {
			continue
		}
		out = append(out, &miniappv1.PublicContentSummary{
			Key:       item.Key,
			Summary:   item.Summary,
			UpdatedAt: conv.TimestampOrNil(item.UpdatedAt),
		})
	}
	return out
}

// setPublicConfigCacheHeaders 为公开配置接入缓存头：60 秒公共缓存、ETag 与 Last-Modified。
func setPublicConfigCacheHeaders(ctx context.Context, out *miniappv1.PublicConfig, updatedAt *time.Time) {
	tr, ok := transport.FromServerContext(ctx)
	if !ok || out == nil {
		return
	}
	header := tr.ReplyHeader()
	header.Set("Cache-Control", "public, max-age=60")
	if updatedAt != nil && !updatedAt.IsZero() {
		header.Set("Last-Modified", updatedAt.UTC().Format(http.TimeFormat))
	}
	if raw, err := (proto.MarshalOptions{Deterministic: true}).Marshal(out); err == nil {
		sum := sha256.Sum256(raw)
		header.Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
	}
}

// GetConfig 读取公开配置聚合（GET 免登录），并写入缓存响应头。
func (s *MiniappService) GetConfig(ctx context.Context, _ *miniappv1.GetPublicConfigRequest) (*miniappv1.PublicConfig, error) {
	cfg, err := s.uc.GetConfig(ctx)
	if err != nil {
		return nil, err
	}
	out := &miniappv1.PublicConfig{
		Season:       cfg.Season,
		Title:        cfg.Title,
		Subtitle:     cfg.Subtitle,
		Levels:       convertConfigOptions(cfg.Levels),
		DanceStyles:  convertConfigOptions(cfg.DanceStyles),
		EventLevels:  convertConfigOptions(cfg.EventLevels),
		AdvanceQuota: int32(cfg.AdvanceQuota),
		UpdatedAt:    conv.TimestampOrNil(cfg.UpdatedAt),
		Contents:     convertContentSummaries(cfg.Contents),
	}
	if cfg.SeasonID != nil {
		out.SeasonId = cfg.SeasonID.String()
	}
	setPublicConfigCacheHeaders(ctx, out, cfg.UpdatedAt)
	return out, nil
}
