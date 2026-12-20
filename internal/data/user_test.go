package data

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/userwechatidentity"
)

func derefUserString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func requireUserDataReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestUserRepo_ResolveWechatIdentityFlow(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewUserRepo(d)

	t0 := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Microsecond)
	// 1. 首次登录：同时创建主用户与子身份
	first, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType:   userbiz.AppTypeMiniapp,
		AppID:     "wxapp",
		OpenID:    "openid-1",
		UnionID:   strPtr("union-1"),
		Nickname:  strPtr("小雨"),
		AvatarURL: strPtr("https://a/1.png"),
	}, t0)
	if err != nil {
		t.Fatalf("首次解析身份失败: %v", err)
	}
	if !first.IsNewUser || !first.IsNewIdentity {
		t.Fatalf("首次应同时新建用户与身份: %+v", first)
	}
	user1 := first.User
	if user1.ID == uuid.Nil || user1.UnionID == nil || *user1.UnionID != "union-1" {
		t.Fatalf("新用户字段异常: %+v", user1)
	}
	if user1.Nickname != "小雨" || user1.AvatarURL != "https://a/1.png" || user1.Status != userbiz.StatusActive {
		t.Fatalf("新用户资料异常: %+v", user1)
	}
	if user1.LastLoginAt == nil || !user1.LastLoginAt.Equal(t0) {
		t.Fatalf("last_login_at 异常: %v", user1.LastLoginAt)
	}
	id1 := first.Identity
	if id1.ID == uuid.Nil || id1.UserID != user1.ID || id1.AppType != userbiz.AppTypeMiniapp ||
		id1.AppID != "wxapp" || id1.OpenID != "openid-1" || id1.UnionID == nil || *id1.UnionID != "union-1" {
		t.Fatalf("新身份字段异常: %+v", id1)
	}

	// 2. 同一 (app_id, openid) 再次登录：复用用户与身份，更新昵称与最近登录
	t1 := t0.Add(time.Minute)
	second, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType:  userbiz.AppTypeMiniapp,
		AppID:    "wxapp",
		OpenID:   "openid-1",
		UnionID:  strPtr("union-1"),
		Nickname: strPtr("小雨改"),
	}, t1)
	if err != nil {
		t.Fatalf("再次解析身份失败: %v", err)
	}
	if second.IsNewUser || second.IsNewIdentity {
		t.Fatalf("再次登录不应新建: %+v", second)
	}
	if second.User.ID != user1.ID || second.Identity.ID != id1.ID {
		t.Fatalf("应复用同一用户与身份: %+v", second)
	}
	if second.User.Nickname != "小雨改" || second.User.AvatarURL != "https://a/1.png" {
		t.Fatalf("共享资料更新异常: %+v", second.User)
	}
	if second.Identity.Nickname == nil || *second.Identity.Nickname != "小雨改" {
		t.Fatalf("子身份昵称未更新: %+v", second.Identity)
	}
	if second.User.LastLoginAt == nil || !second.User.LastLoginAt.Equal(t1) {
		t.Fatalf("last_login_at 未更新: %v", second.User.LastLoginAt)
	}

	// 3. 不同 AppID 同一 unionid：复用主用户，只新增公众号子身份
	t2 := t1.Add(time.Minute)
	third, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType:  userbiz.AppTypeOfficialAccount,
		AppID:    "wxmp",
		OpenID:   "official-openid-1",
		UnionID:  strPtr("union-1"),
		Nickname: strPtr("公众号昵称"),
	}, t2)
	if err != nil {
		t.Fatalf("跨 AppID 解析失败: %v", err)
	}
	if third.IsNewUser || !third.IsNewIdentity {
		t.Fatalf("跨 AppID 应复用用户并新建子身份: %+v", third)
	}
	if third.User.ID != user1.ID || third.User.Nickname != "公众号昵称" {
		t.Fatalf("跨 AppID 用户复用/资料更新异常: %+v", third.User)
	}
	identities, err := repo.ListIdentities(ctx, user1.ID)
	if err != nil || len(identities) != 2 {
		t.Fatalf("应存在 2 个子身份: len=%d err=%v", len(identities), err)
	}
	if identities[0].AppType != userbiz.AppTypeMiniapp || identities[1].AppType != userbiz.AppTypeOfficialAccount {
		t.Fatalf("子身份类型异常: %+v", identities)
	}

	// 4. 同一 openid 携带冲突 unionid 应拒绝
	_, err = repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-1", UnionID: strPtr("union-other"),
	}, t2)
	requireUserDataReason(t, err, errors.Reason(userbiz.ErrUserUnionIDConflict))

	// 5. 后续补写 unionid 并复用
	t3 := t2.Add(time.Minute)
	noUnion, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-no-union", Nickname: strPtr("无 union"),
	}, t3)
	if err != nil {
		t.Fatalf("创建无 unionid 用户失败: %v", err)
	}
	if noUnion.IsNewUser != true || noUnion.User.UnionID != nil {
		t.Fatalf("无 unionid 新用户异常: %+v", noUnion.User)
	}
	backfilled, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-no-union", UnionID: strPtr("union-backfill"),
	}, t3.Add(time.Minute))
	if err != nil {
		t.Fatalf("补写 unionid 失败: %v", err)
	}
	if backfilled.User.UnionID == nil || *backfilled.User.UnionID != "union-backfill" {
		t.Fatalf("unionid 未补写: %+v", backfilled.User)
	}
	if backfilled.Identity.UnionID == nil || *backfilled.Identity.UnionID != "union-backfill" {
		t.Fatalf("子身份 unionid 未补写: %+v", backfilled.Identity)
	}
	// 另一 AppID 的同 unionid 应复用已补写用户
	reused, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeOfficialAccount, AppID: "wxmp", OpenID: "official-openid-2", UnionID: strPtr("union-backfill"),
	}, t3.Add(2*time.Minute))
	if err != nil || reused.IsNewUser || reused.User.ID != noUnion.User.ID {
		t.Fatalf("补写后 unionid 复用失败: %+v err=%v", reused, err)
	}

	// 6. 补写时撞已有 unionid：返回冲突且不修改原用户
	t4 := t3.Add(3 * time.Minute)
	other, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-conflict", UnionID: strPtr("union-1"),
	}, t4)
	if err != nil {
		t.Fatalf("创建 unionid 已存在用户失败: %v", err)
	}
	// 该 openid 已绑定 union-1，不能再改成其他 unionid
	_, err = repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-conflict", UnionID: strPtr("union-2"),
	}, t4)
	requireUserDataReason(t, err, errors.Reason(userbiz.ErrUserUnionIDConflict))
	// 两个无 unionid 用户可并存（唯一索引允许多个 NULL）
	if _, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-null-1",
	}, t4); err != nil {
		t.Fatalf("创建空 unionid 用户失败: %v", err)
	}
	if _, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-null-2",
	}, t4); err != nil {
		t.Fatalf("多个空 unionid 用户应允许: %v", err)
	}
	// 补写 unionid 撞已有用户：返回冲突且原用户不变
	conflictUser, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-null-conflict",
	}, t4)
	if err != nil {
		t.Fatalf("创建待补写用户失败: %v", err)
	}
	_, err = repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-null-conflict", UnionID: strPtr("union-1"),
	}, t4)
	requireUserDataReason(t, err, errors.Reason(userbiz.ErrUserUnionIDConflict))
	reloaded, err := repo.FindByID(ctx, conflictUser.User.ID)
	if err != nil || reloaded.UnionID != nil {
		t.Fatalf("冲突后用户 unionid 不应改变: %+v err=%v", reloaded, err)
	}
	_ = other

	// 7. 封禁用户禁止登录
	if _, err := repo.UpdateStatus(ctx, user1.ID, userbiz.StatusBlocked); err != nil {
		t.Fatalf("封禁用户失败: %v", err)
	}
	_, err = repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: "openid-1", UnionID: strPtr("union-1"),
	}, t4.Add(time.Minute))
	requireUserDataReason(t, err, errors.Reason(userbiz.ErrUserBlocked))
}

func TestUserRepo_ListDetailAndUpdates(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewUserRepo(d)
	now := time.Now().UTC().Truncate(time.Microsecond)

	makeUser := func(openid, unionID, nickname, phone string) *userbiz.ResolveResult {
		t.Helper()
		var unionPtr *string
		if unionID != "" {
			unionPtr = &unionID
		}
		res, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
			AppType: userbiz.AppTypeMiniapp, AppID: "wxapp", OpenID: openid,
			UnionID: unionPtr, Nickname: &nickname,
		}, now)
		if err != nil {
			t.Fatalf("创建用户失败: %v", err)
		}
		if phone != "" {
			if _, err := repo.UpdatePhone(ctx, res.User.ID, &phone); err != nil {
				t.Fatalf("设置手机号失败: %v", err)
			}
		}
		return res
	}
	u1 := makeUser("openid-1", "union-1", "张小雨", "13800138000")
	u2 := makeUser("openid-2", "union-2", "李大卫", "")
	u3 := makeUser("openid-3", "", "王三", "")
	if _, err := repo.UpdateStatus(ctx, u3.User.ID, userbiz.StatusBlocked); err != nil {
		t.Fatal(err)
	}

	// 关联一条报名，统计 registration_count
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 5)
	playerID := newTestPlayer(t, d, "no91001")
	regID := newTestRegistrationRow(t, d, eventID, groupID, playerID)
	if _, err := d.db.Registration.UpdateOneID(regID).SetUserID(u1.User.ID).Save(ctx); err != nil {
		t.Fatal(err)
	}

	// keyword 匹配昵称与手机号
	list, err := repo.ListUsers(ctx, &userbiz.ListUsersQuery{Keyword: "小雨", Limit: 10})
	if err != nil || len(list) != 1 || list[0].ID != u1.User.ID {
		t.Fatalf("按昵称搜索异常: %+v err=%v", list, err)
	}
	if list[0].RegistrationCount != 1 {
		t.Fatalf("registration_count 应为 1，实际=%d", list[0].RegistrationCount)
	}
	list, err = repo.ListUsers(ctx, &userbiz.ListUsersQuery{Keyword: "138001", Limit: 10})
	if err != nil || len(list) != 1 || list[0].ID != u1.User.ID {
		t.Fatalf("按手机号搜索异常: %+v err=%v", list, err)
	}
	// status 筛选
	blocked, err := repo.ListUsers(ctx, &userbiz.ListUsersQuery{Status: userbiz.StatusBlocked, Limit: 10})
	if err != nil || len(blocked) != 1 || blocked[0].ID != u3.User.ID {
		t.Fatalf("按状态筛选异常: %+v err=%v", blocked, err)
	}
	active, err := repo.ListUsers(ctx, &userbiz.ListUsersQuery{Status: userbiz.StatusActive, Limit: 10})
	if err != nil || len(active) != 2 {
		t.Fatalf("active 筛选应返回 2 条: len=%d err=%v", len(active), err)
	}
	// 分页
	page1, err := repo.ListUsers(ctx, &userbiz.ListUsersQuery{Limit: 1, Offset: 0})
	if err != nil || len(page1) != 1 {
		t.Fatalf("分页异常: %+v err=%v", page1, err)
	}
	page2, err := repo.ListUsers(ctx, &userbiz.ListUsersQuery{Limit: 1, Offset: 1})
	if err != nil || len(page2) != 1 || page2[0].ID == page1[0].ID {
		t.Fatalf("分页第二页异常: %+v err=%v", page2, err)
	}

	// 详情与身份列表
	got, err := repo.FindByID(ctx, u1.User.ID)
	if err != nil || got.Nickname != "张小雨" || got.Phone == nil || *got.Phone != "13800138000" || got.RegistrationCount != 1 {
		t.Fatalf("用户详情异常: %+v err=%v", got, err)
	}
	identities, err := repo.ListIdentities(ctx, u1.User.ID)
	if err != nil || len(identities) != 1 || identities[0].OpenID != "openid-1" {
		t.Fatalf("身份列表异常: %+v err=%v", identities, err)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); errors.Reason(err) != errors.Reason(userbiz.ErrUserNotFound) {
		t.Fatalf("不存在用户应返回 ErrUserNotFound: %v", err)
	}

	// 手机号更新与清空
	phone2 := "13900139000"
	if updated, err := repo.UpdatePhone(ctx, u2.User.ID, &phone2); err != nil || updated.Phone == nil || *updated.Phone != phone2 {
		t.Fatalf("更新手机号异常: %+v err=%v", updated, err)
	}
	if updated, err := repo.UpdatePhone(ctx, u2.User.ID, nil); err != nil || updated.Phone != nil {
		t.Fatalf("清空手机号异常: %+v err=%v", updated, err)
	}
	if _, err := repo.UpdateStatus(ctx, uuid.New(), userbiz.StatusBlocked); errors.Reason(err) != errors.Reason(userbiz.ErrUserNotFound) {
		t.Fatalf("更新不存在用户状态应返回 ErrUserNotFound: %v", err)
	}
}

func TestWechatProvider_Mock(t *testing.T) {
	t.Setenv("WECHAT_AUTH_MOCK", "1")
	t.Setenv("WECHAT_MP_APPID", "wxmockapp")
	p := NewWechatProvider(nil, nil)
	ctx := context.Background()

	sess, err := p.Code2Session(ctx, "mock:openid-1:union-1:1")
	if err != nil {
		t.Fatalf("mock code2session 失败: %v", err)
	}
	if sess.AppID != "wxmockapp" || sess.OpenID != "openid-1" || sess.UnionID != "union-1" {
		t.Fatalf("会话字段异常: %+v", sess)
	}
	// 同一 code 只能使用一次
	if _, err := p.Code2Session(ctx, "mock:openid-1:union-1:1"); errors.Reason(err) != errors.Reason(userbiz.ErrWechatCodeInvalid) {
		t.Fatalf("重复 code 应返回 ErrWechatCodeInvalid: %v", err)
	}
	// 同一 openid 可用不同 nonce 再次登录
	if _, err := p.Code2Session(ctx, "mock:openid-1:union-1:2"); err != nil {
		t.Fatalf("不同 nonce 应可用: %v", err)
	}
	for _, bad := range []string{"", "bad", "mock:", "mock:openid-only"} {
		if _, err := p.Code2Session(ctx, bad); errors.Reason(err) != errors.Reason(userbiz.ErrWechatCodeInvalid) {
			t.Fatalf("非法 code %q 应返回 ErrWechatCodeInvalid: %v", bad, err)
		}
	}

	phone, err := p.GetPhoneNumber(ctx, "mock:13800138000")
	if err != nil || phone != "13800138000" {
		t.Fatalf("mock 获取手机号异常: phone=%q err=%v", phone, err)
	}
	if _, err := p.GetPhoneNumber(ctx, "mock:13800138000"); errors.Reason(err) != errors.Reason(userbiz.ErrWechatCodeInvalid) {
		t.Fatalf("重复 phone code 应失败: %v", err)
	}
	if _, err := p.GetPhoneNumber(ctx, "mock:12345"); errors.Reason(err) != errors.Reason(userbiz.ErrWechatCodeInvalid) {
		t.Fatalf("非法手机号 code 应返回 ErrWechatCodeInvalid: %v", err)
	}
}

func TestUserRepo_ResolveOfficialAccountIdentityFlow(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewUserRepo(d)
	uc := userbiz.NewUserUsecase(repo, nil, nil)
	now := time.Now().UTC().Truncate(time.Microsecond)

	// 1. 先有小程序用户
	mini, err := repo.ResolveWechatIdentity(ctx, &userbiz.WechatIdentityInput{
		AppType:  userbiz.AppTypeMiniapp,
		AppID:    "wx-mini",
		OpenID:   "mini-openid-1",
		UnionID:  strPtr("union-1"),
		Nickname: strPtr("小程序用户"),
	}, now)
	if err != nil {
		t.Fatalf("创建小程序用户失败: %v", err)
	}
	userID := mini.User.ID

	// 2. 公众号授权同 unionid：合并到现有主用户，只新增 official_account 子身份
	official, err := uc.ResolveOfficialAccountIdentity(ctx, &userbiz.WechatIdentityInput{
		AppID:     "wx-official",
		OpenID:    "official-openid-1",
		UnionID:   strPtr("union-1"),
		Nickname:  strPtr("公众号昵称"),
		AvatarURL: strPtr("https://img/official.png"),
	})
	if err != nil {
		t.Fatalf("公众号身份解析失败: %v", err)
	}
	if official.IsNewUser || !official.IsNewIdentity {
		t.Fatalf("应按 unionid 合并主用户并新建子身份: %+v", official)
	}
	if official.User.ID != userID || official.Identity.UserID != userID {
		t.Fatalf("应复用同一主用户: user=%s identityUser=%s want=%s", official.User.ID, official.Identity.UserID, userID)
	}
	if official.Identity.AppType != userbiz.AppTypeOfficialAccount ||
		official.Identity.AppID != "wx-official" || official.Identity.OpenID != "official-openid-1" ||
		derefUserString(official.Identity.UnionID) != "union-1" ||
		derefUserString(official.Identity.Nickname) != "公众号昵称" ||
		derefUserString(official.Identity.AvatarURL) != "https://img/official.png" {
		t.Fatalf("公众号子身份字段异常: %+v", official.Identity)
	}
	officialIdentityID := official.Identity.ID

	// 3. 同 openid 再次授权：幂等复用，不新增用户/子身份，更新资料
	again, err := uc.ResolveOfficialAccountIdentity(ctx, &userbiz.WechatIdentityInput{
		AppID:    "wx-official",
		OpenID:   "official-openid-1",
		UnionID:  strPtr("union-1"),
		Nickname: strPtr("公众号昵称改"),
	})
	if err != nil {
		t.Fatalf("同 openid 再次解析失败: %v", err)
	}
	if again.IsNewUser || again.IsNewIdentity || again.User.ID != userID || again.Identity.ID != officialIdentityID {
		t.Fatalf("同 openid 应幂等: %+v", again)
	}
	if derefUserString(again.Identity.Nickname) != "公众号昵称改" || derefUserString(again.Identity.AvatarURL) != "https://img/official.png" {
		t.Fatalf("再次授权资料更新异常: %+v", again.Identity)
	}
	identities, err := repo.ListIdentities(ctx, userID)
	if err != nil || len(identities) != 2 {
		t.Fatalf("应存在 2 个子身份: len=%d err=%v", len(identities), err)
	}

	// 4. 新 unionid 的公众号身份：新建主用户与子身份
	other, err := uc.ResolveOfficialAccountIdentity(ctx, &userbiz.WechatIdentityInput{
		AppID:    "wx-official",
		OpenID:   "official-openid-2",
		UnionID:  strPtr("union-2"),
		Nickname: strPtr("另一位用户"),
	})
	if err != nil {
		t.Fatalf("新 unionid 公众号解析失败: %v", err)
	}
	if !other.IsNewUser || !other.IsNewIdentity || other.User.ID == userID {
		t.Fatalf("新 unionid 应新建主用户: %+v", other)
	}
	if other.User.UnionID == nil || *other.User.UnionID != "union-2" || other.Identity.AppType != userbiz.AppTypeOfficialAccount {
		t.Fatalf("新用户字段异常: user=%+v identity=%+v", other.User, other.Identity)
	}
	// 同一公众号 openid 携带冲突 unionid 应拒绝
	_, err = uc.ResolveOfficialAccountIdentity(ctx, &userbiz.WechatIdentityInput{
		AppID: "wx-official", OpenID: "official-openid-2", UnionID: strPtr("union-other"),
	})
	requireUserDataReason(t, err, errors.Reason(userbiz.ErrUserUnionIDConflict))

	// 5. 无 unionid 的公众号身份可独立建档
	noUnion, err := uc.ResolveOfficialAccountIdentity(ctx, &userbiz.WechatIdentityInput{
		AppID: "wx-official", OpenID: "official-openid-3", Nickname: strPtr("无 union"),
	})
	if err != nil || !noUnion.IsNewUser || noUnion.User.UnionID != nil {
		t.Fatalf("无 unionid 公众号建档异常: %+v err=%v", noUnion, err)
	}

	// 6. 封禁用户禁止公众号授权解析
	if _, err := repo.UpdateStatus(ctx, userID, userbiz.StatusBlocked); err != nil {
		t.Fatalf("封禁失败: %v", err)
	}
	_, err = uc.ResolveOfficialAccountIdentity(ctx, &userbiz.WechatIdentityInput{
		AppID: "wx-official", OpenID: "official-openid-1", UnionID: strPtr("union-1"),
	})
	requireUserDataReason(t, err, errors.Reason(userbiz.ErrUserBlocked))

	// 7. 落库校验：official_account 子身份数量与 app_type
	officialCount, err := d.db.UserWechatIdentity.Query().
		Where(userwechatidentity.AppTypeEQ(userbiz.AppTypeOfficialAccount)).
		Count(ctx)
	if err != nil || officialCount != 3 {
		t.Fatalf("official_account 子身份数量异常: count=%d err=%v", officialCount, err)
	}
}
