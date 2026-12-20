package institution

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	kratoserrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	wechatofficialbiz "github.com/welcomemonth/uwum-elite/internal/biz/wechatofficial"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
)

// 机构微信授权用途（保存在一次性 state 元数据中）。
const (
	WechatPurposeLogin  = "login"
	WechatPurposeBind   = "bind"
	WechatPurposePayout = "payout"
)

const (
	defaultWechatOAuthStateTTL  = 10 * time.Minute
	defaultWechatLoginTicketTTL = 2 * time.Minute
	wechatAuthTargetType        = "institution_wechat_auth"
)

var (
	// ErrInstitutionWechatNotConfigured 表示微信公众号 OAuth 未配置。
	ErrInstitutionWechatNotConfigured = kratoserrors.ServiceUnavailable(
		institutionv1.ErrorReason_INSTITUTION_WECHAT_NOT_CONFIGURED.String(), "微信公众号授权未配置",
	)
	// ErrInstitutionWechatStateInvalid 表示 OAuth state 无效或已过期。
	ErrInstitutionWechatStateInvalid = kratoserrors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_WECHAT_STATE_INVALID.String(), "微信授权已失效，请重新发起",
	)
	// ErrInstitutionWechatCodeInvalid 表示授权 code 无效或已使用。
	ErrInstitutionWechatCodeInvalid = kratoserrors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_WECHAT_CODE_INVALID.String(), "微信授权 code 无效或已使用",
	)
	// ErrInstitutionWechatNotBound 表示该微信尚未绑定机构账号。
	ErrInstitutionWechatNotBound = kratoserrors.NotFound(
		institutionv1.ErrorReason_INSTITUTION_WECHAT_NOT_BOUND.String(), "该微信尚未绑定机构账号，请先使用手机号密码登录后绑定",
	)
	// ErrInstitutionWechatAlreadyBound 表示该微信已绑定其他机构账号。
	ErrInstitutionWechatAlreadyBound = kratoserrors.Conflict(
		institutionv1.ErrorReason_INSTITUTION_WECHAT_ALREADY_BOUND.String(), "该微信已绑定其他机构账号",
	)
	// ErrInstitutionWechatTicketInvalid 表示微信登录一次性票据无效或已过期。
	ErrInstitutionWechatTicketInvalid = kratoserrors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_WECHAT_TICKET_INVALID.String(), "登录票据无效或已过期，请重新登录",
	)
	// ErrInstitutionWechatAuthNotFound 表示微信收款授权记录不存在。
	ErrInstitutionWechatAuthNotFound = kratoserrors.NotFound(
		institutionv1.ErrorReason_INSTITUTION_WECHAT_AUTH_NOT_FOUND.String(), "微信授权记录不存在，请重新授权",
	)
)

// InstitutionWechatAuth 是机构已授权的微信收款账号 DO。
type InstitutionWechatAuth struct {
	ID            uuid.UUID
	InstitutionID uuid.UUID
	AccountID     uuid.UUID
	AppID         string
	OpenID        string
	UnionID       *string
	Nickname      *string
	AvatarURL     *string
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// InstitutionWechatAuthRepo 是机构微信收款授权仓储接口。
type InstitutionWechatAuthRepo interface {
	ListByInstitution(ctx context.Context, institutionID uuid.UUID) ([]*InstitutionWechatAuth, error)
	FindByID(ctx context.Context, id uuid.UUID) (*InstitutionWechatAuth, error)
	Upsert(ctx context.Context, in *InstitutionWechatAuth) (*InstitutionWechatAuth, error)
}

// WechatOAuthOptions 是机构微信 OAuth 运行配置。
type WechatOAuthOptions struct {
	// BaseURL 是门户端访问地址（无尾斜杠），用于拼装回调与回跳地址。
	BaseURL   string
	Now       func() time.Time
	StateTTL  time.Duration
	TicketTTL time.Duration
}

type wechatOAuthState struct {
	Purpose       string
	InstitutionID uuid.UUID
	AccountID     uuid.UUID
	RedirectPath  string
	QR            bool
	ExpiresAt     time.Time
}

type wechatOAuthStateStore struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]wechatOAuthState
}

func newWechatOAuthStateStore(ttl time.Duration, now func() time.Time) *wechatOAuthStateStore {
	if ttl <= 0 {
		ttl = defaultWechatOAuthStateTTL
	}
	if now == nil {
		now = time.Now
	}
	return &wechatOAuthStateStore{ttl: ttl, now: now, entries: make(map[string]wechatOAuthState)}
}

func randomOpaqueToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (s *wechatOAuthStateStore) create(meta wechatOAuthState) (string, error) {
	token, err := randomOpaqueToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.entries {
		if !now.Before(v.ExpiresAt) {
			delete(s.entries, k)
		}
	}
	meta.ExpiresAt = now.Add(s.ttl)
	s.entries[token] = meta
	return token, nil
}

func (s *wechatOAuthStateStore) consume(token string) (wechatOAuthState, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return wechatOAuthState{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	meta, ok := s.entries[token]
	if !ok {
		return wechatOAuthState{}, false
	}
	delete(s.entries, token)
	if !s.now().Before(meta.ExpiresAt) {
		return wechatOAuthState{}, false
	}
	return meta, true
}

// 微信授权流程状态（用于二维码模式的轮询结果）。
const (
	WechatFlowStatusPending = "pending"
	WechatFlowStatusSuccess = "success"
	WechatFlowStatusError   = "error"

	defaultWechatFlowTTL = 15 * time.Minute
)

// WechatFlowResult 是二维码授权流程的当前状态。
type WechatFlowResult struct {
	Status    string
	Purpose   string
	Ticket    string
	ErrorCode string
}

// WechatCallbackOutcome 是公众号授权回调的处理结果。
type WechatCallbackOutcome struct {
	// QrMode 为 true 表示二维码模式，回调页面直接展示结果页而非跳转前端。
	QrMode      bool
	RedirectURL string
	Status      string
	ErrorCode   string
	Message     string
}

type wechatFlowEntry struct {
	Result    WechatFlowResult
	ExpiresAt time.Time
}

type wechatFlowStore struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]wechatFlowEntry
}

func newWechatFlowStore(ttl time.Duration, now func() time.Time) *wechatFlowStore {
	if ttl <= 0 {
		ttl = defaultWechatFlowTTL
	}
	if now == nil {
		now = time.Now
	}
	return &wechatFlowStore{ttl: ttl, now: now, entries: make(map[string]wechatFlowEntry)}
}

func (s *wechatFlowStore) cleanupLocked(now time.Time) {
	for k, v := range s.entries {
		if !now.Before(v.ExpiresAt) {
			delete(s.entries, k)
		}
	}
}

func (s *wechatFlowStore) markPending(state, purpose string) {
	if s == nil || strings.TrimSpace(state) == "" {
		return
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked(now)
	s.entries[state] = wechatFlowEntry{
		Result:    WechatFlowResult{Status: WechatFlowStatusPending, Purpose: purpose},
		ExpiresAt: now.Add(s.ttl),
	}
}

func (s *wechatFlowStore) complete(state string, result WechatFlowResult) {
	if s == nil || strings.TrimSpace(state) == "" {
		return
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked(now)
	s.entries[state] = wechatFlowEntry{
		Result:    result,
		ExpiresAt: now.Add(s.ttl),
	}
}

func (s *wechatFlowStore) get(state string) (WechatFlowResult, bool) {
	if s == nil {
		return WechatFlowResult{}, false
	}
	state = strings.TrimSpace(state)
	if state == "" {
		return WechatFlowResult{}, false
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked(now)
	entry, ok := s.entries[state]
	if !ok {
		return WechatFlowResult{}, false
	}
	return entry.Result, true
}

func wechatErrorText(code string) string {
	switch code {
	case "state_invalid":
		return "微信授权已失效，请返回电脑端重新发起"
	case "not_configured":
		return "微信公众号授权尚未配置"
	case "oauth_failed":
		return "微信授权失败，请返回电脑端重试"
	case "wechat_not_bound":
		return "该微信尚未绑定机构账号，请先在机构概览中绑定"
	case "account_unavailable":
		return "机构账号或所属机构状态异常"
	case "already_bound":
		return "该微信已绑定其他机构账号"
	case "login_failed":
		return "微信登录失败，请返回电脑端重试"
	case "bind_failed":
		return "绑定微信失败，请返回电脑端重试"
	case "authorize_failed":
		return "保存微信授权失败，请返回电脑端重试"
	default:
		return "微信授权失败，请返回电脑端重试"
	}
}

func wechatSuccessMessage(purpose string) string {
	switch purpose {
	case WechatPurposeLogin:
		return "微信登录已确认，请返回电脑端继续"
	case WechatPurposeBind:
		return "微信绑定成功，请返回电脑端继续"
	case WechatPurposePayout:
		return "微信收款账号授权成功，请返回电脑端继续"
	default:
		return "微信授权成功，请返回电脑端继续"
	}
}

type wechatLoginTicket struct {
	InstitutionID uuid.UUID
	AccountID     uuid.UUID
	ExpiresAt     time.Time
}

type wechatLoginTicketStore struct {
	mu      sync.Mutex
	ttl     time.Duration
	now     func() time.Time
	entries map[string]wechatLoginTicket
}

func newWechatLoginTicketStore(ttl time.Duration, now func() time.Time) *wechatLoginTicketStore {
	if ttl <= 0 {
		ttl = defaultWechatLoginTicketTTL
	}
	if now == nil {
		now = time.Now
	}
	return &wechatLoginTicketStore{ttl: ttl, now: now, entries: make(map[string]wechatLoginTicket)}
}

func (s *wechatLoginTicketStore) issue(institutionID, accountID uuid.UUID) (string, error) {
	ticket, err := randomOpaqueToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.entries {
		if !now.Before(v.ExpiresAt) {
			delete(s.entries, k)
		}
	}
	s.entries[ticket] = wechatLoginTicket{
		InstitutionID: institutionID,
		AccountID:     accountID,
		ExpiresAt:     now.Add(s.ttl),
	}
	return ticket, nil
}

func (s *wechatLoginTicketStore) consume(ticket string) (wechatLoginTicket, bool) {
	ticket = strings.TrimSpace(ticket)
	if ticket == "" {
		return wechatLoginTicket{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.entries[ticket]
	if !ok {
		return wechatLoginTicket{}, false
	}
	delete(s.entries, ticket)
	if !s.now().Before(v.ExpiresAt) {
		return wechatLoginTicket{}, false
	}
	return v, true
}

// InstitutionWechatUsecase 负责机构端微信公众号登录、绑定与收款账号授权。
type InstitutionWechatUsecase struct {
	accountRepo InstitutionAccountRepo
	instRepo    InstitutionRepo
	authRepo    InstitutionWechatAuthRepo
	accounts    *InstitutionAccountUsecase
	official    wechatofficialbiz.Provider
	options     WechatOAuthOptions
	states      *wechatOAuthStateStore
	tickets     *wechatLoginTicketStore
	flows       *wechatFlowStore
	recorder    audit.Recorder
}

// NewInstitutionWechatUsecase 创建机构微信授权用例。
func NewInstitutionWechatUsecase(
	accountRepo InstitutionAccountRepo,
	instRepo InstitutionRepo,
	authRepo InstitutionWechatAuthRepo,
	accounts *InstitutionAccountUsecase,
	official wechatofficialbiz.Provider,
	options WechatOAuthOptions,
	recorder audit.Recorder,
) *InstitutionWechatUsecase {
	options.BaseURL = strings.TrimRight(strings.TrimSpace(options.BaseURL), "/")
	now := options.Now
	if now == nil {
		now = time.Now
	}
	return &InstitutionWechatUsecase{
		accountRepo: accountRepo,
		instRepo:    instRepo,
		authRepo:    authRepo,
		accounts:    accounts,
		official:    official,
		options:     options,
		states:      newWechatOAuthStateStore(options.StateTTL, now),
		tickets:     newWechatLoginTicketStore(options.TicketTTL, now),
		flows:       newWechatFlowStore(defaultWechatFlowTTL, now),
		recorder:    recorder,
	}
}

func (uc *InstitutionWechatUsecase) configured() bool {
	return uc != nil && uc.official != nil && strings.TrimSpace(uc.official.AppID()) != ""
}

// CallbackURL 返回公众号授权回调地址。
func (uc *InstitutionWechatUsecase) CallbackURL() string {
	return uc.options.BaseURL + "/h5/institution/wechat/callback"
}

func normalizeWechatRedirectPath(raw string) string {
	path := strings.TrimSpace(raw)
	if idx := strings.IndexAny(path, "?#"); idx >= 0 {
		path = path[:idx]
	}
	if path == "" || !strings.HasPrefix(path, "/institution") || strings.HasPrefix(path, "//") ||
		strings.ContainsAny(path, "\r\n") {
		return "/institution/overview"
	}
	if path == "/institution/login" {
		return "/institution/overview"
	}
	return path
}

func (uc *InstitutionWechatUsecase) frontendURL(path string, query url.Values) string {
	if query != nil && len(query) > 0 {
		path = path + "?" + query.Encode()
	}
	return uc.options.BaseURL + path
}

func (uc *InstitutionWechatUsecase) buildAuthorizeURL(purpose string, institutionID, accountID uuid.UUID, redirectPath string, qr bool) (string, string, error) {
	if !uc.configured() {
		return "", "", ErrInstitutionWechatNotConfigured
	}
	state, err := uc.states.create(wechatOAuthState{
		Purpose:       purpose,
		InstitutionID: institutionID,
		AccountID:     accountID,
		RedirectPath:  normalizeWechatRedirectPath(redirectPath),
		QR:            qr,
	})
	if err != nil {
		return "", "", err
	}
	uc.flows.markPending(state, purpose)
	return uc.official.BuildAuthorizeURL(uc.CallbackURL(), state), state, nil
}

// StartLogin 发起微信公众号登录授权（无需登录）。
func (uc *InstitutionWechatUsecase) StartLogin(redirectPath string, qr bool) (string, string, error) {
	return uc.buildAuthorizeURL(WechatPurposeLogin, uuid.Nil, uuid.Nil, redirectPath, qr)
}

// StartBind 发起当前机构账号绑定微信公众号授权。
func (uc *InstitutionWechatUsecase) StartBind(ctx context.Context, institutionID, accountID uuid.UUID, redirectPath string, qr bool) (string, string, error) {
	if _, _, err := uc.accounts.Current(ctx, accountID, institutionID); err != nil {
		return "", "", err
	}
	return uc.buildAuthorizeURL(WechatPurposeBind, institutionID, accountID, redirectPath, qr)
}

// StartPayoutAuthorize 发起微信收款账号授权。
func (uc *InstitutionWechatUsecase) StartPayoutAuthorize(ctx context.Context, institutionID, accountID uuid.UUID, redirectPath string, qr bool) (string, string, error) {
	if _, _, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, accountID, institutionID); err != nil {
		return "", "", err
	}
	return uc.buildAuthorizeURL(WechatPurposePayout, institutionID, accountID, redirectPath, qr)
}

// HandleCallback 处理公众号授权回调。
// 微信内授权（redirect 模式）返回前端跳转地址；二维码模式返回结果页信息供回调页展示并写入轮询结果。
func (uc *InstitutionWechatUsecase) HandleCallback(ctx context.Context, code, state string) *WechatCallbackOutcome {
	meta, ok := uc.states.consume(state)
	if !ok {
		return &WechatCallbackOutcome{
			RedirectURL: uc.frontendURL("/institution/login", url.Values{"wx_error": {"state_invalid"}}),
			Status:      WechatFlowStatusError,
			ErrorCode:   "state_invalid",
			Message:     wechatErrorText("state_invalid"),
		}
	}
	failTarget := "/institution/login"
	if meta.Purpose != WechatPurposeLogin {
		failTarget = meta.RedirectPath
	}
	fail := func(code string) *WechatCallbackOutcome {
		uc.flows.complete(state, WechatFlowResult{
			Status:    WechatFlowStatusError,
			Purpose:   meta.Purpose,
			ErrorCode: code,
		})
		if meta.QR {
			return &WechatCallbackOutcome{
				QrMode:    true,
				Status:    WechatFlowStatusError,
				ErrorCode: code,
				Message:   wechatErrorText(code),
			}
		}
		return &WechatCallbackOutcome{
			RedirectURL: uc.frontendURL(failTarget, url.Values{"wx_error": {code}}),
			Status:      WechatFlowStatusError,
			ErrorCode:   code,
		}
	}
	success := func(redirectPath string, query url.Values, ticket string) *WechatCallbackOutcome {
		uc.flows.complete(state, WechatFlowResult{
			Status:  WechatFlowStatusSuccess,
			Purpose: meta.Purpose,
			Ticket:  ticket,
		})
		if meta.QR {
			return &WechatCallbackOutcome{
				QrMode:  true,
				Status:  WechatFlowStatusSuccess,
				Message: wechatSuccessMessage(meta.Purpose),
			}
		}
		return &WechatCallbackOutcome{
			RedirectURL: uc.frontendURL(redirectPath, query),
			Status:      WechatFlowStatusSuccess,
		}
	}
	if !uc.configured() {
		return fail("not_configured")
	}
	profile, err := uc.official.ExchangeCode(ctx, strings.TrimSpace(code))
	if err != nil || profile == nil || strings.TrimSpace(profile.OpenID) == "" {
		return fail("oauth_failed")
	}
	appID := strings.TrimSpace(profile.AppID)
	if appID == "" {
		appID = strings.TrimSpace(uc.official.AppID())
	}
	openID := strings.TrimSpace(profile.OpenID)

	switch meta.Purpose {
	case WechatPurposeLogin:
		acct, err := uc.accountRepo.FindByWechat(ctx, appID, openID)
		if err != nil {
			return fail("wechat_not_bound")
		}
		_, _, err = uc.accounts.Current(ctx, acct.ID, acct.InstitutionID)
		if err != nil {
			return fail("account_unavailable")
		}
		ticket, err := uc.tickets.issue(acct.InstitutionID, acct.ID)
		if err != nil {
			return fail("login_failed")
		}
		return success("/institution/login", url.Values{
			"wx_ticket": {ticket},
			"redirect":  {meta.RedirectPath},
		}, ticket)
	case WechatPurposeBind:
		acct, _, err := uc.accounts.Current(ctx, meta.AccountID, meta.InstitutionID)
		if err != nil {
			return fail("account_unavailable")
		}
		existing, findErr := uc.accountRepo.FindByWechat(ctx, appID, openID)
		if findErr == nil && existing != nil && existing.ID != acct.ID {
			return fail("already_bound")
		}
		if findErr != nil && !errors.Is(findErr, ErrInstitutionAccountNotFound) {
			return fail("bind_failed")
		}
		binding := &WechatBinding{
			AppID:     appID,
			OpenID:    openID,
			UnionID:   conv.StringPtrOrNil(profile.UnionID),
			Nickname:  conv.StringPtrOrNil(profile.Nickname),
			AvatarURL: conv.StringPtrOrNil(profile.AvatarURL),
			BoundAt:   time.Now().UTC(),
		}
		if _, err := uc.accountRepo.UpdateWechatBinding(ctx, acct.ID, binding); err != nil {
			if errors.Is(err, ErrInstitutionWechatAlreadyBound) {
				return fail("already_bound")
			}
			return fail("bind_failed")
		}
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionInstitutionWechatBind, "institution_account", acct.ID.String(),
			map[string]any{
				"account_id":     acct.ID.String(),
				"institution_id": acct.InstitutionID.String(),
				"app_id":         appID,
				"openid_masked":  maskOpenID(openID),
			}))
		return success(meta.RedirectPath, url.Values{"wx_bind": {"success"}}, "")
	case WechatPurposePayout:
		acct, inst, err := uc.accounts.EnsureActiveAccountAndInstitution(ctx, meta.AccountID, meta.InstitutionID)
		if err != nil {
			return fail("account_unavailable")
		}
		saved, err := uc.authRepo.Upsert(ctx, &InstitutionWechatAuth{
			InstitutionID: inst.ID,
			AccountID:     acct.ID,
			AppID:         appID,
			OpenID:        openID,
			UnionID:       conv.StringPtrOrNil(profile.UnionID),
			Nickname:      conv.StringPtrOrNil(profile.Nickname),
			AvatarURL:     conv.StringPtrOrNil(profile.AvatarURL),
		})
		if err != nil {
			return fail("authorize_failed")
		}
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionInstitutionWechatPayoutAuthorize, wechatAuthTargetType, saved.ID.String(),
			map[string]any{
				"institution_id": inst.ID.String(),
				"account_id":     acct.ID.String(),
				"app_id":         appID,
				"openid_masked":  maskOpenID(openID),
			}))
		return success(meta.RedirectPath, url.Values{"wx_auth": {"success"}}, "")
	default:
		return fail("state_invalid")
	}
}

// PollFlow 查询二维码授权流程状态；未知或过期返回 false。
func (uc *InstitutionWechatUsecase) PollFlow(state string) (WechatFlowResult, bool) {
	return uc.flows.get(state)
}

// ExchangeLogin 用一次性票据兑换机构账号身份，并更新最近登录时间。
func (uc *InstitutionWechatUsecase) ExchangeLogin(ctx context.Context, ticket string) (*InstitutionAccount, *Institution, error) {
	t, ok := uc.tickets.consume(ticket)
	if !ok {
		return nil, nil, ErrInstitutionWechatTicketInvalid
	}
	acct, inst, err := uc.accounts.Current(ctx, t.AccountID, t.InstitutionID)
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	if err := uc.accountRepo.UpdateLastLogin(ctx, acct.ID, now); err == nil {
		acct.LastLoginAt = &now
	}
	uc.accounts.recordLogin(ctx, acct, acct.LoginPhone, true, "", map[string]any{
		"login_method":       "wechat",
		"institution_status": inst.Status,
	})
	return acct, inst, nil
}

// Unbind 解除当前机构账号绑定的微信。
func (uc *InstitutionWechatUsecase) Unbind(ctx context.Context, institutionID, accountID uuid.UUID) error {
	acct, _, err := uc.accounts.Current(ctx, accountID, institutionID)
	if err != nil {
		return err
	}
	if !acct.HasWechatBinding() {
		return nil
	}
	if _, err := uc.accountRepo.UpdateWechatBinding(ctx, acct.ID, nil); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionInstitutionWechatUnbind, "institution_account", acct.ID.String(),
		map[string]any{
			"account_id":     acct.ID.String(),
			"institution_id": acct.InstitutionID.String(),
		}))
	return nil
}

// ListAuthorizations 查询当前机构已授权的微信收款账号。
func (uc *InstitutionWechatUsecase) ListAuthorizations(ctx context.Context, institutionID, accountID uuid.UUID) ([]*InstitutionWechatAuth, error) {
	if _, _, err := uc.accounts.Current(ctx, accountID, institutionID); err != nil {
		return nil, err
	}
	return uc.authRepo.ListByInstitution(ctx, institutionID)
}

// ResolvePayoutAuthorization 解析机构微信收款授权记录，供收款账户引用。
func (uc *InstitutionWechatUsecase) ResolvePayoutAuthorization(ctx context.Context, institutionID uuid.UUID, authID string) (*InstitutionWechatAuth, error) {
	raw := strings.TrimSpace(authID)
	if raw == "" {
		return nil, ErrInstitutionWechatAuthNotFound
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, ErrInstitutionWechatAuthNotFound
	}
	auth, err := uc.authRepo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if auth.InstitutionID != institutionID {
		return nil, ErrInstitutionWechatAuthNotFound
	}
	if uc.configured() {
		if expected := strings.TrimSpace(uc.official.AppID()); expected != "" && auth.AppID != expected {
			return nil, ErrInstitutionWechatAuthNotFound
		}
	}
	return auth, nil
}

func maskOpenID(openid string) string {
	openid = strings.TrimSpace(openid)
	if len(openid) <= 8 {
		if openid == "" {
			return ""
		}
		return "****"
	}
	return openid[:4] + "****" + openid[len(openid)-4:]
}

// MaskWechatOpenID 对外暴露 openid 脱敏函数给服务层。
func MaskWechatOpenID(openid string) string { return maskOpenID(openid) }
