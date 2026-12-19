package service

import (
	"context"
	"net/http"
	"strings"

	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	audioreviewv1 "github.com/welcomemonth/uwum-elite/api/audioreview/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	audioreviewbiz "github.com/welcomemonth/uwum-elite/internal/biz/audioreview"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// parseAudioReviewSessionID 解析会话 ID，非法时返回领域错误。
func parseAudioReviewSessionID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, audioreviewbiz.ErrInvalidAudioReviewSessionID
	}
	return parsed, nil
}

// parseAudioReviewItemID 解析条目 ID，非法时返回领域错误。
func parseAudioReviewItemID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, audioreviewbiz.ErrInvalidAudioReviewItemID
	}
	return parsed, nil
}

// convertAudioReviewLink 生成会话关联公共链接 DTO。
func convertAudioReviewLink(s *audioreviewbiz.AudioReviewSession) *audioreviewv1.AudioReviewLink {
	if s == nil {
		return nil
	}
	return &audioreviewv1.AudioReviewLink{
		Id:         s.LinkID.String(),
		Token:      s.LinkToken,
		Kind:       linkbiz.KindAudioReview,
		AuthPolicy: linkbiz.AuthPolicyNone,
		Status:     s.LinkStatus,
		H5Path:     "/h5/audio-review/" + s.LinkToken,
	}
}

// convertAudioReviewSession 将音频核对会话 DO 转换为 DTO。
func convertAudioReviewSession(s *audioreviewbiz.AudioReviewSession) *audioreviewv1.AudioReviewSession {
	if s == nil {
		return nil
	}
	out := &audioreviewv1.AudioReviewSession{
		Id:        s.ID.String(),
		LinkId:    s.LinkID.String(),
		Title:     s.Title,
		Source:    s.Source,
		ItemCount: int32(s.ItemCount),
		Link:      convertAudioReviewLink(s),
	}
	if s.EventID != nil {
		out.EventId = s.EventID.String()
	}
	if s.CoverImagePath != nil {
		out.CoverImagePath = *s.CoverImagePath
	}
	if s.CreatedByAdminID != nil {
		out.CreatedByAdminId = s.CreatedByAdminID.String()
	}
	return out
}

// convertAudioReviewItem 将音频条目 DO 转换为 DTO。
func convertAudioReviewItem(it *audioreviewbiz.AudioReviewItem) *audioreviewv1.AudioReviewItem {
	if it == nil {
		return nil
	}
	out := &audioreviewv1.AudioReviewItem{
		Id:               it.ID.String(),
		SessionId:        it.SessionID.String(),
		OriginalFilename: it.OriginalFilename,
		AudioPath:        it.AudioPath,
		AudioUrl:         "/static/" + it.AudioPath,
		SortOrder:        int32(it.SortOrder),
		CreatedAt:        timestamppb.New(it.CreatedAt),
	}
	if it.GroupName != nil {
		out.GroupName = *it.GroupName
	}
	if it.EntryNo != nil {
		out.EntryNo = *it.EntryNo
	}
	if it.PlayerName != nil {
		out.PlayerName = *it.PlayerName
	}
	if it.ProgramName != nil {
		out.ProgramName = *it.ProgramName
	}
	return out
}

// AudioReviewService 是音频核对管理端与 H5 的传输层适配器。
type AudioReviewService struct {
	adminv1.UnimplementedAudioReviewServiceServer

	uc *audioreviewbiz.AudioReviewUsecase
}

// NewAudioReviewService 构造音频核对服务。
func NewAudioReviewService(uc *audioreviewbiz.AudioReviewUsecase) *AudioReviewService {
	return &AudioReviewService{uc: uc}
}

// ListAudioReviewSessions 查询音频核对会话列表，支持 AIP 过滤、排序与分页。
func (s *AudioReviewService) ListAudioReviewSessions(ctx context.Context, req *audioreviewv1.ListAudioReviewSessionsRequest) (*audioreviewv1.AudioReviewSessionSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("title", filtering.TypeString),
		filtering.DeclareIdent("source", filtering.TypeString),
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
	sessions, err := s.uc.ListSessions(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &audioreviewv1.AudioReviewSessionSet{
		Sessions: make([]*audioreviewv1.AudioReviewSession, 0, len(sessions)),
	}
	if len(sessions) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, sess := range sessions {
		set.Sessions = append(set.Sessions, convertAudioReviewSession(sess))
	}
	return set, nil
}

// GetAudioReviewSession 查询会话详情与全部条目。
func (s *AudioReviewService) GetAudioReviewSession(ctx context.Context, req *audioreviewv1.GetAudioReviewSessionRequest) (*audioreviewv1.AudioReviewSessionDetail, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseAudioReviewSessionID(req.Id)
	if err != nil {
		return nil, err
	}
	sess, err := s.uc.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	items, err := s.uc.ListItems(ctx, id)
	if err != nil {
		return nil, err
	}
	detail := &audioreviewv1.AudioReviewSessionDetail{
		Session: convertAudioReviewSession(sess),
		Items:   make([]*audioreviewv1.AudioReviewItem, 0, len(items)),
	}
	for _, it := range items {
		detail.Items = append(detail.Items, convertAudioReviewItem(it))
	}
	return detail, nil
}

// CreateAudioReviewSession 创建音频核对会话。
func (s *AudioReviewService) CreateAudioReviewSession(ctx context.Context, req *audioreviewv1.CreateAudioReviewSessionRequest) (*audioreviewv1.AudioReviewSession, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	var eventID *uuid.UUID
	if strings.TrimSpace(req.EventId) != "" {
		parsed, err := uuid.Parse(strings.TrimSpace(req.EventId))
		if err != nil {
			return nil, eventbiz.ErrInvalidEventID
		}
		eventID = &parsed
	}
	var adminID *uuid.UUID
	if a, ok := auth.FromContext(ctx); ok {
		v := a.UserID
		adminID = &v
	}
	var coverPath *string
	if strings.TrimSpace(req.CoverImagePath) != "" {
		v := strings.TrimSpace(req.CoverImagePath)
		coverPath = &v
	}
	created, err := s.uc.CreateSession(ctx, &audioreviewbiz.AudioReviewSession{
		Title:            req.Title,
		Source:           req.Source,
		EventID:          eventID,
		CoverImagePath:   coverPath,
		CreatedByAdminID: adminID,
	})
	if err != nil {
		return nil, err
	}
	return convertAudioReviewSession(created), nil
}

// UpdateAudioReviewItem 修改上传来源条目的字段。
func (s *AudioReviewService) UpdateAudioReviewItem(ctx context.Context, req *audioreviewv1.UpdateAudioReviewItemRequest) (*audioreviewv1.AudioReviewItem, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	sessionID, err := parseAudioReviewSessionID(req.SessionId)
	if err != nil {
		return nil, err
	}
	itemID, err := parseAudioReviewItemID(req.ItemId)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateItem(ctx, sessionID, itemID, &audioreviewbiz.ItemUpdate{
		GroupName:   req.GroupName,
		EntryNo:     req.EntryNo,
		PlayerName:  req.PlayerName,
		ProgramName: req.ProgramName,
	})
	if err != nil {
		return nil, err
	}
	return convertAudioReviewItem(updated), nil
}

// BatchDeleteAudioReviewItems 批量删除音频条目。
func (s *AudioReviewService) BatchDeleteAudioReviewItems(ctx context.Context, req *audioreviewv1.BatchDeleteAudioReviewItemsRequest) (*audioreviewv1.BatchDeleteAudioReviewItemsResponse, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	sessionID, err := parseAudioReviewSessionID(req.SessionId)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(req.Ids))
	for _, raw := range req.Ids {
		parsed, err := parseAudioReviewItemID(raw)
		if err != nil {
			return nil, err
		}
		ids = append(ids, parsed)
	}
	deleted, err := s.uc.BatchDeleteItems(ctx, sessionID, ids)
	if err != nil {
		return nil, err
	}
	return &audioreviewv1.BatchDeleteAudioReviewItemsResponse{Deleted: int32(deleted)}, nil
}

// DeleteAudioReviewItem 删除单条音频条目。
func (s *AudioReviewService) DeleteAudioReviewItem(ctx context.Context, req *audioreviewv1.DeleteAudioReviewItemRequest) (*emptypb.Empty, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	sessionID, err := parseAudioReviewSessionID(req.SessionId)
	if err != nil {
		return nil, err
	}
	itemID, err := parseAudioReviewItemID(req.ItemId)
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteItem(ctx, sessionID, itemID); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// RegenerateAudioReviewToken 重新生成关联链接 token。
func (s *AudioReviewService) RegenerateAudioReviewToken(ctx context.Context, req *audioreviewv1.RegenerateAudioReviewTokenRequest) (*audioreviewv1.AudioReviewSession, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseAudioReviewSessionID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.RegenerateToken(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertAudioReviewSession(updated), nil
}

// DeleteAudioReviewSession 删除会话及其条目、链接与文件。
func (s *AudioReviewService) DeleteAudioReviewSession(ctx context.Context, req *audioreviewv1.DeleteAudioReviewSessionRequest) (*emptypb.Empty, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseAudioReviewSessionID(req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteSession(ctx, id); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// GetH5AudioReview 是免登录 H5 音频核对列表接口。
func (s *AudioReviewService) GetH5AudioReview(ctx context.Context, req *audioreviewv1.GetH5AudioReviewRequest) (*audioreviewv1.H5AudioReviewResponse, error) {
	res, err := s.uc.GetH5AudioReview(ctx, req.Token, req.Keyword)
	if err != nil {
		return nil, err
	}
	out := &audioreviewv1.H5AudioReviewResponse{
		EventName: res.EventName,
		Entries:   make([]*audioreviewv1.H5AudioReviewEntry, 0, len(res.Entries)),
	}
	for _, e := range res.Entries {
		out.Entries = append(out.Entries, &audioreviewv1.H5AudioReviewEntry{
			PlayerName:       e.PlayerName,
			ProgramName:      e.ProgramName,
			AudioUrl:         e.AudioURL,
			UpdatedAt:        timestamppb.New(e.UpdatedAt),
			OriginalFilename: e.OriginalFilename,
		})
	}
	return out, nil
}

// UploadAudioReviewItemHTTP 处理 multipart/form-data 的音频条目上传。
// 路由由 server 层按 POST /v1/audio-review/sessions/{session_id}/items 注册。
func (s *AudioReviewService) UploadAudioReviewItemHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	sessionID, err := parseAudioReviewSessionID(ctx.Vars().Get("session_id"))
	if err != nil {
		return err
	}
	data, filename, err := readMultipartFile(ctx, "audio", maxAudioUploadBytes)
	if err != nil {
		return audioreviewbiz.ErrInvalidAudioReviewFile
	}
	reqCtx := ctx.Request().Context()
	item, err := s.uc.UploadItem(reqCtx, &audioreviewbiz.UploadItemInput{
		SessionID:    sessionID,
		OriginalName: filename,
		Data:         data,
	})
	if err != nil {
		return err
	}
	return ctx.Result(http.StatusOK, convertAudioReviewItem(item))
}
