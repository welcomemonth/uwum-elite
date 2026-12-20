package service

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"time"

	httpk "github.com/go-kratos/kratos/v3/transport/http"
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
		WechatBound:      a.HasWechatBinding(),
		WechatNickname:   conv.DerefString(a.WechatNickname),
		WechatAvatarUrl:  conv.DerefString(a.WechatAvatarURL),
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

	uc     *institutionbiz.InstitutionAccountUsecase
	wechat *institutionbiz.InstitutionWechatUsecase
}

// NewInstitutionAccountService 构造机构账号服务。
func NewInstitutionAccountService(
	uc *institutionbiz.InstitutionAccountUsecase,
	wechat *institutionbiz.InstitutionWechatUsecase,
) *InstitutionAccountService {
	return &InstitutionAccountService{uc: uc, wechat: wechat}
}

// buildInstitutionLoginResponse 签发机构 token 并组装登录响应。
func buildInstitutionLoginResponse(acct *institutionbiz.InstitutionAccount, inst *institutionbiz.Institution) (*institutionv1.InstitutionLoginResponse, error) {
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

// StartWechatLogin 发起机构端微信登录授权（公开接口，返回微信授权地址）。
func (s *InstitutionAccountService) StartWechatLogin(ctx context.Context, req *institutionv1.StartInstitutionWechatRequest) (*institutionv1.InstitutionWechatAuthorizeResponse, error) {
	if s.wechat == nil {
		return nil, institutionbiz.ErrInstitutionWechatNotConfigured
	}
	url, flowID, err := s.wechat.StartLogin(req.GetRedirectPath(), req.GetQr())
	if err != nil {
		return nil, err
	}
	return &institutionv1.InstitutionWechatAuthorizeResponse{AuthorizeUrl: url, FlowId: flowID}, nil
}

// WechatLoginExchange 用微信登录一次性票据兑换机构 token（公开接口）。
func (s *InstitutionAccountService) WechatLoginExchange(ctx context.Context, req *institutionv1.WechatLoginExchangeRequest) (*institutionv1.InstitutionLoginResponse, error) {
	if s.wechat == nil {
		return nil, institutionbiz.ErrInstitutionWechatNotConfigured
	}
	acct, inst, err := s.wechat.ExchangeLogin(ctx, req.GetTicket())
	if err != nil {
		return nil, err
	}
	return buildInstitutionLoginResponse(acct, inst)
}

// StartWechatBind 发起当前机构账号绑定微信授权。
func (s *InstitutionAccountService) StartWechatBind(ctx context.Context, req *institutionv1.StartInstitutionWechatRequest) (*institutionv1.InstitutionWechatAuthorizeResponse, error) {
	if s.wechat == nil {
		return nil, institutionbiz.ErrInstitutionWechatNotConfigured
	}
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	url, flowID, err := s.wechat.StartBind(ctx, ia.InstitutionID, ia.AccountID, req.GetRedirectPath(), req.GetQr())
	if err != nil {
		return nil, err
	}
	return &institutionv1.InstitutionWechatAuthorizeResponse{AuthorizeUrl: url, FlowId: flowID}, nil
}

// UnbindWechat 解除当前机构账号的微信绑定。
func (s *InstitutionAccountService) UnbindWechat(ctx context.Context, _ *institutionv1.UnbindInstitutionWechatRequest) (*emptypb.Empty, error) {
	if s.wechat == nil {
		return nil, institutionbiz.ErrInstitutionWechatNotConfigured
	}
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.wechat.Unbind(ctx, ia.InstitutionID, ia.AccountID); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// StartPayoutWechatAuthorize 发起微信收款账号授权。
func (s *InstitutionAccountService) StartPayoutWechatAuthorize(ctx context.Context, req *institutionv1.StartInstitutionWechatRequest) (*institutionv1.InstitutionWechatAuthorizeResponse, error) {
	if s.wechat == nil {
		return nil, institutionbiz.ErrInstitutionWechatNotConfigured
	}
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	url, flowID, err := s.wechat.StartPayoutAuthorize(ctx, ia.InstitutionID, ia.AccountID, req.GetRedirectPath(), req.GetQr())
	if err != nil {
		return nil, err
	}
	return &institutionv1.InstitutionWechatAuthorizeResponse{AuthorizeUrl: url, FlowId: flowID}, nil
}

// ListMyWechatAuthorizations 查询本机构已授权的微信收款账号。
func (s *InstitutionAccountService) ListMyWechatAuthorizations(ctx context.Context, _ *institutionv1.ListMyInstitutionWechatAuthorizationsRequest) (*institutionv1.InstitutionWechatAuthorizationSet, error) {
	if s.wechat == nil {
		return nil, institutionbiz.ErrInstitutionWechatNotConfigured
	}
	ia, err := institutionAuthFromContext(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.wechat.ListAuthorizations(ctx, ia.InstitutionID, ia.AccountID)
	if err != nil {
		return nil, err
	}
	set := &institutionv1.InstitutionWechatAuthorizationSet{
		Authorizations: make([]*institutionv1.InstitutionWechatAuthorization, 0, len(list)),
	}
	for _, item := range list {
		set.Authorizations = append(set.Authorizations, &institutionv1.InstitutionWechatAuthorization{
			Id:           item.ID.String(),
			AppId:        item.AppID,
			Nickname:     conv.DerefString(item.Nickname),
			AvatarUrl:    conv.DerefString(item.AvatarURL),
			OpenidMasked: mask.OpenID(item.OpenID),
			CreatedAt:    timestamppb.New(item.CreatedAt),
		})
	}
	return set, nil
}

// WechatOAuthCallbackHTTP 处理 GET /h5/institution/wechat/callback（免登录）：
// 校验 state、换取公众号资料、完成登录/绑定/收款授权；微信内直接 302 回跳前端，
// 二维码模式返回结果提示页，前端通过 /h5/institution/wechat/poll 轮询结果。
func (s *InstitutionAccountService) WechatOAuthCallbackHTTP(ctx httpk.Context) error {
	r := ctx.Request()
	w := ctx.Response()
	if s.wechat == nil {
		http.Error(w, "wechat oauth not configured", http.StatusServiceUnavailable)
		return nil
	}
	code := r.URL.Query().Get("code")
	state := r.URL.Query().Get("state")
	outcome := s.wechat.HandleCallback(r.Context(), code, state)
	if outcome == nil {
		http.Error(w, "invalid callback", http.StatusBadRequest)
		return nil
	}
	if outcome.ErrorCode != "" {
		slog.WarnContext(r.Context(), "机构微信授权失败",
			slog.String("event", "institution.wechat_oauth_failed"),
			slog.String("error", outcome.ErrorCode),
		)
	}
	if outcome.QrMode {
		renderWechatQrResultPage(w, outcome)
		return nil
	}
	redirectURL := outcome.RedirectURL
	if redirectURL == "" {
		redirectURL = "/institution/login?wx_error=oauth_failed"
	}
	w.Header().Set("Location", redirectURL)
	w.WriteHeader(http.StatusFound)
	return nil
}

// renderWechatQrResultPage 输出二维码扫码授权后的手机端提示页。
func renderWechatQrResultPage(w http.ResponseWriter, outcome *institutionbiz.WechatCallbackOutcome) {
	ok := outcome.Status == institutionbiz.WechatFlowStatusSuccess
	title := "授权失败"
	accent := "#5423e7"
	message := outcome.Message
	if ok {
		title = "授权成功"
		accent = "#ffc233"
		if message == "" {
			message = "请返回电脑端继续操作"
		}
	}
	if message == "" {
		message = "微信授权失败，请返回电脑端重试"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="zh-CN">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title>
<style>
body{margin:0;background:#f4f1e8;color:#121217;font-family:-apple-system,BlinkMacSystemFont,"PingFang SC","Microsoft YaHei",sans-serif}
.box{max-width:420px;margin:20vh auto 0;padding:28px 22px;border:2px solid #121217;background:#fffdf8;text-align:center}
.badge{display:inline-block;padding:4px 12px;border:2px solid #121217;background:%s;font-size:13px;font-weight:800}
h1{margin:14px 0 8px;font-size:22px}
p{margin:0;color:#6c6c89;font-size:14px;line-height:1.7}
</style></head>
<body><div class="box"><span class="badge">%s</span><h1>%s</h1><p>%s</p></div></body>
</html>`, html.EscapeString(title), accent, html.EscapeString(title), html.EscapeString(title), html.EscapeString(message))
}

// WechatOAuthPollHTTP 处理 GET /h5/institution/wechat/poll?state=...（免登录）：
// 返回二维码授权流程当前状态：pending / success / error / expired。
func (s *InstitutionAccountService) WechatOAuthPollHTTP(ctx httpk.Context) error {
	r := ctx.Request()
	w := ctx.Response()
	payload := map[string]string{"status": "expired", "purpose": "", "ticket": "", "error": ""}
	if s.wechat != nil {
		if res, ok := s.wechat.PollFlow(r.URL.Query().Get("state")); ok {
			payload["status"] = res.Status
			payload["purpose"] = res.Purpose
			payload["ticket"] = res.Ticket
			payload["error"] = res.ErrorCode
		}
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	return json.NewEncoder(w).Encode(payload)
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
	return buildInstitutionLoginResponse(acct, inst)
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
