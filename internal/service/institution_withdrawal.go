package service

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func parseWithdrawalID(raw string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(raw, institutionbiz.ErrInvalidInstitutionWithdrawalID)
}

// maskWithdrawalPayoutInfo 对 payout_info JSON 快照中的对公敏感字段脱敏。
func maskWithdrawalPayoutInfo(raw *string) string {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return ""
	}
	var info map[string]any
	if err := json.Unmarshal([]byte(*raw), &info); err != nil || info == nil {
		return ""
	}
	if v, ok := info["bank_account"].(string); ok {
		info["bank_account"] = mask.BankAccount(v)
	}
	if v, ok := info["bank_holder"].(string); ok {
		info["bank_holder"] = mask.Name(v)
	}
	out, err := json.Marshal(info)
	if err != nil {
		return ""
	}
	return string(out)
}

// convertInstitutionWithdrawal 将提现单 DO 转换为 DTO（敏感收款字段脱敏）。
func convertInstitutionWithdrawal(w *institutionbiz.InstitutionWithdrawal) *institutionv1.InstitutionWithdrawal {
	if w == nil {
		return nil
	}
	return &institutionv1.InstitutionWithdrawal{
		Id:                 w.ID.String(),
		WithdrawalNo:       w.WithdrawalNo,
		InstitutionId:      w.InstitutionID.String(),
		AccountId:          w.AccountID.String(),
		RequestId:          conv.DerefString(w.RequestID),
		Amount:             w.Amount,
		Fee:                w.Fee,
		ActualAmount:       w.ActualAmount,
		PayoutChannel:      w.PayoutChannel,
		PayoutOpenidMasked: mask.OpenID(conv.DerefString(w.PayoutOpenID)),
		PayoutNameMasked:   mask.Name(w.PayoutName),
		PayoutInfo:         maskWithdrawalPayoutInfo(w.PayoutInfo),
		Status:             w.Status,
		WxTransferNo:       w.WxTransferNo,
		WxTransferId:       conv.DerefString(w.WxTransferID),
		Attempts:           int32(w.Attempts),
		LastError:          conv.DerefString(w.LastError),
		ApprovedByAdminId:  derefUUIDString(w.ApprovedByAdminID),
		ApprovedAt:         conv.TimestampOrNil(w.ApprovedAt),
		PaidAt:             conv.TimestampOrNil(w.PaidAt),
		FailedAt:           conv.TimestampOrNil(w.FailedAt),
		RejectReason:       conv.DerefString(w.RejectReason),
		FailReason:         conv.DerefString(w.FailReason),
		Remark:             conv.DerefString(w.Remark),
		CreatedAt:          timestamppb.New(w.CreatedAt),
		UpdatedAt:          timestamppb.New(w.UpdatedAt),
	}
}

// parseWithdrawalListOptions 解析提现单 AIP 过滤/排序/分页参数；
// forcedInstitutionID 非空时强制限定该机构（机构端 token 隔离）。
func parseWithdrawalListOptions(
	req *institutionv1.ListInstitutionWithdrawalsRequest,
	forcedInstitutionID *uuid.UUID,
) ([]biz.ListOption, pagination.PageToken, int, error) {
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("withdrawal_no", filtering.TypeString),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("account_id", filtering.TypeString),
		filtering.DeclareIdent("request_id", filtering.TypeString),
		filtering.DeclareIdent("amount", filtering.TypeInt),
		filtering.DeclareIdent("fee", filtering.TypeInt),
		filtering.DeclareIdent("actual_amount", filtering.TypeInt),
		filtering.DeclareIdent("payout_channel", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("wx_transfer_no", filtering.TypeString),
		filtering.DeclareIdent("wx_transfer_id", filtering.TypeString),
		filtering.DeclareIdent("attempts", filtering.TypeInt),
		filtering.DeclareIdent("approved_by_admin_id", filtering.TypeString),
		filtering.DeclareIdent("paid_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("failed_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("updated_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, pagination.PageToken{}, 0, err
	}
	clauses := make([]string, 0, 4)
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
	if status := strings.TrimSpace(req.Status); status != "" {
		if !institutionbiz.ValidWithdrawalStatus(status) {
			return nil, pagination.PageToken{}, 0, institutionbiz.ErrInvalidInstitutionWithdrawalParameter
		}
		clauses = append(clauses, `status = "`+status+`"`)
	}
	var filter filtering.Filter
	if filterStr := strings.Join(clauses, " AND "); filterStr != "" {
		filter, err = filtering.ParseFilterString(filterStr, declarations)
		if err != nil {
			return nil, pagination.PageToken{}, 0, institutionbiz.ErrInvalidInstitutionWithdrawalParameter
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

// InstitutionWithdrawalService 是机构提现的传输层适配器。
type InstitutionWithdrawalService struct {
	adminv1.UnimplementedInstitutionWithdrawalServiceServer

	uc *institutionbiz.InstitutionWithdrawalUsecase
}

// NewInstitutionWithdrawalService 构造机构提现服务。
func NewInstitutionWithdrawalService(uc *institutionbiz.InstitutionWithdrawalUsecase) *InstitutionWithdrawalService {
	return &InstitutionWithdrawalService{uc: uc}
}

// CreateMyInstitutionWithdrawal 机构端提交提现申请（institution_id/account_id 取自 token）。
func (s *InstitutionWithdrawalService) CreateMyInstitutionWithdrawal(
	ctx context.Context,
	req *institutionv1.CreateInstitutionWithdrawalRequest,
) (*institutionv1.InstitutionWithdrawal, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	var payoutAccountID *uuid.UUID
	if raw := strings.TrimSpace(req.PayoutAccountId); raw != "" {
		id, err := conv.ParseUUIDOrErr(raw, institutionbiz.ErrInvalidInstitutionPayoutAccountID)
		if err != nil {
			return nil, err
		}
		payoutAccountID = &id
	}
	created, _, err := s.uc.Submit(ctx, &institutionbiz.CreateWithdrawalInput{
		InstitutionID:   ia.InstitutionID,
		AccountID:       ia.AccountID,
		Amount:          req.Amount,
		RequestID:       conv.StringPtrOrNil(req.RequestId),
		PayoutAccountID: payoutAccountID,
		Remark:          conv.StringPtrOrNil(req.Remark),
	})
	if err != nil {
		return nil, err
	}
	return convertInstitutionWithdrawal(created), nil
}

// ListMyInstitutionWithdrawals 机构端查询本机构提现单列表（强制按 token 机构隔离）。
func (s *InstitutionWithdrawalService) ListMyInstitutionWithdrawals(
	ctx context.Context,
	req *institutionv1.ListInstitutionWithdrawalsRequest,
) (*institutionv1.InstitutionWithdrawalSet, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	opts, pageToken, pageSize, err := parseWithdrawalListOptions(req, &ia.InstitutionID)
	if err != nil {
		return nil, err
	}
	list, err := s.uc.ListForInstitution(ctx, ia.AccountID, ia.InstitutionID, opts...)
	if err != nil {
		return nil, err
	}
	hasMore := len(list) > pageSize
	if hasMore {
		list = list[:pageSize]
	}
	set := &institutionv1.InstitutionWithdrawalSet{
		Withdrawals: make([]*institutionv1.InstitutionWithdrawal, 0, len(list)),
	}
	for _, w := range list {
		set.Withdrawals = append(set.Withdrawals, convertInstitutionWithdrawal(w))
	}
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetMyInstitutionWithdrawal 机构端查询本机构提现单详情。
func (s *InstitutionWithdrawalService) GetMyInstitutionWithdrawal(
	ctx context.Context,
	req *institutionv1.GetInstitutionWithdrawalRequest,
) (*institutionv1.InstitutionWithdrawal, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseWithdrawalID(req.Id)
	if err != nil {
		return nil, err
	}
	w, err := s.uc.GetForInstitution(ctx, ia.AccountID, ia.InstitutionID, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionWithdrawal(w), nil
}

// ListInstitutionWithdrawals 后台查询全部机构提现单（仅 admin / super_admin）。
func (s *InstitutionWithdrawalService) ListInstitutionWithdrawals(
	ctx context.Context,
	req *institutionv1.ListInstitutionWithdrawalsRequest,
) (*institutionv1.InstitutionWithdrawalSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	opts, pageToken, pageSize, err := parseWithdrawalListOptions(req, nil)
	if err != nil {
		return nil, err
	}
	list, err := s.uc.ListWithdrawals(ctx, opts...)
	if err != nil {
		return nil, err
	}
	hasMore := len(list) > pageSize
	if hasMore {
		list = list[:pageSize]
	}
	set := &institutionv1.InstitutionWithdrawalSet{
		Withdrawals: make([]*institutionv1.InstitutionWithdrawal, 0, len(list)),
	}
	for _, w := range list {
		set.Withdrawals = append(set.Withdrawals, convertInstitutionWithdrawal(w))
	}
	if hasMore {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetInstitutionWithdrawal 后台查询提现单详情。
func (s *InstitutionWithdrawalService) GetInstitutionWithdrawal(
	ctx context.Context,
	req *institutionv1.GetInstitutionWithdrawalRequest,
) (*institutionv1.InstitutionWithdrawal, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseWithdrawalID(req.Id)
	if err != nil {
		return nil, err
	}
	w, err := s.uc.GetWithdrawal(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionWithdrawal(w), nil
}

// ApproveInstitutionWithdrawal 后台同意提现申请。
func (s *InstitutionWithdrawalService) ApproveInstitutionWithdrawal(
	ctx context.Context,
	req *institutionv1.ApproveInstitutionWithdrawalRequest,
) (*institutionv1.InstitutionWithdrawal, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseWithdrawalID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.Approve(ctx, id, currentAdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertInstitutionWithdrawal(updated), nil
}

// RejectInstitutionWithdrawal 后台驳回提现申请并解冻资金。
func (s *InstitutionWithdrawalService) RejectInstitutionWithdrawal(
	ctx context.Context,
	req *institutionv1.RejectInstitutionWithdrawalRequest,
) (*institutionv1.InstitutionWithdrawal, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseWithdrawalID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.Reject(ctx, id, currentAdminID(ctx), req.RejectReason)
	if err != nil {
		return nil, err
	}
	return convertInstitutionWithdrawal(updated), nil
}

// PayInstitutionWithdrawal 后台打款（approved → paying → paid/failed）。
func (s *InstitutionWithdrawalService) PayInstitutionWithdrawal(
	ctx context.Context,
	req *institutionv1.PayInstitutionWithdrawalRequest,
) (*institutionv1.InstitutionWithdrawal, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseWithdrawalID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.Pay(ctx, id, currentAdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertInstitutionWithdrawal(updated), nil
}

// RetryInstitutionWithdrawal 后台重试打款（failed → paying → paid/failed，复用 wx_transfer_no）。
func (s *InstitutionWithdrawalService) RetryInstitutionWithdrawal(
	ctx context.Context,
	req *institutionv1.RetryInstitutionWithdrawalRequest,
) (*institutionv1.InstitutionWithdrawal, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseWithdrawalID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.Retry(ctx, id, currentAdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertInstitutionWithdrawal(updated), nil
}
