package service

import (
	"context"
	"strings"

	"github.com/go-kratos/kratos/v3/errors"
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

// convertInstitutionBalance 将机构余额 DO 转换为接口 DTO。
func convertInstitutionBalance(b *institutionbiz.InstitutionBalance) *institutionv1.InstitutionBalance {
	if b == nil {
		return nil
	}
	return &institutionv1.InstitutionBalance{
		InstitutionId:     b.InstitutionID.String(),
		PendingAmount:     b.PendingAmount,
		AvailableAmount:   b.AvailableAmount,
		WithdrawingAmount: b.WithdrawingAmount,
		TotalEarned:       b.TotalEarned,
		TotalWithdrawn:    b.TotalWithdrawn,
		CreatedAt:         timestamppb.New(b.CreatedAt),
		UpdatedAt:         timestamppb.New(b.UpdatedAt),
	}
}

// convertInstitutionBalanceLog 将余额流水 DO 转换为接口 DTO。
func convertInstitutionBalanceLog(l *institutionbiz.InstitutionBalanceLog) *institutionv1.InstitutionBalanceLog {
	if l == nil {
		return nil
	}
	return &institutionv1.InstitutionBalanceLog{
		Id:                l.ID.String(),
		InstitutionId:     l.InstitutionID.String(),
		Type:              l.Type,
		Amount:            l.Amount,
		PendingBefore:     l.PendingBefore,
		PendingAfter:      l.PendingAfter,
		AvailableBefore:   l.AvailableBefore,
		AvailableAfter:    l.AvailableAfter,
		WithdrawingBefore: l.WithdrawingBefore,
		WithdrawingAfter:  l.WithdrawingAfter,
		RefType:           conv.DerefString(l.RefType),
		RefId:             derefUUIDString(l.RefID),
		IdempotencyKey:    l.IdempotencyKey,
		OperatorAdminId:   derefUUIDString(l.OperatorAdminID),
		Remark:            conv.DerefString(l.Remark),
		CreatedAt:         timestamppb.New(l.CreatedAt),
	}
}

// InstitutionBalanceService 是机构余额与流水（机构端与后台）的传输层适配器。
type InstitutionBalanceService struct {
	adminv1.UnimplementedInstitutionBalanceServiceServer

	uc       *institutionbiz.BalanceUsecase
	accounts *institutionbiz.InstitutionAccountUsecase
}

// NewInstitutionBalanceService 构造机构余额与流水服务。
func NewInstitutionBalanceService(
	uc *institutionbiz.BalanceUsecase,
	accounts *institutionbiz.InstitutionAccountUsecase,
) *InstitutionBalanceService {
	return &InstitutionBalanceService{uc: uc, accounts: accounts}
}

// GetMyInstitutionBalance 机构端查询本机构余额；尚未产生余额记录时返回零值余额。
func (s *InstitutionBalanceService) GetMyInstitutionBalance(
	ctx context.Context,
	_ *institutionv1.GetMyInstitutionBalanceRequest,
) (*institutionv1.InstitutionBalance, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.accounts.Current(ctx, ia.AccountID, ia.InstitutionID); err != nil {
		return nil, err
	}
	balance, err := s.uc.GetBalance(ctx, ia.InstitutionID)
	if err != nil {
		if errors.Is(err, institutionbiz.ErrInstitutionBalanceNotFound) {
			return &institutionv1.InstitutionBalance{InstitutionId: ia.InstitutionID.String()}, nil
		}
		return nil, err
	}
	return convertInstitutionBalance(balance), nil
}

// ListInstitutionBalances 查询机构余额列表，支持 AIP 过滤/排序/分页。
func (s *InstitutionBalanceService) ListInstitutionBalances(
	ctx context.Context,
	req *institutionv1.ListInstitutionBalancesRequest,
) (*institutionv1.InstitutionBalanceSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("pending_amount", filtering.TypeInt),
		filtering.DeclareIdent("available_amount", filtering.TypeInt),
		filtering.DeclareIdent("withdrawing_amount", filtering.TypeInt),
		filtering.DeclareIdent("total_earned", filtering.TypeInt),
		filtering.DeclareIdent("total_withdrawn", filtering.TypeInt),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("updated_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, err
	}
	filter, err := filtering.ParseFilter(req, declarations)
	if err != nil {
		return nil, institutionbiz.ErrInvalidInstitutionBalanceParameter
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
	list, err := s.uc.ListBalances(ctx,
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
	set := &institutionv1.InstitutionBalanceSet{
		Balances: make([]*institutionv1.InstitutionBalance, 0, len(list)),
	}
	for _, b := range list {
		set.Balances = append(set.Balances, convertInstitutionBalance(b))
	}
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetInstitutionBalance 查询指定机构的余额详情。
func (s *InstitutionBalanceService) GetInstitutionBalance(
	ctx context.Context,
	req *institutionv1.GetInstitutionBalanceRequest,
) (*institutionv1.InstitutionBalance, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionID(req.InstitutionId)
	if err != nil {
		return nil, err
	}
	balance, err := s.uc.GetBalance(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionBalance(balance), nil
}

// parseBalanceLogListOptions 解析余额流水列表 AIP 过滤/排序/分页参数；
// forcedInstitutionID 非空时强制限定该机构（机构端 token 隔离）。
func parseBalanceLogListOptions(
	req *institutionv1.ListInstitutionBalanceLogsRequest,
	forcedInstitutionID *uuid.UUID,
) ([]biz.ListOption, pagination.PageToken, int, error) {
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("type", filtering.TypeString),
		filtering.DeclareIdent("amount", filtering.TypeInt),
		filtering.DeclareIdent("pending_before", filtering.TypeInt),
		filtering.DeclareIdent("pending_after", filtering.TypeInt),
		filtering.DeclareIdent("available_before", filtering.TypeInt),
		filtering.DeclareIdent("available_after", filtering.TypeInt),
		filtering.DeclareIdent("withdrawing_before", filtering.TypeInt),
		filtering.DeclareIdent("withdrawing_after", filtering.TypeInt),
		filtering.DeclareIdent("ref_type", filtering.TypeString),
		filtering.DeclareIdent("ref_id", filtering.TypeString),
		filtering.DeclareIdent("idempotency_key", filtering.TypeString),
		filtering.DeclareIdent("operator_admin_id", filtering.TypeString),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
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
	if typ := strings.TrimSpace(req.Type); typ != "" {
		if !institutionbiz.ValidBalanceLogType(typ) {
			return nil, pagination.PageToken{}, 0, institutionbiz.ErrInvalidInstitutionBalanceParameter
		}
		clauses = append(clauses, `type = "`+typ+`"`)
	}
	if refType := strings.TrimSpace(req.RefType); refType != "" {
		if !institutionbiz.ValidBalanceRefType(refType) {
			return nil, pagination.PageToken{}, 0, institutionbiz.ErrInvalidInstitutionBalanceParameter
		}
		clauses = append(clauses, `ref_type = "`+refType+`"`)
	}
	if raw := strings.TrimSpace(req.RefId); raw != "" {
		id, err := conv.ParseUUIDOrErr(raw, institutionbiz.ErrInvalidInstitutionBalanceParameter)
		if err != nil {
			return nil, pagination.PageToken{}, 0, err
		}
		clauses = append(clauses, `ref_id = "`+id.String()+`"`)
	}
	var filter filtering.Filter
	if filterStr := strings.Join(clauses, " AND "); filterStr != "" {
		filter, err = filtering.ParseFilterString(filterStr, declarations)
		if err != nil {
			return nil, pagination.PageToken{}, 0, institutionbiz.ErrInvalidInstitutionBalanceParameter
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

func buildBalanceLogSet(list []*institutionbiz.InstitutionBalanceLog) *institutionv1.InstitutionBalanceLogSet {
	set := &institutionv1.InstitutionBalanceLogSet{
		Logs: make([]*institutionv1.InstitutionBalanceLog, 0, len(list)),
	}
	for _, l := range list {
		set.Logs = append(set.Logs, convertInstitutionBalanceLog(l))
	}
	return set
}

// ListMyInstitutionBalanceLogs 机构端查询本机构余额流水（强制按 token 机构隔离）。
func (s *InstitutionBalanceService) ListMyInstitutionBalanceLogs(
	ctx context.Context,
	req *institutionv1.ListInstitutionBalanceLogsRequest,
) (*institutionv1.InstitutionBalanceLogSet, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if _, _, err := s.accounts.Current(ctx, ia.AccountID, ia.InstitutionID); err != nil {
		return nil, err
	}
	opts, pageToken, pageSize, err := parseBalanceLogListOptions(req, &ia.InstitutionID)
	if err != nil {
		return nil, err
	}
	list, err := s.uc.ListBalanceLogs(ctx, opts...)
	if err != nil {
		return nil, err
	}
	hasMore := len(list) > pageSize
	if hasMore {
		list = list[:pageSize]
	}
	set := buildBalanceLogSet(list)
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// ListInstitutionBalanceLogs 查询机构余额流水，支持 AIP 过滤/排序/分页与便捷筛选参数。
func (s *InstitutionBalanceService) ListInstitutionBalanceLogs(
	ctx context.Context,
	req *institutionv1.ListInstitutionBalanceLogsRequest,
) (*institutionv1.InstitutionBalanceLogSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	opts, pageToken, pageSize, err := parseBalanceLogListOptions(req, nil)
	if err != nil {
		return nil, err
	}
	list, err := s.uc.ListBalanceLogs(ctx, opts...)
	if err != nil {
		return nil, err
	}
	hasMore := len(list) > pageSize
	if hasMore {
		list = list[:pageSize]
	}
	set := buildBalanceLogSet(list)
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// AdjustInstitutionBalance 后台手工调账并写审计日志。
func (s *InstitutionBalanceService) AdjustInstitutionBalance(
	ctx context.Context,
	req *institutionv1.AdjustInstitutionBalanceRequest,
) (*institutionv1.AdjustInstitutionBalanceResponse, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionID(req.InstitutionId)
	if err != nil {
		return nil, err
	}
	remark := strings.TrimSpace(req.Remark)
	var remarkPtr *string
	if remark != "" {
		remarkPtr = &remark
	}
	adminID := auth.AdminID(ctx)
	logEntry, balance, created, err := s.uc.AdjustBalance(ctx, &institutionbiz.BalanceRequest{
		InstitutionID:    id,
		Type:             institutionbiz.BalanceLogTypeAdjust,
		PendingDelta:     req.PendingDelta,
		AvailableDelta:   req.AvailableDelta,
		WithdrawingDelta: req.WithdrawingDelta,
		IdempotencyKey:   strings.TrimSpace(req.IdempotencyKey),
		OperatorAdminID:  adminID,
		Remark:           remarkPtr,
	})
	if err != nil {
		return nil, err
	}
	return &institutionv1.AdjustInstitutionBalanceResponse{
		Balance:          convertInstitutionBalance(balance),
		Log:              convertInstitutionBalanceLog(logEntry),
		IdempotentReplay: !created,
	}, nil
}
