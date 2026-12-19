package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
	"go.einride.tech/aip/fieldmask"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// 机构端 token 有效期。
const institutionTokenTTL = 7 * 24 * time.Hour

// parseInstitutionAccountID 将接口 ID 解析为 UUID，非法时返回领域错误。
func parseInstitutionAccountID(raw string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(raw, institutionbiz.ErrInvalidInstitutionAccountID)
}

// convertInstitutionAccount 将机构账号 DO 转换为 DTO。
// 响应只返回脱敏手机号，不回传明文手机号、密码与密码哈希。
func convertInstitutionAccount(a *institutionbiz.InstitutionAccount) *institutionv1.InstitutionAccount {
	if a == nil {
		return nil
	}
	return &institutionv1.InstitutionAccount{
		Id:               a.ID.String(),
		InstitutionId:    a.InstitutionID.String(),
		LoginPhoneMasked: mask.Phone(a.LoginPhone),
		DisplayName:      conv.DerefString(a.DisplayName),
		Status:           a.Status,
		LastLoginAt:      conv.TimestampOrNil(a.LastLoginAt),
		CreatedAt:        timestamppb.New(a.CreatedAt),
		UpdatedAt:        timestamppb.New(a.UpdatedAt),
	}
}

// convertInstitutionAccountDO 将请求 DTO 解析为机构账号 DO；密码仅用于创建。
func convertInstitutionAccountDO(m *institutionv1.InstitutionAccount) *institutionbiz.InstitutionAccount {
	if m == nil {
		return &institutionbiz.InstitutionAccount{}
	}
	return &institutionbiz.InstitutionAccount{
		LoginPhone:  m.LoginPhone,
		Password:    m.Password,
		DisplayName: conv.StringPtrOrNil(m.DisplayName),
	}
}

// InstitutionAccountService 是机构账号管理与机构端独立登录的传输层适配器。
type InstitutionAccountService struct {
	adminv1.UnimplementedInstitutionAccountServiceServer

	uc *institutionbiz.InstitutionAccountUsecase
}

// NewInstitutionAccountService 构造机构账号服务。
func NewInstitutionAccountService(uc *institutionbiz.InstitutionAccountUsecase) *InstitutionAccountService {
	return &InstitutionAccountService{uc: uc}
}

// institutionAuthFromContext 提取当前请求的机构身份。
func institutionAuthFromContext(ctx context.Context) (*auth.InstitutionAuth, error) {
	if err := auth.RequireInstitution(ctx); err != nil {
		return nil, err
	}
	ia, ok := auth.InstitutionFromContext(ctx)
	if !ok {
		return nil, auth.ErrUnauthenticated
	}
	return ia, nil
}

// requireActiveInstitution 校验当前机构 token 对应的账号与机构均处于 active 状态。
// 供后续机构业务接口（收款账户、认领、提现等）统一拦截停用账号与 pending/disabled 机构。
func requireActiveInstitution(ctx context.Context, uc *institutionbiz.InstitutionAccountUsecase) (*institutionbiz.InstitutionAccount, *institutionbiz.Institution, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, nil, err
	}
	return uc.EnsureActiveAccountAndInstitution(ctx, ia.AccountID, ia.InstitutionID)
}

// Login 机构端独立登录：手机号 + 密码，成功后签发 aud=institution 的 Bearer token。
func (s *InstitutionAccountService) Login(ctx context.Context, req *institutionv1.InstitutionLoginRequest) (*institutionv1.InstitutionLoginResponse, error) {
	acct, inst, err := s.uc.Login(ctx, req.LoginPhone, req.Password)
	if err != nil {
		return nil, err
	}
	token, err := auth.GenerateInstitutionToken(acct.InstitutionID, acct.ID, time.Now().Add(institutionTokenTTL))
	if err != nil {
		return nil, err
	}
	return &institutionv1.InstitutionLoginResponse{
		Token:       token,
		ExpiresIn:   int64(institutionTokenTTL / time.Second),
		Account:     convertInstitutionAccount(acct),
		Institution: convertInstitution(inst),
	}, nil
}

// Logout 机构端登出：无状态 token 由客户端丢弃，服务端记录审计。
func (s *InstitutionAccountService) Logout(ctx context.Context, _ *emptypb.Empty) (*emptypb.Empty, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.uc.Logout(ctx, ia.AccountID, ia.InstitutionID); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// Current 返回当前登录机构账号与所属机构信息（pending 机构可查看）。
func (s *InstitutionAccountService) Current(ctx context.Context, _ *emptypb.Empty) (*institutionv1.InstitutionCurrentResponse, error) {
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	acct, inst, err := s.uc.Current(ctx, ia.AccountID, ia.InstitutionID)
	if err != nil {
		return nil, err
	}
	return &institutionv1.InstitutionCurrentResponse{
		Account:     convertInstitutionAccount(acct),
		Institution: convertInstitution(inst),
	}, nil
}

// ListInstitutionAccounts 后台查询机构账号列表（支持 AIP 过滤、排序、分页）。
func (s *InstitutionAccountService) ListInstitutionAccounts(ctx context.Context, req *institutionv1.ListInstitutionAccountsRequest) (*institutionv1.InstitutionAccountSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("login_phone", filtering.TypeString),
		filtering.DeclareIdent("display_name", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("last_login_at", filtering.TypeTimestamp),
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
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	accounts, err := s.uc.ListAccounts(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &institutionv1.InstitutionAccountSet{Accounts: make([]*institutionv1.InstitutionAccount, 0, len(accounts))}
	for _, acct := range accounts {
		set.Accounts = append(set.Accounts, convertInstitutionAccount(acct))
	}
	if len(accounts) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	return set, nil
}

// GetInstitutionAccount 后台查询机构账号详情。
func (s *InstitutionAccountService) GetInstitutionAccount(ctx context.Context, req *institutionv1.GetInstitutionAccountRequest) (*institutionv1.InstitutionAccount, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	acct, err := s.uc.GetAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionAccount(acct), nil
}

// CreateInstitutionAccount 后台创建机构账号。
func (s *InstitutionAccountService) CreateInstitutionAccount(ctx context.Context, req *institutionv1.CreateInstitutionAccountRequest) (*institutionv1.InstitutionAccount, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if req.Account == nil {
		return nil, institutionbiz.ErrInvalidInstitutionAccountParameter
	}
	institutionID, err := parseInstitutionID(req.Account.InstitutionId)
	if err != nil {
		return nil, err
	}
	do := convertInstitutionAccountDO(req.Account)
	do.InstitutionID = institutionID
	created, err := s.uc.CreateAccount(ctx, do)
	if err != nil {
		return nil, err
	}
	return convertInstitutionAccount(created), nil
}

// UpdateInstitutionAccount 后台更新机构账号（支持 fieldmask 局部更新显示名称/手机号）。
func (s *InstitutionAccountService) UpdateInstitutionAccount(ctx context.Context, req *institutionv1.UpdateInstitutionAccountRequest) (*institutionv1.InstitutionAccount, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	existing, err := s.uc.GetAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	// 仅用于局部更新合并：响应视图不回传明文手机号，这里显式补回以便合并保留
	merged := convertInstitutionAccount(existing)
	merged.LoginPhone = existing.LoginPhone
	if req.Account != nil {
		if req.UpdateMask != nil && len(req.UpdateMask.Paths) > 0 {
			fieldmask.Update(req.UpdateMask, merged, req.Account)
		} else {
			merged = req.Account
		}
	}
	do := convertInstitutionAccountDO(merged)
	do.ID = id
	do.InstitutionID = existing.InstitutionID
	updated, err := s.uc.UpdateAccount(ctx, do)
	if err != nil {
		return nil, err
	}
	return convertInstitutionAccount(updated), nil
}

// DisableInstitutionAccount 后台停用机构账号。
func (s *InstitutionAccountService) DisableInstitutionAccount(ctx context.Context, req *institutionv1.DisableInstitutionAccountRequest) (*institutionv1.InstitutionAccount, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.DisableAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionAccount(updated), nil
}

// EnableInstitutionAccount 后台启用机构账号。
func (s *InstitutionAccountService) EnableInstitutionAccount(ctx context.Context, req *institutionv1.EnableInstitutionAccountRequest) (*institutionv1.InstitutionAccount, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.EnableAccount(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertInstitutionAccount(updated), nil
}

// ResetInstitutionAccountPassword 后台重置机构账号密码。
func (s *InstitutionAccountService) ResetInstitutionAccountPassword(ctx context.Context, req *institutionv1.ResetInstitutionAccountPasswordRequest) (*emptypb.Empty, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseInstitutionAccountID(req.Id)
	if err != nil {
		return nil, err
	}
	if err := s.uc.ResetPassword(ctx, id, req.Password); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}
