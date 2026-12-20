package service

import (
	"context"
	"strings"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
	"go.einride.tech/aip/fieldmask"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// parsePayoutAccountID 将接口 ID 解析为 UUID，非法时返回领域错误。
func parsePayoutAccountID(raw string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(raw, institutionbiz.ErrInvalidInstitutionPayoutAccountID)
}

// convertInstitutionPayoutAccount 将收款账户 DO 转换为 DTO。
// 响应只返回脱敏后的收款字段，不回传 openid / 银行账号 / 姓名明文。
func convertInstitutionPayoutAccount(a *institutionbiz.InstitutionPayoutAccount) *institutionv1.InstitutionPayoutAccount {
	if a == nil {
		return nil
	}
	return &institutionv1.InstitutionPayoutAccount{
		Id:                a.ID.String(),
		InstitutionId:     a.InstitutionID.String(),
		Channel:           a.Channel,
		WxAppId:           conv.DerefString(a.WxAppID),
		WxOpenidMasked:    mask.OpenID(conv.DerefString(a.WxOpenID)),
		PayeeNameMasked:   mask.Name(a.PayeeName),
		BankName:          conv.DerefString(a.BankName),
		BankAccountMasked: mask.BankAccount(conv.DerefString(a.BankAccount)),
		BankHolderMasked:  mask.Name(conv.DerefString(a.BankHolder)),
		Verified:          a.Verified,
		IsDefault:         a.IsDefault,
		Status:            a.Status,
		CreatedAt:         timestamppb.New(a.CreatedAt),
		UpdatedAt:         timestamppb.New(a.UpdatedAt),
	}
}

// convertInstitutionPayoutAccountDO 将请求 DTO 解析为收款账户 DO（仅取收款字段）。
func convertInstitutionPayoutAccountDO(m *institutionv1.InstitutionPayoutAccount) *institutionbiz.InstitutionPayoutAccount {
	if m == nil {
		return &institutionbiz.InstitutionPayoutAccount{}
	}
	return &institutionbiz.InstitutionPayoutAccount{
		Channel:     m.Channel,
		WxAppID:     conv.StringPtrOrNil(m.WxAppId),
		WxOpenID:    conv.StringPtrOrNil(m.WxOpenid),
		PayeeName:   m.PayeeName,
		BankName:    conv.StringPtrOrNil(m.BankName),
		BankAccount: conv.StringPtrOrNil(m.BankAccount),
		BankHolder:  conv.StringPtrOrNil(m.BankHolder),
		IsDefault:   m.IsDefault,
	}
}

// parsePayoutAccountListRequest 解析 AIP 过滤、排序、分页参数。
func parsePayoutAccountListRequest(req *institutionv1.ListInstitutionPayoutAccountsRequest) ([]biz.ListOption, pagination.PageToken, error) {
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("channel", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("verified", filtering.TypeBool),
		filtering.DeclareIdent("is_default", filtering.TypeBool),
		filtering.DeclareIdent("wx_app_id", filtering.TypeString),
		filtering.DeclareIdent("bank_name", filtering.TypeString),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
		filtering.DeclareIdent("updated_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, pagination.PageToken{}, err
	}
	filter, err := filtering.ParseFilter(req, declarations)
	if err != nil {
		return nil, pagination.PageToken{}, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, pagination.PageToken{}, err
	}
	orderBy, err := ordering.ParseOrderBy(req)
	if err != nil {
		return nil, pagination.PageToken{}, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	opts := []biz.ListOption{
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	}
	return opts, pageToken, nil
}

// InstitutionPayoutAccountService 是机构收款账户的传输层适配器。
// 同时承载机构端自助接口与后台查询/核验接口。
type InstitutionPayoutAccountService struct {
	adminv1.UnimplementedInstitutionPayoutAccountServiceServer

	uc     *institutionbiz.InstitutionPayoutAccountUsecase
	wechat *institutionbiz.InstitutionWechatUsecase
}

// NewInstitutionPayoutAccountService 构造机构收款账户服务。
func NewInstitutionPayoutAccountService(
	uc *institutionbiz.InstitutionPayoutAccountUsecase,
	wechat *institutionbiz.InstitutionWechatUsecase,
) *InstitutionPayoutAccountService {
	return &InstitutionPayoutAccountService{uc: uc, wechat: wechat}
}

// applyWechatAuthorization 将前端传入的微信收款授权 ID 解析为 AppID/OpenID。
func (s *InstitutionPayoutAccountService) applyWechatAuthorization(
	ctx context.Context,
	institutionID uuid.UUID,
	account *institutionbiz.InstitutionPayoutAccount,
	authID string,
) error {
	authID = strings.TrimSpace(authID)
	if authID == "" {
		return nil
	}
	if account == nil || account.Channel != institutionbiz.ChannelWxTransfer {
		return institutionbiz.ErrInvalidInstitutionPayoutAccountParameter
	}
	if s.wechat == nil {
		return institutionbiz.ErrInstitutionWechatNotConfigured
	}
	auth, err := s.wechat.ResolvePayoutAuthorization(ctx, institutionID, authID)
	if err != nil {
		return err
	}
	appID := auth.AppID
	openID := auth.OpenID
	account.WxAppID = &appID
	account.WxOpenID = &openID
	return nil
}

// ListMyInstitutionPayoutAccounts 机构端查询本机构收款账户列表（pending 机构可读）。
func (s *InstitutionPayoutAccountService) ListMyInstitutionPayoutAccounts(
	ctx context.Context,
	req *institutionv1.ListInstitutionPayoutAccountsRequest,
) (*institutionv1.InstitutionPayoutAccountSet, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	opts, pageToken, err := parsePayoutAccountListRequest(req)
	if err != nil {
		return nil, err
	}
	list, err := s.uc.List(ctx, ia.AccountID, ia.InstitutionID, opts...)
	if err != nil {
		return nil, err
	}
	set := &institutionv1.InstitutionPayoutAccountSet{
		Accounts: make([]*institutionv1.InstitutionPayoutAccount, 0, len(list)),
	}
	for _, a := range list {
		set.Accounts = append(set.Accounts, convertInstitutionPayoutAccount(a))
	}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetMyInstitutionPayoutAccount 机构端查询本机构收款账户详情。
func (s *InstitutionPayoutAccountService) GetMyInstitutionPayoutAccount(
	ctx context.Context,
	req *institutionv1.GetInstitutionPayoutAccountRequest,
) (*institutionv1.InstitutionPayoutAccount, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parsePayoutAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	acct, err := s.uc.Get(ctx, ia.AccountID, ia.InstitutionID, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionPayoutAccount(acct), nil
}

// CreateMyInstitutionPayoutAccount 机构端创建收款账户（institution_id 取自 token）。
func (s *InstitutionPayoutAccountService) CreateMyInstitutionPayoutAccount(
	ctx context.Context,
	req *institutionv1.CreateInstitutionPayoutAccountRequest,
) (*institutionv1.InstitutionPayoutAccount, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if req.Account == nil {
		return nil, institutionbiz.ErrInvalidInstitutionPayoutAccountParameter
	}
	do := convertInstitutionPayoutAccountDO(req.Account)
	if err := s.applyWechatAuthorization(ctx, ia.InstitutionID, do, req.Account.WxAuthId); err != nil {
		return nil, err
	}
	created, err := s.uc.Create(ctx, ia.AccountID, ia.InstitutionID, do)
	if err != nil {
		return nil, err
	}
	return convertInstitutionPayoutAccount(created), nil
}

// UpdateMyInstitutionPayoutAccount 机构端更新收款账户（支持 fieldmask 局部更新）。
func (s *InstitutionPayoutAccountService) UpdateMyInstitutionPayoutAccount(
	ctx context.Context,
	req *institutionv1.UpdateInstitutionPayoutAccountRequest,
) (*institutionv1.InstitutionPayoutAccount, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parsePayoutAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	if req.Account == nil {
		return nil, institutionbiz.ErrInvalidInstitutionPayoutAccountParameter
	}
	existing, err := s.uc.GetForUpdate(ctx, ia.AccountID, ia.InstitutionID, id)
	if err != nil {
		return nil, err
	}
	// 用当前原始字段填充供 fieldmask 合并；响应视图不含明文，这里显式补回
	merged := convertInstitutionPayoutAccount(existing)
	merged.Channel = existing.Channel
	merged.WxAppId = conv.DerefString(existing.WxAppID)
	merged.WxOpenid = conv.DerefString(existing.WxOpenID)
	merged.PayeeName = existing.PayeeName
	merged.BankName = conv.DerefString(existing.BankName)
	merged.BankAccount = conv.DerefString(existing.BankAccount)
	merged.BankHolder = conv.DerefString(existing.BankHolder)
	if req.UpdateMask != nil && len(req.UpdateMask.Paths) > 0 {
		fieldmask.Update(req.UpdateMask, merged, req.Account)
	} else {
		merged = req.Account
	}
	do := convertInstitutionPayoutAccountDO(merged)
	if do.Channel == "" {
		do.Channel = existing.Channel
		if do.Channel == institutionbiz.ChannelWxTransfer {
			do.WxAppID = existing.WxAppID
			do.WxOpenID = existing.WxOpenID
		}
	}
	if err := s.applyWechatAuthorization(ctx, ia.InstitutionID, do, req.Account.WxAuthId); err != nil {
		return nil, err
	}
	updated, err := s.uc.Update(ctx, ia.AccountID, ia.InstitutionID, id, do)
	if err != nil {
		return nil, err
	}
	return convertInstitutionPayoutAccount(updated), nil
}

// DisableMyInstitutionPayoutAccount 机构端停用收款账户。
func (s *InstitutionPayoutAccountService) DisableMyInstitutionPayoutAccount(
	ctx context.Context,
	req *institutionv1.DisableInstitutionPayoutAccountRequest,
) (*institutionv1.InstitutionPayoutAccount, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parsePayoutAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.Disable(ctx, ia.AccountID, ia.InstitutionID, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionPayoutAccount(updated), nil
}

// SetDefaultMyInstitutionPayoutAccount 机构端设置默认收款账户。
func (s *InstitutionPayoutAccountService) SetDefaultMyInstitutionPayoutAccount(
	ctx context.Context,
	req *institutionv1.SetDefaultInstitutionPayoutAccountRequest,
) (*institutionv1.InstitutionPayoutAccount, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parsePayoutAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.SetDefault(ctx, ia.AccountID, ia.InstitutionID, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionPayoutAccount(updated), nil
}

// ListInstitutionPayoutAccounts 后台查询全部机构收款账户（仅 admin / super_admin）。
func (s *InstitutionPayoutAccountService) ListInstitutionPayoutAccounts(
	ctx context.Context,
	req *institutionv1.ListInstitutionPayoutAccountsRequest,
) (*institutionv1.InstitutionPayoutAccountSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	opts, pageToken, err := parsePayoutAccountListRequest(req)
	if err != nil {
		return nil, err
	}
	list, err := s.uc.ListAll(ctx, opts...)
	if err != nil {
		return nil, err
	}
	set := &institutionv1.InstitutionPayoutAccountSet{
		Accounts: make([]*institutionv1.InstitutionPayoutAccount, 0, len(list)),
	}
	for _, a := range list {
		set.Accounts = append(set.Accounts, convertInstitutionPayoutAccount(a))
	}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetInstitutionPayoutAccount 后台查询收款账户详情（仅 admin / super_admin）。
func (s *InstitutionPayoutAccountService) GetInstitutionPayoutAccount(
	ctx context.Context,
	req *institutionv1.GetInstitutionPayoutAccountRequest,
) (*institutionv1.InstitutionPayoutAccount, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePayoutAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	acct, err := s.uc.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionPayoutAccount(acct), nil
}

// VerifyInstitutionPayoutAccount 后台核验收款账户（verified true/false，写审计）。
func (s *InstitutionPayoutAccountService) VerifyInstitutionPayoutAccount(
	ctx context.Context,
	req *institutionv1.VerifyInstitutionPayoutAccountRequest,
) (*institutionv1.InstitutionPayoutAccount, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parsePayoutAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.Verify(ctx, id, req.Verified)
	if err != nil {
		return nil, err
	}
	return convertInstitutionPayoutAccount(updated), nil
}
