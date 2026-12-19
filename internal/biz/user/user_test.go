package user

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	userv1 "github.com/welcomemonth/uwum-elite/api/user/v1"
)

// ---- 测试替身 ----

type fakeUserRepo struct {
	users       map[uuid.UUID]*User
	identities  map[uuid.UUID][]*WechatIdentity
	listQueries []*ListUsersQuery
	resolveIn   *WechatIdentityInput
	resolveNow  time.Time
	resolveRes  *ResolveResult
	resolveErr  error
	updateCalls int
	lastStatus  string
	lastPhone   *string
	phoneSet    bool
}

func newFakeUserRepo() *fakeUserRepo {
	return &fakeUserRepo{
		users:      make(map[uuid.UUID]*User),
		identities: make(map[uuid.UUID][]*WechatIdentity),
	}
}

func (r *fakeUserRepo) FindByID(_ context.Context, id uuid.UUID) (*User, error) {
	u, ok := r.users[id]
	if !ok {
		return nil, ErrUserNotFound
	}
	cp := *u
	return &cp, nil
}

func (r *fakeUserRepo) ListUsers(_ context.Context, q *ListUsersQuery) ([]*User, error) {
	cp := *q
	r.listQueries = append(r.listQueries, &cp)
	out := make([]*User, 0, len(r.users))
	for _, u := range r.users {
		item := *u
		out = append(out, &item)
	}
	return out, nil
}

func (r *fakeUserRepo) ListIdentities(_ context.Context, userID uuid.UUID) ([]*WechatIdentity, error) {
	return append([]*WechatIdentity(nil), r.identities[userID]...), nil
}

func (r *fakeUserRepo) UpdateStatus(_ context.Context, id uuid.UUID, status string) (*User, error) {
	u, ok := r.users[id]
	if !ok {
		return nil, ErrUserNotFound
	}
	r.updateCalls++
	r.lastStatus = status
	u.Status = status
	cp := *u
	return &cp, nil
}

func (r *fakeUserRepo) UpdatePhone(_ context.Context, id uuid.UUID, phone *string) (*User, error) {
	u, ok := r.users[id]
	if !ok {
		return nil, ErrUserNotFound
	}
	r.updateCalls++
	r.lastPhone = phone
	r.phoneSet = true
	u.Phone = phone
	cp := *u
	return &cp, nil
}

func (r *fakeUserRepo) ResolveWechatIdentity(_ context.Context, input *WechatIdentityInput, now time.Time) (*ResolveResult, error) {
	cp := *input
	r.resolveIn = &cp
	r.resolveNow = now
	if r.resolveErr != nil {
		return nil, r.resolveErr
	}
	if r.resolveRes != nil {
		return r.resolveRes, nil
	}
	return &ResolveResult{
		User:          &User{ID: uuid.New(), Nickname: deref(input.Nickname), Status: StatusActive},
		Identity:      &WechatIdentity{ID: uuid.New(), AppType: input.AppType, AppID: input.AppID, OpenID: input.OpenID},
		IsNewUser:     true,
		IsNewIdentity: true,
	}, nil
}

type fakeWechatProvider struct {
	session    *WechatSession
	codeErr    error
	phone      string
	phoneErr   error
	called     int
	phoneCalls int
}

func (p *fakeWechatProvider) Code2Session(context.Context, string) (*WechatSession, error) {
	p.called++
	if p.codeErr != nil {
		return nil, p.codeErr
	}
	return p.session, nil
}

func (p *fakeWechatProvider) GetPhoneNumber(context.Context, string) (string, error) {
	p.phoneCalls++
	if p.phoneErr != nil {
		return "", p.phoneErr
	}
	return p.phone, nil
}

func requireUserReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望错误 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }
func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func TestResolveWechatIdentity_NormalizationAndValidation(t *testing.T) {
	repo := newFakeUserRepo()
	uc := NewUserUsecase(repo, &fakeWechatProvider{}, nil)
	ctx := context.Background()

	// nil 与非法参数
	_, err := uc.ResolveWechatIdentity(ctx, nil)
	requireUserReason(t, err, userv1.ErrorReason_INVALID_USER_PARAMETER.String())
	invalid := []*WechatIdentityInput{
		{AppType: "other", AppID: "wxapp", OpenID: "o1"},
		{AppType: AppTypeMiniapp, AppID: " ", OpenID: "o1"},
		{AppType: AppTypeMiniapp, AppID: "wxapp", OpenID: ""},
		{AppType: AppTypeMiniapp, AppID: "wxapp", OpenID: "o1", Meta: strPtr("not-json")},
	}
	for _, in := range invalid {
		_, err := uc.ResolveWechatIdentity(ctx, in)
		requireUserReason(t, err, userv1.ErrorReason_INVALID_USER_PARAMETER.String())
	}

	// 字段归一化并透传仓储
	res, err := uc.ResolveWechatIdentity(ctx, &WechatIdentityInput{
		AppType:   " miniapp ",
		AppID:     " wxapp ",
		OpenID:    " o1 ",
		UnionID:   strPtr("  "),
		Nickname:  strPtr(" 小雨 "),
		AvatarURL: strPtr(" https://a/1.png "),
		Meta:      strPtr(` {"subscribed":true} `),
	})
	if err != nil {
		t.Fatalf("解析身份失败: %v", err)
	}
	if res == nil || res.User == nil || res.Identity == nil {
		t.Fatalf("解析结果异常: %+v", res)
	}
	in := repo.resolveIn
	if in == nil {
		t.Fatal("未调用仓储解析")
	}
	if in.AppType != AppTypeMiniapp || in.AppID != "wxapp" || in.OpenID != "o1" {
		t.Fatalf("基础字段未归一化: %+v", in)
	}
	if in.UnionID != nil {
		t.Fatalf("空白 unionid 应转为 nil: %q", *in.UnionID)
	}
	if deref(in.Nickname) != "小雨" || deref(in.AvatarURL) != "https://a/1.png" {
		t.Fatalf("资料字段未归一化: %+v", in)
	}
	if in.Meta == nil || *in.Meta != `{"subscribed":true}` {
		t.Fatalf("meta 未归一化: %v", in.Meta)
	}
	if repo.resolveNow.IsZero() {
		t.Fatal("应传入当前时间")
	}
}

func TestWechatLogin_ProviderAndErrors(t *testing.T) {
	repo := newFakeUserRepo()
	provider := &fakeWechatProvider{session: &WechatSession{
		AppID: "wxapp", OpenID: "openid-1", UnionID: "union-1",
	}}
	uc := NewUserUsecase(repo, provider, nil)
	ctx := context.Background()

	res, err := uc.WechatLogin(ctx, " code-1 ", strPtr(" 小雨 "), strPtr(" https://a/1.png "))
	if err != nil {
		t.Fatalf("微信登录失败: %v", err)
	}
	if res == nil || !res.IsNewUser {
		t.Fatalf("登录结果异常: %+v", res)
	}
	if provider.called != 1 {
		t.Fatalf("应调用微信换取会话一次，实际=%d", provider.called)
	}
	in := repo.resolveIn
	if in.AppType != AppTypeMiniapp || in.AppID != "wxapp" || in.OpenID != "openid-1" || deref(in.UnionID) != "union-1" {
		t.Fatalf("身份解析入参异常: %+v", in)
	}
	if deref(in.Nickname) != "小雨" || deref(in.AvatarURL) != "https://a/1.png" {
		t.Fatalf("昵称头像未归一化: %+v", in)
	}

	// 空 code 不调用微信接口
	provider.called = 0
	_, err = uc.WechatLogin(ctx, "  ", nil, nil)
	requireUserReason(t, err, userv1.ErrorReason_USER_WECHAT_CODE_INVALID.String())
	if provider.called != 0 {
		t.Fatal("空 code 不应调用微信接口")
	}

	// 微信 code 无效
	provider.codeErr = ErrWechatCodeInvalid
	_, err = uc.WechatLogin(ctx, "bad-code", nil, nil)
	requireUserReason(t, err, userv1.ErrorReason_USER_WECHAT_CODE_INVALID.String())

	// 微信接口失败
	provider.codeErr = errors.New(500, "wechat_down", "wechat api error")
	_, err = uc.WechatLogin(ctx, "code-2", nil, nil)
	requireUserReason(t, err, userv1.ErrorReason_USER_WECHAT_API_ERROR.String())

	// 返回空 openid 视为 code 无效
	provider.codeErr = nil
	provider.session = &WechatSession{AppID: "wxapp", OpenID: "  "}
	_, err = uc.WechatLogin(ctx, "code-3", nil, nil)
	requireUserReason(t, err, userv1.ErrorReason_USER_WECHAT_CODE_INVALID.String())

	// 仓储错误透传（如账号封禁 / unionid 冲突）
	provider.session = &WechatSession{AppID: "wxapp", OpenID: "openid-1"}
	repo.resolveErr = ErrUserBlocked
	_, err = uc.WechatLogin(ctx, "code-4", nil, nil)
	requireUserReason(t, err, userv1.ErrorReason_USER_BLOCKED.String())
	repo.resolveErr = ErrUserUnionIDConflict
	_, err = uc.WechatLogin(ctx, "code-5", nil, nil)
	requireUserReason(t, err, userv1.ErrorReason_USER_UNION_ID_CONFLICT.String())
}

func TestBindPhone(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	repo := newFakeUserRepo()
	repo.users[userID] = &User{ID: userID, Status: StatusActive}
	provider := &fakeWechatProvider{phone: "13800138000"}
	uc := NewUserUsecase(repo, provider, nil)

	updated, err := uc.BindPhone(ctx, userID, " phone-code ")
	if err != nil {
		t.Fatalf("绑定手机号失败: %v", err)
	}
	if updated.Phone == nil || *updated.Phone != "13800138000" {
		t.Fatalf("手机号未写入: %v", updated.Phone)
	}
	if !repo.phoneSet || repo.lastPhone == nil || *repo.lastPhone != "13800138000" {
		t.Fatalf("仓储入参异常: %+v", repo.lastPhone)
	}

	// 空 code
	provider.phoneCalls = 0
	_, err = uc.BindPhone(ctx, userID, " ")
	requireUserReason(t, err, userv1.ErrorReason_USER_WECHAT_CODE_INVALID.String())
	if provider.phoneCalls != 0 {
		t.Fatal("空 phone_code 不应调用微信接口")
	}
	// 封禁用户不允许绑定
	repo.users[userID].Status = StatusBlocked
	_, err = uc.BindPhone(ctx, userID, "phone-code-2")
	requireUserReason(t, err, userv1.ErrorReason_USER_BLOCKED.String())
	repo.users[userID].Status = StatusActive
	// code 无效
	provider.phoneErr = ErrWechatCodeInvalid
	_, err = uc.BindPhone(ctx, userID, "bad")
	requireUserReason(t, err, userv1.ErrorReason_USER_WECHAT_CODE_INVALID.String())
	// 微信接口失败
	provider.phoneErr = errors.New(500, "wechat_down", "down")
	_, err = uc.BindPhone(ctx, userID, "phone-code-3")
	requireUserReason(t, err, userv1.ErrorReason_USER_WECHAT_API_ERROR.String())
	// 返回非法手机号
	provider.phoneErr = nil
	provider.phone = "12345"
	_, err = uc.BindPhone(ctx, userID, "phone-code-4")
	requireUserReason(t, err, userv1.ErrorReason_USER_WECHAT_API_ERROR.String())
	// 用户不存在
	provider.phone = "13800138000"
	_, err = uc.BindPhone(ctx, uuid.New(), "phone-code-5")
	requireUserReason(t, err, userv1.ErrorReason_USER_NOT_FOUND.String())
}

func TestAdminUserOperations(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	repo := newFakeUserRepo()
	repo.users[userID] = &User{ID: userID, Status: StatusActive}
	repo.identities[userID] = []*WechatIdentity{{ID: uuid.New(), UserID: userID, AppType: AppTypeMiniapp}}
	uc := NewUserUsecase(repo, &fakeWechatProvider{}, nil)

	// 列表默认分页与筛选归一化
	if _, err := uc.ListUsers(ctx, &ListUsersQuery{Keyword: " 小雨 ", Status: " active "}); err != nil {
		t.Fatalf("用户列表失败: %v", err)
	}
	if len(repo.listQueries) != 1 {
		t.Fatal("未调用仓储列表")
	}
	q := repo.listQueries[0]
	if q.Keyword != "小雨" || q.Status != StatusActive || q.Limit != 20 || q.Offset != 0 {
		t.Fatalf("列表查询参数未归一化: %+v", q)
	}
	_, err := uc.ListUsers(ctx, &ListUsersQuery{Status: "unknown"})
	requireUserReason(t, err, userv1.ErrorReason_INVALID_USER_PARAMETER.String())
	if _, err := uc.ListUsers(ctx, nil); err != nil {
		t.Fatalf("nil 查询应使用默认值: %v", err)
	}

	// 详情与身份列表
	u, identities, err := uc.GetUser(ctx, userID)
	if err != nil || u.ID != userID || len(identities) != 1 {
		t.Fatalf("用户详情异常: u=%+v identities=%+v err=%v", u, identities, err)
	}
	_, _, err = uc.GetUser(ctx, uuid.New())
	requireUserReason(t, err, userv1.ErrorReason_USER_NOT_FOUND.String())

	// 封禁 / 解封
	if _, err := uc.BlockUser(ctx, userID); err != nil {
		t.Fatalf("封禁失败: %v", err)
	}
	if repo.lastStatus != StatusBlocked || repo.users[userID].Status != StatusBlocked {
		t.Fatalf("封禁状态未写入: %+v", repo.users[userID])
	}
	if _, err := uc.UnblockUser(ctx, userID); err != nil {
		t.Fatalf("解封失败: %v", err)
	}
	if repo.lastStatus != StatusActive || repo.users[userID].Status != StatusActive {
		t.Fatalf("解封状态未写入: %+v", repo.users[userID])
	}
	_, err = uc.BlockUser(ctx, uuid.New())
	requireUserReason(t, err, userv1.ErrorReason_USER_NOT_FOUND.String())

	// 更新手机号：去空白、校验、空串清空
	if _, err := uc.UpdateUserPhone(ctx, userID, strPtr(" 13900139000 ")); err != nil {
		t.Fatalf("更新手机号失败: %v", err)
	}
	if repo.lastPhone == nil || *repo.lastPhone != "13900139000" {
		t.Fatalf("手机号未归一化: %v", repo.lastPhone)
	}
	for _, bad := range []string{"12345", "12800138000", "1380013800a"} {
		_, err := uc.UpdateUserPhone(ctx, userID, strPtr(bad))
		requireUserReason(t, err, userv1.ErrorReason_INVALID_USER_PARAMETER.String())
	}
	if _, err := uc.UpdateUserPhone(ctx, userID, strPtr("  ")); err != nil {
		t.Fatalf("清空手机号失败: %v", err)
	}
	if repo.lastPhone != nil {
		t.Fatalf("空串应清空手机号: %q", *repo.lastPhone)
	}
	_, err = uc.UpdateUserPhone(ctx, uuid.New(), strPtr("13900139000"))
	requireUserReason(t, err, userv1.ErrorReason_USER_NOT_FOUND.String())
}

func TestWechatLogin_EmptyProviderSession(t *testing.T) {
	repo := newFakeUserRepo()
	uc := NewUserUsecase(repo, &fakeWechatProvider{}, nil)
	_, err := uc.WechatLogin(context.Background(), "code", nil, nil)
	requireUserReason(t, err, userv1.ErrorReason_USER_WECHAT_CODE_INVALID.String())
}

func TestResolveOfficialAccountIdentity(t *testing.T) {
	ctx := context.Background()
	repo := newFakeUserRepo()
	uc := NewUserUsecase(repo, &fakeWechatProvider{}, nil)

	// 强制 app_type=official_account，并归一化字段
	res, err := uc.ResolveOfficialAccountIdentity(ctx, &WechatIdentityInput{
		AppType:   AppTypeMiniapp,
		AppID:     " wxmp ",
		OpenID:    " oid-1 ",
		UnionID:   strPtr(" uid-1 "),
		Nickname:  strPtr(" 公众号昵称 "),
		AvatarURL: strPtr(" https://img/1.png "),
	})
	if err != nil {
		t.Fatalf("公众号身份解析失败: %v", err)
	}
	if res == nil || res.Identity == nil || res.Identity.AppType != AppTypeOfficialAccount {
		t.Fatalf("解析结果异常: %+v", res)
	}
	in := repo.resolveIn
	if in == nil {
		t.Fatal("未调用仓储解析")
	}
	if in.AppType != AppTypeOfficialAccount || in.AppID != "wxmp" || in.OpenID != "oid-1" {
		t.Fatalf("基础字段异常: %+v", in)
	}
	if deref(in.UnionID) != "uid-1" || deref(in.Nickname) != "公众号昵称" || deref(in.AvatarURL) != "https://img/1.png" {
		t.Fatalf("资料字段未归一化: %+v", in)
	}

	// nil 与非法参数
	_, err = uc.ResolveOfficialAccountIdentity(ctx, nil)
	requireUserReason(t, err, userv1.ErrorReason_INVALID_USER_PARAMETER.String())
	_, err = uc.ResolveOfficialAccountIdentity(ctx, &WechatIdentityInput{AppID: "wxmp", OpenID: "  "})
	requireUserReason(t, err, userv1.ErrorReason_INVALID_USER_PARAMETER.String())
	_, err = uc.ResolveOfficialAccountIdentity(ctx, &WechatIdentityInput{AppID: "wxmp", OpenID: "oid", Meta: strPtr("bad-json")})
	requireUserReason(t, err, userv1.ErrorReason_INVALID_USER_PARAMETER.String())

	// 仓储错误透传
	repo.resolveErr = ErrUserBlocked
	_, err = uc.ResolveOfficialAccountIdentity(ctx, &WechatIdentityInput{AppID: "wxmp", OpenID: "oid-2"})
	requireUserReason(t, err, userv1.ErrorReason_USER_BLOCKED.String())
	repo.resolveErr = ErrUserUnionIDConflict
	_, err = uc.ResolveOfficialAccountIdentity(ctx, &WechatIdentityInput{AppID: "wxmp", OpenID: "oid-3"})
	requireUserReason(t, err, userv1.ErrorReason_USER_UNION_ID_CONFLICT.String())
}
