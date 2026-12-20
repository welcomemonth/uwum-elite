package service

import (
	"context"
	"sort"
	"strings"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
	"time"
)

// convertInstitutionStudentClaim 将认领申请 DO 转换为接口 DTO。
func convertInstitutionStudentClaim(c *institutionbiz.InstitutionStudentClaim) *institutionv1.InstitutionStudentClaim {
	if c == nil {
		return nil
	}
	return &institutionv1.InstitutionStudentClaim{
		Id:                 c.ID.String(),
		InstitutionId:      c.InstitutionID.String(),
		EventId:            c.EventID.String(),
		PlayerId:           c.PlayerID.String(),
		NameSnapshot:       c.NameSnapshot,
		Status:             c.Status,
		AppliedByAccountId: c.AppliedByAccountID.String(),
		ReviewedByAdminId:  derefUUIDString(c.ReviewedByAdminID),
		ReviewedAt:         conv.TimestampOrNil(c.ReviewedAt),
		RejectReason:       conv.DerefString(c.RejectReason),
		CreatedAt:          timestamppb.New(c.CreatedAt),
		UpdatedAt:          timestamppb.New(c.UpdatedAt),
	}
}

func parseInstitutionClaimID(raw string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(raw, institutionbiz.ErrInvalidInstitutionClaimID)
}

func buildInstitutionClaimSet(list []*institutionbiz.InstitutionStudentClaim) *institutionv1.InstitutionStudentClaimSet {
	set := &institutionv1.InstitutionStudentClaimSet{
		Claims: make([]*institutionv1.InstitutionStudentClaim, 0, len(list)),
	}
	for _, c := range list {
		set.Claims = append(set.Claims, convertInstitutionStudentClaim(c))
	}
	return set
}

// InstitutionClaimService 是机构申请学生与审核的传输层适配器。
// 机构端接口使用 /v1/institution/claims*（机构 Bearer）；后台接口使用 /v1/institution-claims*（admin/super_admin）。
type InstitutionClaimService struct {
	adminv1.UnimplementedInstitutionClaimServiceServer

	uc       *institutionbiz.InstitutionStudentClaimUsecase
	accounts *institutionbiz.InstitutionAccountUsecase
}

// NewInstitutionClaimService 构造认领申请服务。
func NewInstitutionClaimService(
	uc *institutionbiz.InstitutionStudentClaimUsecase,
	accounts *institutionbiz.InstitutionAccountUsecase,
) *InstitutionClaimService {
	return &InstitutionClaimService{uc: uc, accounts: accounts}
}

// ApplyInstitutionStudentClaim 机构端提交认领申请（机构 ID 与操作账号取自 token）。
func (s *InstitutionClaimService) ApplyInstitutionStudentClaim(
	ctx context.Context,
	req *institutionv1.ApplyInstitutionStudentClaimRequest,
) (*institutionv1.InstitutionStudentClaim, error) {
	acct, inst, err := requireActiveInstitution(ctx, s.accounts)
	if err != nil {
		return nil, err
	}
	eventID, err := parseEventID(req.EventId)
	if err != nil {
		return nil, err
	}
	created, err := s.uc.Apply(ctx, &institutionbiz.ApplyInstitutionStudentClaimInput{
		InstitutionID: inst.ID,
		AccountID:     acct.ID,
		EventID:       eventID,
		PlayerName:    req.PlayerName,
		IDCard:        req.IdCard,
		IDType:        req.IdType,
	})
	if err != nil {
		return nil, err
	}
	return convertInstitutionStudentClaim(created), nil
}

// CancelInstitutionStudentClaim 机构端取消本机构的 pending 申请。
func (s *InstitutionClaimService) CancelInstitutionStudentClaim(
	ctx context.Context,
	req *institutionv1.CancelInstitutionStudentClaimRequest,
) (*institutionv1.InstitutionStudentClaim, error) {
	acct, inst, err := requireActiveInstitution(ctx, s.accounts)
	if err != nil {
		return nil, err
	}
	claimID, err := parseInstitutionClaimID(req.Id)
	if err != nil {
		return nil, err
	}
	canceled, err := s.uc.Cancel(ctx, inst.ID, acct.ID, claimID)
	if err != nil {
		return nil, err
	}
	return convertInstitutionStudentClaim(canceled), nil
}

// ListInstitutionClaims 机构端分页查询本机构申请，可按状态与赛事过滤。
func (s *InstitutionClaimService) ListInstitutionClaims(
	ctx context.Context,
	req *institutionv1.ListInstitutionClaimsRequest,
) (*institutionv1.InstitutionStudentClaimSet, error) {
	acct, inst, err := requireActiveInstitution(ctx, s.accounts)
	if err != nil {
		return nil, err
	}
	var eventIDPtr *uuid.UUID
	if strings.TrimSpace(req.EventId) != "" {
		eventID, err := parseEventID(req.EventId)
		if err != nil {
			return nil, err
		}
		eventIDPtr = &eventID
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	// 多取一条判断是否还有下一页，避免最后一页仍返回 next_page_token
	list, err := s.uc.ListForInstitution(
		ctx, inst.ID, acct.ID, req.Status, eventIDPtr, int(pageSize)+1, int(pageToken.Offset),
	)
	if err != nil {
		return nil, err
	}
	hasMore := len(list) > int(pageSize)
	if hasMore {
		list = list[:pageSize]
	}
	set := buildInstitutionClaimSet(list)
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetInstitutionClaim 机构端查询本机构申请详情。
func (s *InstitutionClaimService) GetInstitutionClaim(
	ctx context.Context,
	req *institutionv1.GetInstitutionStudentClaimRequest,
) (*institutionv1.InstitutionStudentClaim, error) {
	acct, inst, err := requireActiveInstitution(ctx, s.accounts)
	if err != nil {
		return nil, err
	}
	claimID, err := parseInstitutionClaimID(req.Id)
	if err != nil {
		return nil, err
	}
	claim, err := s.uc.GetForInstitution(ctx, inst.ID, acct.ID, claimID)
	if err != nil {
		return nil, err
	}
	return convertInstitutionStudentClaim(claim), nil
}

// ListInstitutionClaimableEvents 机构端查询可认领的赛事列表（仅已结束赛事）。
func (s *InstitutionClaimService) ListInstitutionClaimableEvents(
	ctx context.Context,
	_ *institutionv1.ListInstitutionClaimableEventsRequest,
) (*institutionv1.InstitutionClaimableEventSet, error) {
	if _, _, err := requireActiveInstitution(ctx, s.accounts); err != nil {
		return nil, err
	}
	events, err := s.uc.ListClaimableEvents(ctx, 100)
	if err != nil {
		return nil, err
	}
	sort.Slice(events, func(i, j int) bool {
		ti := eventSortTime(events[i])
		tj := eventSortTime(events[j])
		if ti.Equal(tj) {
			return events[i].Name < events[j].Name
		}
		return ti.After(tj)
	})
	set := &institutionv1.InstitutionClaimableEventSet{
		Events: make([]*institutionv1.InstitutionClaimableEvent, 0, len(events)),
	}
	for _, e := range events {
		set.Events = append(set.Events, &institutionv1.InstitutionClaimableEvent{
			Id:        e.ID.String(),
			Name:      e.Name,
			EventDate: conv.TimestampOrNil(e.EventDate),
			StartAt:   conv.TimestampOrNil(e.Timeline.StartAt),
		})
	}
	return set, nil
}

func eventSortTime(e *eventbiz.Event) time.Time {
	if e == nil {
		return time.Time{}
	}
	if e.EventDate != nil {
		return *e.EventDate
	}
	if e.Timeline.StartAt != nil {
		return *e.Timeline.StartAt
	}
	return e.CreatedAt
}

// ListInstitutionStudentClaims 后台查询认领申请列表，支持 AIP 过滤、排序、分页。
func (s *InstitutionClaimService) ListInstitutionStudentClaims(
	ctx context.Context,
	req *institutionv1.ListInstitutionStudentClaimsRequest,
) (*institutionv1.InstitutionStudentClaimSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("event_id", filtering.TypeString),
		filtering.DeclareIdent("player_id", filtering.TypeString),
		filtering.DeclareIdent("name_snapshot", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("applied_by_account_id", filtering.TypeString),
		filtering.DeclareIdent("reviewed_by_admin_id", filtering.TypeString),
		filtering.DeclareIdent("reviewed_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("updated_at", filtering.TypeTimestamp),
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
	pageSize := req.PageSize
	if pageSize <= 0 {
		pageSize = 20
	}
	list, err := s.uc.ListAll(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(pageSize)+1),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	hasMore := len(list) > int(pageSize)
	if hasMore {
		list = list[:pageSize]
	}
	set := buildInstitutionClaimSet(list)
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetInstitutionStudentClaim 后台查询认领申请详情。
func (s *InstitutionClaimService) GetInstitutionStudentClaim(
	ctx context.Context,
	req *institutionv1.GetInstitutionStudentClaimRequest,
) (*institutionv1.InstitutionStudentClaim, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	claimID, err := parseInstitutionClaimID(req.Id)
	if err != nil {
		return nil, err
	}
	claim, err := s.uc.Get(ctx, claimID)
	if err != nil {
		return nil, err
	}
	return convertInstitutionStudentClaim(claim), nil
}

// ApproveInstitutionStudentClaim 后台审核通过认领申请（同事务写归属并补建佣金）。
func (s *InstitutionClaimService) ApproveInstitutionStudentClaim(
	ctx context.Context,
	req *institutionv1.ApproveInstitutionStudentClaimRequest,
) (*institutionv1.InstitutionStudentClaim, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	claimID, err := parseInstitutionClaimID(req.Id)
	if err != nil {
		return nil, err
	}
	approved, err := s.uc.Approve(ctx, claimID, auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertInstitutionStudentClaim(approved), nil
}

// RejectInstitutionStudentClaim 后台驳回认领申请。
func (s *InstitutionClaimService) RejectInstitutionStudentClaim(
	ctx context.Context,
	req *institutionv1.RejectInstitutionStudentClaimRequest,
) (*institutionv1.InstitutionStudentClaim, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	claimID, err := parseInstitutionClaimID(req.Id)
	if err != nil {
		return nil, err
	}
	rejected, err := s.uc.Reject(ctx, claimID, auth.AdminID(ctx), req.RejectReason)
	if err != nil {
		return nil, err
	}
	return convertInstitutionStudentClaim(rejected), nil
}
