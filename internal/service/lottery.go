package service

import (
	"context"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	lotteryv1 "github.com/welcomemonth/uwum-elite/api/lottery/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	lotbiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func convertLotteryGroup(g *lotbiz.LotteryGroup) *lotteryv1.LotteryGroup {
	return &lotteryv1.LotteryGroup{
		Id:        g.ID.String(),
		SessionId: g.SessionID.String(),
		Genre:     g.Genre,
		AgeGroup:  g.AgeGroup,
		Letter:    g.Letter,
		Size:      int32(g.Size),
		CreatedAt: timestamppb.New(g.CreatedAt),
		UpdatedAt: timestamppb.New(g.UpdatedAt),
	}
}

func convertLotteryEntry(e *lotbiz.LotteryEntry) *lotteryv1.LotteryEntry {
	out := &lotteryv1.LotteryEntry{
		Id:           e.ID.String(),
		SessionId:    e.SessionID.String(),
		PlayerId:     e.PlayerID.String(),
		Genre:        e.Genre,
		AgeGroup:     e.AgeGroup,
		NameSnapshot: e.NameSnapshot,
		DrawnAt:      lotteryTimestampOrNil(e.DrawnAt),
		AutoDrawn:    e.AutoDrawn,
		CreatedAt:    timestamppb.New(e.CreatedAt),
		UpdatedAt:    timestamppb.New(e.UpdatedAt),
	}
	if e.RegistrationID != nil {
		out.RegistrationId = e.RegistrationID.String()
	}
	if e.InstitutionSnapshot != nil {
		out.InstitutionSnapshot = *e.InstitutionSnapshot
	}
	if e.ProgramSnapshot != nil {
		out.ProgramSnapshot = *e.ProgramSnapshot
	}
	if e.ContactPhone != nil {
		out.ContactPhone = *e.ContactPhone
	}
	if e.GroupLetter != nil {
		out.GroupLetter = *e.GroupLetter
	}
	if e.SlotNo != nil {
		out.SlotNo = int32(*e.SlotNo)
	}
	if e.DrawnByUserID != nil {
		out.DrawnByUserId = e.DrawnByUserID.String()
	}
	if e.DrawnByIdentityID != nil {
		out.DrawnByIdentityId = e.DrawnByIdentityID.String()
	}
	return out
}

func convertLotterySession(s *lotbiz.LotterySession) *lotteryv1.LotterySession {
	out := &lotteryv1.LotterySession{
		Id:                  s.ID.String(),
		LinkId:              s.LinkID.String(),
		LinkToken:           s.LinkToken,
		EventName:           s.EventName,
		Source:              s.Source,
		StartAt:             lotteryTimestampOrNil(s.StartAt),
		EndAt:               lotteryTimestampOrNil(s.EndAt),
		RemindBeforeMinutes: int32(s.RemindBeforeMinutes),
		Groups:              make([]*lotteryv1.LotteryGroup, 0, len(s.Groups)),
		Entries:             make([]*lotteryv1.LotteryEntry, 0, len(s.Entries)),
		CreatedAt:           timestamppb.New(s.CreatedAt),
		UpdatedAt:           timestamppb.New(s.UpdatedAt),
	}
	if s.EventID != nil {
		out.EventId = s.EventID.String()
	}
	if s.SMSRemindTemplate != nil {
		out.SmsRemindTemplate = *s.SMSRemindTemplate
	}
	if s.SMSResultTemplate != nil {
		out.SmsResultTemplate = *s.SMSResultTemplate
	}
	if s.CompetitionTime != nil {
		out.CompetitionTime = *s.CompetitionTime
	}
	if s.CompetitionVenue != nil {
		out.CompetitionVenue = *s.CompetitionVenue
	}
	if s.CreatedByAdminID != nil {
		out.CreatedByAdminId = s.CreatedByAdminID.String()
	}
	for _, g := range s.Groups {
		out.Groups = append(out.Groups, convertLotteryGroup(g))
	}
	for _, e := range s.Entries {
		out.Entries = append(out.Entries, convertLotteryEntry(e))
	}
	return out
}

func lotteryTimestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func lotteryTimeOrNil(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	v := t.AsTime()
	return &v
}

func parseLotterySessionID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, lotbiz.ErrInvalidLotterySessionID
	}
	return parsed, nil
}

func parseLotteryEntryID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, lotbiz.ErrInvalidLotteryEntryID
	}
	return parsed, nil
}

func invalidLotteryServiceParam(msg string) error {
	return errors.BadRequest(lotteryv1.ErrorReason_INVALID_LOTTERY_SESSION_PARAMETER.String(), msg)
}

// parseOptionalLotteryUUID 解析可选 UUID 字段。
func parseOptionalLotteryUUID(raw, field string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	parsed, err := uuid.Parse(raw)
	if err != nil {
		return nil, invalidLotteryServiceParam(field + " 必须是合法 UUID")
	}
	return &parsed, nil
}

// LotterySessionService 是后台赛事抽签管理服务的传输层适配器。
type LotterySessionService struct {
	adminv1.UnimplementedLotterySessionServiceServer

	uc *lotbiz.LotterySessionUsecase
}

// NewLotterySessionService 构造抽签后台服务。
func NewLotterySessionService(uc *lotbiz.LotterySessionUsecase) *LotterySessionService {
	return &LotterySessionService{uc: uc}
}

// ListLotterySessions 实现抽签列表查询，支持 AIP 过滤、排序、分页。
func (s *LotterySessionService) ListLotterySessions(ctx context.Context, req *lotteryv1.ListLotterySessionsRequest) (*lotteryv1.LotterySessionSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("source", filtering.TypeString),
		filtering.DeclareIdent("event_id", filtering.TypeString),
		filtering.DeclareIdent("event_name", filtering.TypeString),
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
	list, err := s.uc.ListLotterySessions(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &lotteryv1.LotterySessionSet{LotterySessions: make([]*lotteryv1.LotterySession, 0, len(list))}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, item := range list {
		set.LotterySessions = append(set.LotterySessions, convertLotterySession(item))
	}
	return set, nil
}

// GetLotterySession 实现抽签详情查询。
func (s *LotterySessionService) GetLotterySession(ctx context.Context, req *lotteryv1.GetLotterySessionRequest) (*lotteryv1.LotterySession, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseLotterySessionID(req.Id)
	if err != nil {
		return nil, err
	}
	session, err := s.uc.GetLotterySession(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertLotterySession(session), nil
}

// CreateLotterySession 实现创建抽签会话。
func (s *LotterySessionService) CreateLotterySession(ctx context.Context, req *lotteryv1.CreateLotterySessionRequest) (*lotteryv1.LotterySession, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	var eventID *uuid.UUID
	if req.EventId != "" {
		parsed, err := parseEventID(req.EventId)
		if err != nil {
			return nil, err
		}
		eventID = &parsed
	}
	groups := make([]*lotbiz.LotteryGroup, 0, len(req.Groups))
	for _, in := range req.Groups {
		if in == nil {
			return nil, invalidLotteryServiceParam("分组不能为空")
		}
		groups = append(groups, &lotbiz.LotteryGroup{
			Genre:    in.Genre,
			AgeGroup: in.AgeGroup,
			Letter:   in.Letter,
			Size:     int(in.Size),
		})
	}
	entries := make([]*lotbiz.LotteryEntry, 0, len(req.Entries))
	for _, in := range req.Entries {
		if in == nil {
			return nil, invalidLotteryServiceParam("条目不能为空")
		}
		playerID, err := parsePlayerID(in.PlayerId)
		if err != nil {
			return nil, err
		}
		var regID *uuid.UUID
		if in.RegistrationId != "" {
			parsed, err := parseRegistrationID(in.RegistrationId)
			if err != nil {
				return nil, err
			}
			regID = &parsed
		}
		entries = append(entries, &lotbiz.LotteryEntry{
			PlayerID:            playerID,
			RegistrationID:      regID,
			Genre:               in.Genre,
			AgeGroup:            in.AgeGroup,
			NameSnapshot:        in.NameSnapshot,
			InstitutionSnapshot: stringPtrOrNil(in.InstitutionSnapshot),
			ProgramSnapshot:     stringPtrOrNil(in.ProgramSnapshot),
			ContactPhone:        stringPtrOrNil(in.ContactPhone),
		})
	}
	var adminID *uuid.UUID
	if a, ok := auth.FromContext(ctx); ok {
		id := a.UserID
		adminID = &id
	}
	created, err := s.uc.CreateLotterySession(ctx, &lotbiz.LotterySession{
		EventID:             eventID,
		EventName:           req.EventName,
		Source:              req.Source,
		StartAt:             lotteryTimeOrNil(req.StartAt),
		EndAt:               lotteryTimeOrNil(req.EndAt),
		RemindBeforeMinutes: int(req.RemindBeforeMinutes),
		SMSRemindTemplate:   stringPtrOrNil(req.SmsRemindTemplate),
		SMSResultTemplate:   stringPtrOrNil(req.SmsResultTemplate),
		CompetitionTime:     stringPtrOrNil(req.CompetitionTime),
		CompetitionVenue:    stringPtrOrNil(req.CompetitionVenue),
		CreatedByAdminID:    adminID,
		Groups:              groups,
		Entries:             entries,
	})
	if err != nil {
		return nil, err
	}
	return convertLotterySession(created), nil
}

// UpdateLotterySessionSettings 实现修改抽签设置。
func (s *LotterySessionService) UpdateLotterySessionSettings(ctx context.Context, req *lotteryv1.UpdateLotterySessionSettingsRequest) (*lotteryv1.LotterySession, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseLotterySessionID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdateLotterySessionSettings(ctx, &lotbiz.LotterySession{
		ID:                  id,
		StartAt:             lotteryTimeOrNil(req.StartAt),
		EndAt:               lotteryTimeOrNil(req.EndAt),
		RemindBeforeMinutes: int(req.RemindBeforeMinutes),
		SMSRemindTemplate:   stringPtrOrNil(req.SmsRemindTemplate),
		SMSResultTemplate:   stringPtrOrNil(req.SmsResultTemplate),
		CompetitionTime:     stringPtrOrNil(req.CompetitionTime),
		CompetitionVenue:    stringPtrOrNil(req.CompetitionVenue),
	})
	if err != nil {
		return nil, err
	}
	return convertLotterySession(updated), nil
}

// DeleteLotterySession 实现删除抽签会话。
func (s *LotterySessionService) DeleteLotterySession(ctx context.Context, req *lotteryv1.DeleteLotterySessionRequest) (*emptypb.Empty, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseLotterySessionID(req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.uc.DeleteLotterySession(ctx, id); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// DrawLotteryEntry 实现手动/指定分组抽签。
func (s *LotterySessionService) DrawLotteryEntry(ctx context.Context, req *lotteryv1.DrawLotteryEntryRequest) (*lotteryv1.LotteryEntry, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	sessionID, err := parseLotterySessionID(req.Id)
	if err != nil {
		return nil, err
	}
	entryID, err := parseLotteryEntryID(req.EntryId)
	if err != nil {
		return nil, err
	}
	var letter *string
	if req.GroupLetter != "" {
		v := req.GroupLetter
		letter = &v
	}
	userID, err := parseOptionalLotteryUUID(req.DrawnByUserId, "drawn_by_user_id")
	if err != nil {
		return nil, err
	}
	identityID, err := parseOptionalLotteryUUID(req.DrawnByIdentityId, "drawn_by_identity_id")
	if err != nil {
		return nil, err
	}
	entry, err := s.uc.DrawEntry(ctx, sessionID, entryID, letter, userID, identityID)
	if err != nil {
		return nil, err
	}
	return convertLotteryEntry(entry), nil
}

// AutoDrawLotterySession 实现自动分配全部未抽条目。
func (s *LotterySessionService) AutoDrawLotterySession(ctx context.Context, req *lotteryv1.AutoDrawLotterySessionRequest) (*lotteryv1.LotterySession, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseLotterySessionID(req.Id)
	if err != nil {
		return nil, err
	}
	if _, err := s.uc.AutoDraw(ctx, id); err != nil {
		return nil, err
	}
	session, err := s.uc.GetLotterySession(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertLotterySession(session), nil
}
