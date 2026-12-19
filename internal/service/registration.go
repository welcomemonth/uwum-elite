package service

import (
	"context"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	registrationv1 "github.com/welcomemonth/uwum-elite/api/registration/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertRegistration 将报名单领域模型 DO 转换为接口返回的 DTO。
func convertRegistration(r *regbiz.Registration) *registrationv1.Registration {
	out := &registrationv1.Registration{
		Id:          r.ID.String(),
		EventId:     r.EventID.String(),
		GroupId:     r.GroupID.String(),
		PlayerId:    r.PlayerID.String(),
		Level:       r.Level,
		DanceType:   r.DanceType,
		Status:      string(r.Status),
		Source:      r.Source,
		SubmittedAt: timestamppb.New(r.SubmittedAt),
		ConfirmedAt: eventTimestampOrNil(r.ConfirmedAt),
		CanceledAt:  eventTimestampOrNil(r.CanceledAt),
		WithdrawnAt: eventTimestampOrNil(r.WithdrawnAt),
		CreatedAt:   timestamppb.New(r.CreatedAt),
		UpdatedAt:   timestamppb.New(r.UpdatedAt),
	}
	if r.UserID != nil {
		out.UserId = r.UserID.String()
	}
	if r.ContactPhone != nil {
		out.ContactPhone = *r.ContactPhone
	}
	if r.CreatedByAdminID != nil {
		out.CreatedByAdminId = r.CreatedByAdminID.String()
	}
	return out
}

// parseRegistrationID 将接口报名单 ID 解析为 UUID，非法时返回领域错误。
func parseRegistrationID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, regbiz.ErrInvalidRegistrationID
	}
	return parsed, nil
}

// registrationServiceParamError 构造服务层参数校验错误。
func registrationServiceParamError(msg string) error {
	return errors.BadRequest(registrationv1.ErrorReason_INVALID_REGISTRATION_PARAMETER.String(), msg)
}

// RegistrationService 是后台报名单管理服务的传输层适配器。
type RegistrationService struct {
	adminv1.UnimplementedRegistrationServiceServer

	uc *regbiz.RegistrationUsecase
}

// NewRegistrationService 构造报名单后台服务。
func NewRegistrationService(uc *regbiz.RegistrationUsecase) *RegistrationService {
	return &RegistrationService{uc: uc}
}

// ListRegistrations 实现报名单列表查询，支持 AIP 过滤、排序、分页。
func (s *RegistrationService) ListRegistrations(ctx context.Context, req *registrationv1.ListRegistrationsRequest) (*registrationv1.RegistrationSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("event_id", filtering.TypeString),
		filtering.DeclareIdent("group_id", filtering.TypeString),
		filtering.DeclareIdent("player_id", filtering.TypeString),
		filtering.DeclareIdent("user_id", filtering.TypeString),
		filtering.DeclareIdent("level", filtering.TypeString),
		filtering.DeclareIdent("dance_type", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("source", filtering.TypeString),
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
	regs, err := s.uc.ListRegistrations(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &registrationv1.RegistrationSet{
		Registrations: make([]*registrationv1.Registration, 0, len(regs)),
	}
	if len(regs) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, r := range regs {
		set.Registrations = append(set.Registrations, convertRegistration(r))
	}
	return set, nil
}

// GetRegistration 实现报名单详情查询。
func (s *RegistrationService) GetRegistration(ctx context.Context, req *registrationv1.GetRegistrationRequest) (*registrationv1.Registration, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseRegistrationID(req.Id)
	if err != nil {
		return nil, err
	}
	reg, err := s.uc.GetRegistration(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertRegistration(reg), nil
}

// CreateRegistration 实现后台创建报名单（默认来源 manual）。
func (s *RegistrationService) CreateRegistration(ctx context.Context, req *registrationv1.CreateRegistrationRequest) (*registrationv1.Registration, error) {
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
	playerID, err := parsePlayerID(req.PlayerId)
	if err != nil {
		return nil, err
	}
	var userID *uuid.UUID
	if req.UserId != "" {
		parsed, err := parsePlayerID(req.UserId)
		if err != nil {
			return nil, registrationServiceParamError("user_id 必须是合法 UUID")
		}
		userID = &parsed
	}
	var contactPhone *string
	if req.ContactPhone != "" {
		phone := req.ContactPhone
		contactPhone = &phone
	}
	source := req.Source
	if source == "" {
		source = regbiz.SourceManual
	}
	var adminID *uuid.UUID
	if a, ok := auth.FromContext(ctx); ok {
		id := a.UserID
		adminID = &id
	}
	created, err := s.uc.CreateRegistration(ctx, &regbiz.Registration{
		EventID:          eventID,
		GroupID:          groupID,
		PlayerID:         playerID,
		UserID:           userID,
		ContactPhone:     contactPhone,
		Source:           source,
		CreatedByAdminID: adminID,
	})
	if err != nil {
		return nil, err
	}
	return convertRegistration(created), nil
}

// ConfirmRegistration 将待支付报名确认为已报名。
func (s *RegistrationService) ConfirmRegistration(ctx context.Context, req *registrationv1.ConfirmRegistrationRequest) (*registrationv1.Registration, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseRegistrationID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.ConfirmRegistration(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertRegistration(updated), nil
}

// CancelRegistration 取消报名并释放名额。
func (s *RegistrationService) CancelRegistration(ctx context.Context, req *registrationv1.CancelRegistrationRequest) (*registrationv1.RegistrationStatusResponse, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseRegistrationID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, released, err := s.uc.CancelRegistration(ctx, id)
	if err != nil {
		return nil, err
	}
	return &registrationv1.RegistrationStatusResponse{
		RegistrationId: updated.ID.String(),
		Status:         string(updated.Status),
		Released:       released,
	}, nil
}

// WithdrawRegistration 人工退赛并释放名额。
func (s *RegistrationService) WithdrawRegistration(ctx context.Context, req *registrationv1.WithdrawRegistrationRequest) (*registrationv1.RegistrationStatusResponse, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseRegistrationID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, released, err := s.uc.WithdrawRegistration(ctx, id)
	if err != nil {
		return nil, err
	}
	return &registrationv1.RegistrationStatusResponse{
		RegistrationId: updated.ID.String(),
		Status:         string(updated.Status),
		Released:       released,
	}, nil
}
