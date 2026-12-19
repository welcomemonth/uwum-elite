package service

import (
	"context"
	"strings"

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

// InstitutionBalanceService 是机构余额与流水后台管理的传输层适配器。
type InstitutionBalanceService struct {
	adminv1.UnimplementedInstitutionBalanceServiceServer

	uc *institutionbiz.BalanceUsecase
}

// NewInstitutionBalanceService 构造机构余额后台服务。
func NewInstitutionBalanceService(uc *institutionbiz.BalanceUsecase) *InstitutionBalanceService {
	return &InstitutionBalanceService{uc: uc}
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

// ListInstitutionBalanceLogs 查询机构余额流水，支持 AIP 过滤/排序/分页与便捷筛选参数。
func (s *InstitutionBalanceService) ListInstitutionBalanceLogs(
	ctx context.Context,
	req *institutionv1.ListInstitutionBalanceLogsRequest,
) (*institutionv1.InstitutionBalanceLogSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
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
		return nil, err
	}
	clauses := make([]string, 0, 5)
	if f := strings.TrimSpace(req.Filter); f != "" {
		clauses = append(clauses, "("+f+")")
	}
	if raw := strings.TrimSpace(req.InstitutionId); raw != "" {
		id, err := parseInstitutionID(raw)
		if err != nil {
			return nil, err
		}
		clauses = append(clauses, `institution_id = "`+id.String()+`"`)
	}
	if typ := strings.TrimSpace(req.Type); typ != "" {
		if !institutionbiz.ValidBalanceLogType(typ) {
			return nil, institutionbiz.ErrInvalidInstitutionBalanceParameter
		}
		clauses = append(clauses, `type = "`+typ+`"`)
	}
	if refType := strings.TrimSpace(req.RefType); refType != "" {
		if !institutionbiz.ValidBalanceRefType(refType) {
			return nil, institutionbiz.ErrInvalidInstitutionBalanceParameter
		}
		clauses = append(clauses, `ref_type = "`+refType+`"`)
	}
	if raw := strings.TrimSpace(req.RefId); raw != "" {
		id, err := conv.ParseUUIDOrErr(raw, institutionbiz.ErrInvalidInstitutionBalanceParameter)
		if err != nil {
			return nil, err
		}
		clauses = append(clauses, `ref_id = "`+id.String()+`"`)
	}
	filter, err := filtering.ParseFilterString(strings.Join(clauses, " AND "), declarations)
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
	list, err := s.uc.ListBalanceLogs(ctx,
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
	set := &institutionv1.InstitutionBalanceLogSet{
		Logs: make([]*institutionv1.InstitutionBalanceLog, 0, len(list)),
	}
	for _, l := range list {
		set.Logs = append(set.Logs, convertInstitutionBalanceLog(l))
	}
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
