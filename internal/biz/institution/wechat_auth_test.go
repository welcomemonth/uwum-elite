package institution

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	wechatofficialbiz "github.com/welcomemonth/uwum-elite/internal/biz/wechatofficial"
)

type fakeWechatOfficial struct {
	appID  string
	openID string
	union  string
	nick   string
	avatar string
}

func (f *fakeWechatOfficial) AppID() string { return f.appID }
func (f *fakeWechatOfficial) BuildAuthorizeURL(redirectURI, state string) string {
	q := url.Values{}
	q.Set("appid", f.appID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	return "https://open.weixin.qq.com/connect/oauth2/authorize?" + q.Encode()
}
func (f *fakeWechatOfficial) CreateState() (string, error) { return uuid.NewString(), nil }
func (f *fakeWechatOfficial) ConsumeState(string) bool     { return true }
func (f *fakeWechatOfficial) SignJSAPI(context.Context, string) (*wechatofficialbiz.JSAPIConfig, error) {
	return &wechatofficialbiz.JSAPIConfig{}, nil
}
func (f *fakeWechatOfficial) ExchangeCode(context.Context, string) (*wechatofficialbiz.Profile, error) {
	return &wechatofficialbiz.Profile{
		AppID:     f.appID,
		OpenID:    f.openID,
		UnionID:   f.union,
		Nickname:  f.nick,
		AvatarURL: f.avatar,
	}, nil
}

type fakeWechatAuthRepo struct {
	items map[uuid.UUID]*InstitutionWechatAuth
}

func newFakeWechatAuthRepo() *fakeWechatAuthRepo {
	return &fakeWechatAuthRepo{items: make(map[uuid.UUID]*InstitutionWechatAuth)}
}

func (r *fakeWechatAuthRepo) ListByInstitution(_ context.Context, institutionID uuid.UUID) ([]*InstitutionWechatAuth, error) {
	out := make([]*InstitutionWechatAuth, 0)
	for _, item := range r.items {
		if item.InstitutionID == institutionID {
			cp := *item
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *fakeWechatAuthRepo) FindByID(_ context.Context, id uuid.UUID) (*InstitutionWechatAuth, error) {
	item, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionWechatAuthNotFound
	}
	cp := *item
	return &cp, nil
}

func (r *fakeWechatAuthRepo) Upsert(_ context.Context, in *InstitutionWechatAuth) (*InstitutionWechatAuth, error) {
	for id, item := range r.items {
		if item.InstitutionID == in.InstitutionID && item.AppID == in.AppID && item.OpenID == in.OpenID {
			cp := *in
			cp.ID = id
			r.items[id] = &cp
			return &cp, nil
		}
	}
	cp := *in
	if cp.ID == uuid.Nil {
		cp.ID = uuid.New()
	}
	cp.CreatedAt = time.Now().UTC()
	cp.UpdatedAt = cp.CreatedAt
	r.items[cp.ID] = &cp
	return &cp, nil
}

func newWechatFixture(t *testing.T) (*InstitutionWechatUsecase, *fakeAccountRepo, *Institution, *InstitutionAccount, *Institution) {
	t.Helper()
	instRepo := newFakeRepo()
	inst := instRepo.seed(&Institution{Name: "机构甲", Status: StatusActive})
	other := instRepo.seed(&Institution{Name: "机构乙", Status: StatusActive})
	acctRepo := newFakeAccountRepo()
	acct := acctRepo.seed(&InstitutionAccount{
		InstitutionID: inst.ID,
		LoginPhone:    "13800138010",
		PasswordHash:  "x",
		Status:        AccountStatusActive,
	})
	accountUC := NewInstitutionAccountUsecase(acctRepo, instRepo, nil)
	official := &fakeWechatOfficial{
		appID:  "wx-official-app",
		openID: "oOpenID1234567890",
		union:  "uUnion1",
		nick:   "机构操作员",
		avatar: "https://example.com/avatar.png",
	}
	uc := NewInstitutionWechatUsecase(acctRepo, instRepo, newFakeWechatAuthRepo(), accountUC, official, WechatOAuthOptions{
		BaseURL: "http://localhost:5174",
	}, &recordingRecorder{})
	return uc, acctRepo, inst, acct, other
}

func stateFromAuthorizeURL(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("解析授权地址失败: %v", err)
	}
	state := u.Query().Get("state")
	if state == "" {
		t.Fatalf("授权地址缺少 state: %s", raw)
	}
	return state
}

func TestInstitutionWechatBindAndLoginFlow(t *testing.T) {
	ctx := context.Background()
	uc, acctRepo, inst, acct, _ := newWechatFixture(t)

	// 1. 绑定微信
	authURL, _, err := uc.StartBind(ctx, inst.ID, acct.ID, "/institution/overview", false)
	if err != nil {
		t.Fatalf("发起绑定失败: %v", err)
	}
	outcome := uc.HandleCallback(ctx, "code", stateFromAuthorizeURL(t, authURL))
	redirect := outcome.RedirectURL
	if !strings.Contains(redirect, "/institution/overview?wx_bind=success") {
		t.Fatalf("绑定回跳异常: %s", redirect)
	}
	bound, err := acctRepo.FindByID(ctx, acct.ID)
	if err != nil {
		t.Fatalf("查询账号失败: %v", err)
	}
	if !bound.HasWechatBinding() || bound.WechatNickname == nil || *bound.WechatNickname != "机构操作员" {
		t.Fatalf("微信绑定信息未落库: %+v", bound)
	}

	// 2. 微信登录：回调签发一次性票据，兑换后再次使用应失败
	loginURL, _, err := uc.StartLogin("/institution/overview", false)
	if err != nil {
		t.Fatalf("发起微信登录失败: %v", err)
	}
	loginRedirect := uc.HandleCallback(ctx, "code", stateFromAuthorizeURL(t, loginURL)).RedirectURL
	parsed, err := url.Parse(loginRedirect)
	if err != nil {
		t.Fatalf("解析登录回跳失败: %v", err)
	}
	ticket := parsed.Query().Get("wx_ticket")
	if ticket == "" {
		t.Fatalf("登录回跳缺少 wx_ticket: %s", loginRedirect)
	}
	gotAccount, gotInst, err := uc.ExchangeLogin(ctx, ticket)
	if err != nil {
		t.Fatalf("兑换微信登录票据失败: %v", err)
	}
	if gotAccount.ID != acct.ID || gotInst.ID != inst.ID {
		t.Fatalf("微信登录身份异常: account=%s inst=%s", gotAccount.ID, gotInst.ID)
	}
	if _, _, err := uc.ExchangeLogin(ctx, ticket); !errors.Is(err, ErrInstitutionWechatTicketInvalid) {
		t.Fatalf("票据应一次性使用，实际 err=%v", err)
	}

	// 3. 未绑定微信的 openid 登录应提示 not_bound
	uc.official.(*fakeWechatOfficial).openID = "oNotBoundOpenID"
	startURL, _, err := uc.StartLogin("", false)
	if err != nil {
		t.Fatalf("发起微信登录失败: %v", err)
	}
	notBound := uc.HandleCallback(ctx, "code", stateFromAuthorizeURL(t, startURL)).RedirectURL
	if !strings.Contains(notBound, "wx_error=wechat_not_bound") {
		t.Fatalf("未绑定微信登录回跳异常: %s", notBound)
	}

	// 4. 解绑
	if err := uc.Unbind(ctx, inst.ID, acct.ID); err != nil {
		t.Fatalf("解绑失败: %v", err)
	}
	after, _ := acctRepo.FindByID(ctx, acct.ID)
	if after.HasWechatBinding() {
		t.Fatalf("解绑后仍保留绑定信息")
	}
}

func TestInstitutionWechatPayoutAuthorization(t *testing.T) {
	ctx := context.Background()
	uc, _, inst, acct, other := newWechatFixture(t)

	authURL, _, err := uc.StartPayoutAuthorize(ctx, inst.ID, acct.ID, "/institution/payout-accounts", false)
	if err != nil {
		t.Fatalf("发起收款授权失败: %v", err)
	}
	redirect := uc.HandleCallback(ctx, "code", stateFromAuthorizeURL(t, authURL)).RedirectURL
	if !strings.Contains(redirect, "/institution/payout-accounts?wx_auth=success") {
		t.Fatalf("收款授权回跳异常: %s", redirect)
	}
	list, err := uc.ListAuthorizations(ctx, inst.ID, acct.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("授权列表异常: list=%d err=%v", len(list), err)
	}
	resolved, err := uc.ResolvePayoutAuthorization(ctx, inst.ID, list[0].ID.String())
	if err != nil || resolved.OpenID != "oOpenID1234567890" {
		t.Fatalf("解析授权失败: resolved=%+v err=%v", resolved, err)
	}
	if _, err := uc.ResolvePayoutAuthorization(ctx, other.ID, list[0].ID.String()); !errors.Is(err, ErrInstitutionWechatAuthNotFound) {
		t.Fatalf("跨机构解析授权应 NotFound，实际 err=%v", err)
	}
}

func TestInstitutionWechatQrLoginPollFlow(t *testing.T) {
	ctx := context.Background()
	uc, _, inst, acct, _ := newWechatFixture(t)

	bindURL, _, err := uc.StartBind(ctx, inst.ID, acct.ID, "/institution/overview", false)
	if err != nil {
		t.Fatalf("发起绑定失败: %v", err)
	}
	if outcome := uc.HandleCallback(ctx, "code", stateFromAuthorizeURL(t, bindURL)); outcome.Status != WechatFlowStatusSuccess {
		t.Fatalf("绑定失败: %+v", outcome)
	}

	authURL, flowID, err := uc.StartLogin("/institution/overview", true)
	if err != nil || flowID == "" {
		t.Fatalf("发起二维码登录失败: flow=%q err=%v", flowID, err)
	}
	if res, ok := uc.PollFlow(flowID); !ok || res.Status != WechatFlowStatusPending {
		t.Fatalf("回调前应 pending: res=%+v ok=%v", res, ok)
	}
	state := stateFromAuthorizeURL(t, authURL)
	if state != flowID {
		t.Fatalf("flow_id 应与 state 一致: flow=%s state=%s", flowID, state)
	}
	outcome := uc.HandleCallback(ctx, "code", state)
	if !outcome.QrMode || outcome.Status != WechatFlowStatusSuccess {
		t.Fatalf("二维码登录回调结果异常: %+v", outcome)
	}
	res, ok := uc.PollFlow(flowID)
	if !ok || res.Status != WechatFlowStatusSuccess || res.Ticket == "" {
		t.Fatalf("轮询应返回登录票据: res=%+v ok=%v", res, ok)
	}
	if _, _, err := uc.ExchangeLogin(ctx, res.Ticket); err != nil {
		t.Fatalf("票据兑换失败: %v", err)
	}

	uc.official.(*fakeWechatOfficial).openID = "oOtherNotBound"
	authURL2, flowID2, err := uc.StartLogin("", true)
	if err != nil {
		t.Fatalf("发起二维码登录失败: %v", err)
	}
	if outcome := uc.HandleCallback(ctx, "code", stateFromAuthorizeURL(t, authURL2)); !outcome.QrMode || outcome.ErrorCode != "wechat_not_bound" {
		t.Fatalf("未绑定微信二维码回调应返回错误码: %+v", outcome)
	}
	if res, ok := uc.PollFlow(flowID2); !ok || res.Status != WechatFlowStatusError || res.ErrorCode != "wechat_not_bound" {
		t.Fatalf("轮询错误结果异常: res=%+v ok=%v", res, ok)
	}
	if _, ok := uc.PollFlow("unknown-flow"); ok {
		t.Fatalf("未知 flow_id 应返回 expired")
	}
}
