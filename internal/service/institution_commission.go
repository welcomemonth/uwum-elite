package service

import (
	"context"
	"strings"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertInstitutionCommission 将返点佣金 DO 转换为接口 DTO。
func convertInstitutionCommission(c *institutionbiz.InstitutionCommission) *institutionv1.InstitutionCommission {
	if c == nil {
		return nil
	}
	return &institutionv1.InstitutionCommission{
		Id:                 c.ID.String(),
		InstitutionId:      c.InstitutionID.String(),
		AttributionId:      c.AttributionID.String(),
		EventId:            c.EventID.String(),
		RegistrationId:     derefUUIDString(c.RegistrationID),
		OrderId:            c.OrderID.String(),
		OrderItemId:        c.OrderItemID.String(),
		PlayerNameSnapshot: conv.DerefString(c.PlayerNameSnapshot),
		BaseAmount:         c.BaseAmount,
		CommissionRate:     int32(c.CommissionRate),
		CommissionAmount:   c.CommissionAmount,
		ReversedAmount:     c.ReversedAmount,
		Status:             c.Status,
		SettledAt:          conv.TimestampOrNil(c.SettledAt),
		CanceledAt:         conv.TimestampOrNil(c.CanceledAt),
		CancelReason:       conv.DerefString(c.CancelReason),
		CreatedAt:          timestamppb.New(c.CreatedAt),
		UpdatedAt:          timestamppb.New(c.UpdatedAt),
	}
}

func parseInstitutionCommissionID(raw string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(raw, institutionbiz.ErrInvalidInstitutionCommissionID)
}

// InstitutionCommissionService 是返点佣金（机构端与后台）的传输层适配器。
type InstitutionCommissionService struct {
	adminv1.UnimplementedInstitutionCommissionServiceServer

	uc       *institutionbiz.CommissionUsecase
	accounts *institutionbiz.InstitutionAccountUsecase
}

// NewInstitutionCommissionService 构造返点佣金服务。
func NewInstitutionCommissionService(
	uc *institutionbiz.CommissionUsecase,
	accounts *institutionbiz.InstitutionAccountUsecase,
) *InstitutionCommissionService {
	return &InstitutionCommissionService{uc: uc, accounts: accounts}
}

// parseCommissionListOptions 解析佣金列表 AIP 过滤/排序/分页参数；
// forcedInstitutionID 非空时强制限定该机构（机构端 token 隔离）。
func parseCommissionListOptions(
	req *institutionv1.ListInstitutionCommissionsRequest,
	forcedInstitutionID *uuid.UUID,
) ([]biz.ListOption, pagination.PageToken, int, error) {
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("attribution_id", filtering.TypeString),
		filtering.DeclareIdent("event_id", filtering.TypeString),
		filtering.DeclareIdent("order_id", filtering.TypeString),
		filtering.DeclareIdent("order_item_id", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("updated_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, pagination.PageToken{}, 0, err
	}
	clauses := make([]string, 0, 5)
	if f := strings.TrimSpace(req.Filter); f != "" {
		clauses = append(clauses, "("+f+")")
	}
	if forcedInstitutionID != nil {
		clauses = append(clauses, `institution_id = "`+forcedInstitutionID.String()+`"`)
	} else if raw := strings.TrimSpace(req.InstitutionId); raw != "" {
		id, err := parseInstitutionID(raw)
		if err != nil {
			return nil, pagination.PageToken{}, 0, err
		}
		clauses = append(clauses, `institution_id = "`+id.String()+`"`)
	}
	if raw := strings.TrimSpace(req.EventId); raw != "" {
		id, err := parseEventID(raw)
		if err != nil {
			return nil, pagination.PageToken{}, 0, err
		}
		clauses = append(clauses, `event_id = "`+id.String()+`"`)
	}
	if raw := strings.TrimSpace(req.OrderId); raw != "" {
		id, err := parseOrderID(raw)
		if err != nil {
			return nil, pagination.PageToken{}, 0, err
		}
		clauses = append(clauses, `order_id = "`+id.String()+`"`)
	}
	if status := strings.TrimSpace(req.Status); status != "" {
		if !institutionbiz.ValidCommissionStatus(status) {
			return nil, pagination.PageToken{}, 0, institutionbiz.ErrInvalidInstitutionCommissionParameter
		}
		clauses = append(clauses, `status = "`+status+`"`)
	}
	var filter filtering.Filter
	if filterStr := strings.Join(clauses, " AND "); filterStr != "" {
		filter, err = filtering.ParseFilterString(filterStr, declarations)
		if err != nil {
			return nil, pagination.PageToken{}, 0, institutionbiz.ErrInvalidInstitutionCommissionParameter
		}
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, pagination.PageToken{}, 0, err
	}
	orderBy, err := ordering.ParseOrderBy(req)
	if err != nil {
		return nil, pagination.PageToken{}, 0, err
	}
	pageSize := int(req.PageSize)
	if pageSize <= 0 {
		pageSize = 20
	}
	opts := []biz.ListOption{
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(pageSize + 1),
		biz.ListOffset(int(pageToken.Offset)),
	}
	return opts, pageToken, pageSize, nil
}

func buildCommissionSet(list []*institutionbiz.InstitutionCommission) *institutionv1.InstitutionCommissionSet {
	set := &institutionv1.InstitutionCommissionSet{
		Commissions: make([]*institutionv1.InstitutionCommission, 0, len(list)),
	}
	for _, c := range list {
		set.Commissions = append(set.Commissions, convertInstitutionCommission(c))
	}
	return set
}

// ListMyInstitutionCommissions 机构端查询本机构佣金列表（强制按 token 机构隔离）。
func (s *InstitutionCommissionService) ListMyInstitutionCommissions(
	ctx context.Context,
	req *institutionv1.ListInstitutionCommissionsRequest,
) (*institutionv1.InstitutionCommissionSet, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.accounts.Current(ctx, ia.AccountID, ia.InstitutionID); err != nil {
		return nil, err
	}
	opts, pageToken, pageSize, err := parseCommissionListOptions(req, &ia.InstitutionID)
	if err != nil {
		return nil, err
	}
	list, err := s.uc.ListCommissions(ctx, opts...)
	if err != nil {
		return nil, err
	}
	hasMore := len(list) > pageSize
	if hasMore {
		list = list[:pageSize]
	}
	set := buildCommissionSet(list)
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetMyInstitutionCommission 机构端查询本机构佣金详情；跨机构统一返回 NotFound。
func (s *InstitutionCommissionService) GetMyInstitutionCommission(
	ctx context.Context,
	req *institutionv1.GetInstitutionCommissionRequest,
) (*institutionv1.InstitutionCommission, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.accounts.Current(ctx, ia.AccountID, ia.InstitutionID); err != nil {
		return nil, err
	}
	id, err := parseInstitutionCommissionID(req.Id)
	if err != nil {
		return nil, err
	}
	commission, err := s.uc.GetCommission(ctx, id)
	if err != nil {
		return nil, err
	}
	if commission.InstitutionID != ia.InstitutionID {
		return nil, institutionbiz.ErrInstitutionCommissionNotFound
	}
	return convertInstitutionCommission(commission), nil
}

// ListInstitutionCommissions 查询返点佣金列表，支持 AIP 过滤/排序/分页与便捷筛选参数。
func (s *InstitutionCommissionService) ListInstitutionCommissions(
	ctx context.Context,
	req *institutionv1.ListInstitutionCommissionsRequest,
) (*institutionv1.InstitutionCommissionSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	opts, pageToken, pageSize, err := parseCommissionListOptions(req, nil)
	if err != nil {
		return nil, err
	}
	list, err := s.uc.ListCommissions(ctx, opts...)
	if err != nil {
		return nil, err
	}
	hasMore := len(list) > pageSize
	if hasMore {
		list = list[:pageSize]
	}
	set := buildCommissionSet(list)
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetInstitutionCommission 查询返点佣金详情。
func (s *InstitutionCommissionService) GetInstitutionCommission(
	ctx context.Context,
	req *institutionv1.GetInstitutionCommissionRequest,
) (*institutionv1.InstitutionCommission, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionCommissionID(req.Id)
	if err != nil {
		return nil, err
	}
	commission, err := s.uc.GetCommission(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionCommission(commission), nil
}

// SettleInstitutionCommissions 触发佣金结算（后台手动调用 / 供调度入口复用）。
// 仅结算赛事状态与退款窗口均满足条件的 pending 佣金。
func (s *InstitutionCommissionService) SettleInstitutionCommissions(
	ctx context.Context,
	req *institutionv1.SettleInstitutionCommissionsRequest,
) (*institutionv1.SettleInstitutionCommissionsResponse, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	var eventID *uuid.UUID
	if raw := strings.TrimSpace(req.EventId); raw != "" {
		id, err := parseEventID(raw)
		if err != nil {
			return nil, err
		}
		eventID = &id
	}
	result, err := s.uc.SettleEligibleCommissions(ctx, eventID, auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return &institutionv1.SettleInstitutionCommissionsResponse{
		SettledCount:  int32(result.SettledCount),
		SettledAmount: result.SettledAmount,
	}, nil
}

// ReverseInstitutionCommission 后台手工冲正佣金（部分/全额），写余额流水与审计。
func (s *InstitutionCommissionService) ReverseInstitutionCommission(
	ctx context.Context,
	req *institutionv1.ReverseInstitutionCommissionRequest,
) (*institutionv1.InstitutionCommission, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionCommissionID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.ReverseCommission(ctx, &institutionbiz.ReverseCommissionInput{
		CommissionID:    id,
		Amount:          req.Amount,
		Reason:          req.Reason,
		IdempotencyKey:  req.IdempotencyKey,
		OperatorAdminID: auth.AdminID(ctx),
	})
	if err != nil {
		return nil, err
	}
	return convertInstitutionCommission(updated), nil
}

// AdjustInstitutionCommission 后台调整 pending 佣金总额，同步余额并写审计。
func (s *InstitutionCommissionService) AdjustInstitutionCommission(
	ctx context.Context,
	req *institutionv1.AdjustInstitutionCommissionRequest,
) (*institutionv1.InstitutionCommission, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionCommissionID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.AdjustCommissionAmount(ctx, &institutionbiz.AdjustCommissionAmountInput{
		CommissionID:     id,
		CommissionAmount: req.CommissionAmount,
		Reason:           req.Reason,
		IdempotencyKey:   req.IdempotencyKey,
		OperatorAdminID:  auth.AdminID(ctx),
	})
	if err != nil {
		return nil, err
	}
	return convertInstitutionCommission(updated), nil
}
