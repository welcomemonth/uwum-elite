package institution

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"golang.org/x/crypto/bcrypt"
)

// fakeAccountRepo 是内存版机构账号仓储，用于隔离测试 biz 规则。
type fakeAccountRepo struct {
	byID      map[uuid.UUID]*InstitutionAccount
	byPhone   map[string]uuid.UUID
	lastLogin time.Time
}

func newFakeAccountRepo() *fakeAccountRepo {
	return &fakeAccountRepo{
		byID:    make(map[uuid.UUID]*InstitutionAccount),
		byPhone: make(map[string]uuid.UUID),
	}
}

func cloneAccount(a *InstitutionAccount) *InstitutionAccount {
	if a == nil {
		return nil
	}
	out := *a
	if a.DisplayName != nil {
		v := *a.DisplayName
		out.DisplayName = &v
	}
	if a.LastLoginAt != nil {
		v := *a.LastLoginAt
		out.LastLoginAt = &v
	}
	for _, ptr := range []**string{&a.WechatAppID, &a.WechatOpenID, &a.WechatUnionID, &a.WechatNickname, &a.WechatAvatarURL} {
		if *ptr != nil {
			v := **ptr
			*ptr = &v
		}
	}
	if a.WechatBoundAt != nil {
		v := *a.WechatBoundAt
		out.WechatBoundAt = &v
	}
	return &out
}

func (r *fakeAccountRepo) seed(a *InstitutionAccount) *InstitutionAccount {
	c := cloneAccount(a)
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	now := time.Now().UTC()
	if c.Status == "" {
		c.Status = AccountStatusActive
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	r.byID[c.ID] = c
	r.byPhone[c.LoginPhone] = c.ID
	return cloneAccount(c)
}

func (r *fakeAccountRepo) FindByID(_ context.Context, id uuid.UUID) (*InstitutionAccount, error) {
	a, ok := r.byID[id]
	if !ok {
		return nil, ErrInstitutionAccountNotFound
	}
	return cloneAccount(a), nil
}

func (r *fakeAccountRepo) FindByLoginPhone(_ context.Context, phone string) (*InstitutionAccount, error) {
	id, ok := r.byPhone[phone]
	if !ok {
		return nil, ErrInstitutionAccountNotFound
	}
	return cloneAccount(r.byID[id]), nil
}

func (r *fakeAccountRepo) ListAccounts(_ context.Context, _ ...biz.ListOption) ([]*InstitutionAccount, error) {
	out := make([]*InstitutionAccount, 0, len(r.byID))
	for _, a := range r.byID {
		out = append(out, cloneAccount(a))
	}
	return out, nil
}

func (r *fakeAccountRepo) CreateAccount(_ context.Context, in *InstitutionAccount) (*InstitutionAccount, error) {
	if _, ok := r.byPhone[in.LoginPhone]; ok {
		return nil, ErrInstitutionAccountPhoneExists
	}
	c := cloneAccount(in)
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	if c.Status == "" {
		c.Status = AccountStatusActive
	}
	now := time.Now().UTC()
	c.CreatedAt = now
	c.UpdatedAt = now
	r.byID[c.ID] = c
	r.byPhone[c.LoginPhone] = c.ID
	return cloneAccount(c), nil
}

func (r *fakeAccountRepo) UpdateAccount(_ context.Context, in *InstitutionAccount) (*InstitutionAccount, error) {
	cur, ok := r.byID[in.ID]
	if !ok {
		return nil, ErrInstitutionAccountNotFound
	}
	if id, exists := r.byPhone[in.LoginPhone]; exists && id != in.ID {
		return nil, ErrInstitutionAccountPhoneExists
	}
	delete(r.byPhone, cur.LoginPhone)
	cur.LoginPhone = in.LoginPhone
	cur.DisplayName = in.DisplayName
	if in.PasswordHash != "" {
		cur.PasswordHash = in.PasswordHash
	}
	if in.Status != "" {
		cur.Status = in.Status
	}
	cur.UpdatedAt = time.Now().UTC()
	r.byPhone[cur.LoginPhone] = cur.ID
	return cloneAccount(cur), nil
}

func (r *fakeAccountRepo) UpdateLastLogin(_ context.Context, id uuid.UUID, now time.Time) error {
	a, ok := r.byID[id]
	if !ok {
		return ErrInstitutionAccountNotFound
	}
	a.LastLoginAt = &now
	a.UpdatedAt = now
	r.lastLogin = now
	return nil
}

func (r *fakeAccountRepo) FindByWechat(_ context.Context, appID, openid string) (*InstitutionAccount, error) {
	for _, a := range r.byID {
		if a.WechatAppID != nil && *a.WechatAppID == appID && a.WechatOpenID != nil && *a.WechatOpenID == openid {
			return cloneAccount(a), nil
		}
	}
	return nil, ErrInstitutionAccountNotFound
}

func (r *fakeAccountRepo) UpdateWechatBinding(_ context.Context, id uuid.UUID, b *WechatBinding) (*InstitutionAccount, error) {
	a, ok := r.byID[id]
	if !ok {
		return nil, ErrInstitutionAccountNotFound
	}
	if b == nil {
		a.WechatAppID = nil
		a.WechatOpenID = nil
		a.WechatUnionID = nil
		a.WechatNickname = nil
		a.WechatAvatarURL = nil
		a.WechatBoundAt = nil
	} else {
		if other, err := r.FindByWechat(context.Background(), b.AppID, b.OpenID); err == nil && other.ID != id {
			return nil, ErrInstitutionWechatAlreadyBound
		}
		appID, openID := b.AppID, b.OpenID
		a.WechatAppID = &appID
		a.WechatOpenID = &openID
		a.WechatUnionID = b.UnionID
		a.WechatNickname = b.Nickname
		a.WechatAvatarURL = b.AvatarURL
		boundAt := b.BoundAt
		a.WechatBoundAt = &boundAt
	}
	a.UpdatedAt = time.Now().UTC()
	return cloneAccount(a), nil
}

// fakeAuditRecorder 记录审计条目。
type fakeAuditRecorder struct {
	entries []audit.Entry
}

func (r *fakeAuditRecorder) Record(_ context.Context, e audit.Entry) error {
	r.entries = append(r.entries, e)
	return nil
}

func (r *fakeAuditRecorder) lastAction() *audit.Entry {
	if len(r.entries) == 0 {
		return nil
	}
	return &r.entries[len(r.entries)-1]
}

func seedInstitutionAccount(t *testing.T, repo *fakeAccountRepo, institutionID uuid.UUID, phone, password, status string) *InstitutionAccount {
	t.Helper()
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	return repo.seed(&InstitutionAccount{
		InstitutionID: institutionID,
		LoginPhone:    phone,
		PasswordHash:  string(hashed),
		DisplayName:   strPtr("操作员"),
		Status:        status,
	})
}

func adminContext(adminID uuid.UUID) context.Context {
	return auth.NewContext(context.Background(), &auth.Auth{UserID: adminID, Access: auth.AccessAdmin})
}

func TestInstitutionAccountLogin_SuccessAndPendingInstitution(t *testing.T) {
	instRepo := newFakeRepo()
	inst := instRepo.seed(&Institution{Name: "待审核机构", Status: StatusPending, CommissionRate: 1000})
	accountRepo := newFakeAccountRepo()
	account := seedInstitutionAccount(t, accountRepo, inst.ID, "13800138000", "Init@12345", AccountStatusActive)
	rec := &fakeAuditRecorder{}
	uc := NewInstitutionAccountUsecase(accountRepo, instRepo, rec)

	// 手机号前后空白应被裁剪；pending 机构允许登录
	got, gotInst, err := uc.Login(context.Background(), " 13800138000 ", "Init@12345")
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	if got.ID != account.ID || got.InstitutionID != inst.ID || gotInst.ID != inst.ID || gotInst.Status != StatusPending {
		t.Fatalf("登录返回异常: account=%+v inst=%+v", got, gotInst)
	}
	if got.LastLoginAt == nil || accountRepo.lastLogin.IsZero() {
		t.Fatal("登录成功应更新 last_login_at")
	}
	entry := rec.lastAction()
	if entry == nil || entry.Action != audit.ActionInstitutionLogin || entry.AdminID != nil {
		t.Fatalf("登录审计异常: %+v", entry)
	}
	detail, _ := json.Marshal(entry.Detail)
	if strings.Contains(string(detail), "Init@12345") || strings.Contains(string(detail), account.PasswordHash) {
		t.Fatalf("审计详情不应包含密码: %s", detail)
	}

	// pending 机构账号可以 current
	cur, curInst, err := uc.Current(context.Background(), got.ID, inst.ID)
	if err != nil {
		t.Fatalf("pending 机构 current 应成功: %v", err)
	}
	if cur.ID != account.ID || curInst.Status != StatusPending {
		t.Fatalf("current 返回异常: %+v %+v", cur, curInst)
	}
}

func TestInstitutionAccountLogin_Failures(t *testing.T) {
	instRepo := newFakeRepo()
	pendingInst := instRepo.seed(&Institution{Name: "待审核机构", Status: StatusPending, CommissionRate: 1000})
	disabledInst := instRepo.seed(&Institution{Name: "停用机构", Status: StatusDisabled, CommissionRate: 1000})
	accountRepo := newFakeAccountRepo()
	seedInstitutionAccount(t, accountRepo, pendingInst.ID, "13800138000", "Init@12345", AccountStatusActive)
	seedInstitutionAccount(t, accountRepo, pendingInst.ID, "13800138001", "Init@12345", AccountStatusDisabled)
	seedInstitutionAccount(t, accountRepo, disabledInst.ID, "13800138002", "Init@12345", AccountStatusActive)
	rec := &fakeAuditRecorder{}
	uc := NewInstitutionAccountUsecase(accountRepo, instRepo, rec)

	cases := []struct {
		name     string
		phone    string
		password string
		want     error
		code     int32
	}{
		{"未知手机号", "13900139000", "Init@12345", ErrInvalidInstitutionCredentials, 401},
		{"错误密码", "13800138000", "Wrong@123", ErrInvalidInstitutionCredentials, 401},
		{"空手机号", "", "Init@12345", ErrInvalidInstitutionCredentials, 401},
		{"空密码", "13800138000", "", ErrInvalidInstitutionCredentials, 401},
		{"停用账号正确密码", "13800138001", "Init@12345", ErrInstitutionAccountDisabled, 403},
		{"停用账号错误密码统一错误", "13800138001", "Wrong@123", ErrInvalidInstitutionCredentials, 401},
		{"停用机构禁止登录", "13800138002", "Init@12345", ErrInstitutionDisabled, 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := uc.Login(context.Background(), tc.phone, tc.password)
			if err == nil {
				t.Fatalf("期望返回错误，实际成功")
			}
			if errors.Reason(err) != errors.Reason(tc.want) {
				t.Fatalf("期望 reason=%s，实际=%s（err=%v）", errors.Reason(tc.want), errors.Reason(err), err)
			}
			if int(errors.Code(err)) != int(tc.code) {
				t.Fatalf("期望 code=%d，实际=%d（err=%v）", tc.code, errors.Code(err), err)
			}
		})
	}

	// 每次失败都应记录 institution.account.login 失败审计
	if len(rec.entries) != len(cases) {
		t.Fatalf("登录失败审计数量异常: %d", len(rec.entries))
	}
	for _, e := range rec.entries {
		if e.Action != audit.ActionInstitutionLogin || e.TargetType != "institution_account" {
			t.Fatalf("登录失败审计条目异常: %+v", e)
		}
		detail, _ := json.Marshal(e.Detail)
		if strings.Contains(string(detail), "Init@12345") || strings.Contains(string(detail), "Wrong@123") {
			t.Fatalf("失败审计不应包含密码: %s", detail)
		}
	}
}

func TestInstitutionAccountCurrent_AndEnsureInstitutionActive(t *testing.T) {
	instRepo := newFakeRepo()
	pendingInst := instRepo.seed(&Institution{Name: "待审核机构", Status: StatusPending, CommissionRate: 1000})
	activeInst := instRepo.seed(&Institution{Name: "正常机构", Status: StatusActive, CommissionRate: 1000})
	disabledInst := instRepo.seed(&Institution{Name: "停用机构", Status: StatusDisabled, CommissionRate: 1000})
	otherInst := instRepo.seed(&Institution{Name: "其他机构", Status: StatusActive, CommissionRate: 1000})
	accountRepo := newFakeAccountRepo()
	activeAccount := seedInstitutionAccount(t, accountRepo, pendingInst.ID, "13800138000", "Init@12345", AccountStatusActive)
	disabledAccount := seedInstitutionAccount(t, accountRepo, pendingInst.ID, "13800138001", "Init@12345", AccountStatusDisabled)
	disabledInstAccount := seedInstitutionAccount(t, accountRepo, disabledInst.ID, "13800138002", "Init@12345", AccountStatusActive)
	uc := NewInstitutionAccountUsecase(accountRepo, instRepo, nil)

	// 归属机构不匹配
	if _, _, err := uc.Current(context.Background(), activeAccount.ID, otherInst.ID); err == nil {
		t.Fatal("机构 ID 与账号归属不一致应报错")
	} else if errors.Reason(err) != errors.Reason(ErrInstitutionAccountNotFound) {
		t.Fatalf("机构不匹配错误异常: %v", err)
	}
	// 停用账号
	if _, _, err := uc.Current(context.Background(), disabledAccount.ID, pendingInst.ID); err == nil {
		t.Fatal("停用账号 current 应报错")
	} else if errors.Reason(err) != errors.Reason(ErrInstitutionAccountDisabled) {
		t.Fatalf("停用账号 current 错误异常: %v", err)
	}
	// 停用机构
	if _, _, err := uc.Current(context.Background(), disabledInstAccount.ID, disabledInst.ID); err == nil {
		t.Fatal("停用机构 current 应报错")
	} else if errors.Reason(err) != errors.Reason(ErrInstitutionDisabled) {
		t.Fatalf("停用机构 current 错误异常: %v", err)
	}
	// 账号不存在
	if _, _, err := uc.Current(context.Background(), uuid.New(), pendingInst.ID); errors.Reason(err) != errors.Reason(ErrInstitutionAccountNotFound) {
		t.Fatalf("不存在账号错误异常: %v", err)
	}

	// EnsureInstitutionActive：仅 active 通过，pending/disabled 返回 ErrInstitutionNotActive
	if _, err := uc.EnsureInstitutionActive(context.Background(), activeInst.ID); err != nil {
		t.Fatalf("active 机构校验失败: %v", err)
	}
	for _, id := range []uuid.UUID{pendingInst.ID, disabledInst.ID} {
		if _, err := uc.EnsureInstitutionActive(context.Background(), id); errors.Reason(err) != errors.Reason(ErrInstitutionNotActive) {
			t.Fatalf("非 active 机构应返回 ErrInstitutionNotActive，实际=%v", err)
		}
	}
	if _, err := uc.EnsureInstitutionActive(context.Background(), uuid.Nil); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionID) {
		t.Fatalf("空机构 ID 错误异常: %v", err)
	}
	if _, err := uc.EnsureInstitutionActive(context.Background(), uuid.New()); errors.Reason(err) != errors.Reason(ErrInstitutionNotFound) {
		t.Fatalf("不存在机构错误异常: %v", err)
	}
	// 业务接口守卫：停用账号 / pending 机构均拦截，active 账号 + active 机构通过
	if _, _, err := uc.EnsureActiveAccountAndInstitution(context.Background(), disabledAccount.ID, pendingInst.ID); errors.Reason(err) != errors.Reason(ErrInstitutionAccountDisabled) {
		t.Fatalf("业务守卫停用账号错误异常: %v", err)
	}
	if _, _, err := uc.EnsureActiveAccountAndInstitution(context.Background(), activeAccount.ID, pendingInst.ID); errors.Reason(err) != errors.Reason(ErrInstitutionNotActive) {
		t.Fatalf("业务守卫 pending 机构错误异常: %v", err)
	}
	activeInstAccount := seedInstitutionAccount(t, accountRepo, activeInst.ID, "13800138003", "Init@12345", AccountStatusActive)
	if acct, inst, err := uc.EnsureActiveAccountAndInstitution(context.Background(), activeInstAccount.ID, activeInst.ID); err != nil || acct.ID != activeInstAccount.ID || inst.ID != activeInst.ID {
		t.Fatalf("业务守卫 active 通过异常: acct=%+v inst=%+v err=%v", acct, inst, err)
	}
	// InstitutionUsecase 同样提供 EnsureInstitutionActive
	instUC := NewInstitutionUsecase(instRepo)
	if _, err := instUC.EnsureInstitutionActive(context.Background(), pendingInst.ID); errors.Reason(err) != errors.Reason(ErrInstitutionNotActive) {
		t.Fatalf("InstitutionUsecase pending 校验异常: %v", err)
	}
	if in, err := instUC.EnsureInstitutionActive(context.Background(), activeInst.ID); err != nil || in.ID != activeInst.ID {
		t.Fatalf("InstitutionUsecase active 校验失败: %+v %v", in, err)
	}
}

func TestInstitutionAccountCreate_ValidationAndAudit(t *testing.T) {
	instRepo := newFakeRepo()
	inst := instRepo.seed(&Institution{Name: "正常机构", Status: StatusActive, CommissionRate: 1000})
	accountRepo := newFakeAccountRepo()
	rec := &fakeAuditRecorder{}
	uc := NewInstitutionAccountUsecase(accountRepo, instRepo, rec)
	adminID := uuid.New()
	ctx := adminContext(adminID)

	// 手机号格式校验
	for _, phone := range []string{"", "12345678901", "12800138000", "1380013800", "138001380000", "1380013800a"} {
		_, err := uc.CreateAccount(ctx, &InstitutionAccount{
			InstitutionID: inst.ID, LoginPhone: phone, Password: "Init@12345",
		})
		if errors.Reason(err) != errors.Reason(ErrInvalidInstitutionAccountParameter) {
			t.Fatalf("非法手机号 %q 应返回参数错误，实际=%v", phone, err)
		}
	}
	// 密码校验
	_, err := uc.CreateAccount(ctx, &InstitutionAccount{
		InstitutionID: inst.ID, LoginPhone: "13800138000", Password: "1234567",
	})
	if errors.Reason(err) != errors.Reason(ErrInvalidInstitutionAccountParameter) {
		t.Fatalf("短密码应返回参数错误，实际=%v", err)
	}
	// 参数为空 / 机构 ID 非法 / 机构不存在
	if _, err := uc.CreateAccount(ctx, nil); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionAccountParameter) {
		t.Fatalf("nil 输入错误异常: %v", err)
	}
	if _, err := uc.CreateAccount(ctx, &InstitutionAccount{
		InstitutionID: uuid.Nil, LoginPhone: "13800138000", Password: "Init@12345",
	}); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionID) {
		t.Fatalf("空机构 ID 错误异常: %v", err)
	}
	if _, err := uc.CreateAccount(ctx, &InstitutionAccount{
		InstitutionID: uuid.New(), LoginPhone: "13800138000", Password: "Init@12345",
	}); errors.Reason(err) != errors.Reason(ErrInstitutionNotFound) {
		t.Fatalf("不存在机构错误异常: %v", err)
	}
	// 显示名称超长
	longName := strings.Repeat("名", 51)
	if _, err := uc.CreateAccount(ctx, &InstitutionAccount{
		InstitutionID: inst.ID, LoginPhone: "13800138000", Password: "Init@12345", DisplayName: &longName,
	}); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionAccountParameter) {
		t.Fatalf("显示名称超长错误异常: %v", err)
	}

	// 创建成功：手机号裁剪、显示名称裁剪、密码 bcrypt 哈希、状态 active
	name := " 操作员甲 "
	created, err := uc.CreateAccount(ctx, &InstitutionAccount{
		InstitutionID: inst.ID,
		LoginPhone:    " 13800138000 ",
		Password:      "Init@12345",
		DisplayName:   &name,
	})
	if err != nil {
		t.Fatalf("创建机构账号失败: %v", err)
	}
	if created.ID == uuid.Nil || created.InstitutionID != inst.ID || created.LoginPhone != "13800138000" {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if created.DisplayName == nil || *created.DisplayName != "操作员甲" {
		t.Fatalf("显示名称未裁剪: %+v", created.DisplayName)
	}
	if created.Status != AccountStatusActive || created.Password != "" {
		t.Fatalf("状态/明文密码异常: %+v", created)
	}
	if created.PasswordHash == "" || created.PasswordHash == "Init@12345" {
		t.Fatalf("密码未哈希: %q", created.PasswordHash)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(created.PasswordHash), []byte("Init@12345")); err != nil {
		t.Fatalf("bcrypt 校验失败: %v", err)
	}
	entry := rec.lastAction()
	if entry == nil || entry.Action != audit.ActionInstitutionAccountCreate || entry.TargetID != created.ID.String() {
		t.Fatalf("创建审计异常: %+v", entry)
	}
	if entry.AdminID == nil || *entry.AdminID != adminID {
		t.Fatalf("创建审计应记录管理员 ID: %+v", entry.AdminID)
	}
	detail, _ := json.Marshal(entry.Detail)
	if strings.Contains(string(detail), "Init@12345") || strings.Contains(string(detail), created.PasswordHash) {
		t.Fatalf("创建审计不应包含密码: %s", detail)
	}

	// 重复手机号
	if _, err := uc.CreateAccount(ctx, &InstitutionAccount{
		InstitutionID: inst.ID, LoginPhone: "13800138000", Password: "Init@12345",
	}); errors.Reason(err) != errors.Reason(ErrInstitutionAccountPhoneExists) {
		t.Fatalf("重复手机号错误异常: %v", err)
	}
}

func TestInstitutionAccountAdminManagement(t *testing.T) {
	instRepo := newFakeRepo()
	inst := instRepo.seed(&Institution{Name: "正常机构", Status: StatusActive, CommissionRate: 1000})
	accountRepo := newFakeAccountRepo()
	rec := &fakeAuditRecorder{}
	uc := NewInstitutionAccountUsecase(accountRepo, instRepo, rec)
	adminID := uuid.New()
	ctx := adminContext(adminID)
	created := seedInstitutionAccount(t, accountRepo, inst.ID, "13800138000", "Init@12345", AccountStatusActive)
	other := seedInstitutionAccount(t, accountRepo, inst.ID, "13800138001", "Init@12345", AccountStatusActive)

	// 列表与详情
	got, err := uc.GetAccount(ctx, created.ID)
	if err != nil || got.ID != created.ID {
		t.Fatalf("详情查询失败: %+v %v", got, err)
	}
	if _, err := uc.GetAccount(ctx, uuid.Nil); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionAccountID) {
		t.Fatalf("空账号 ID 错误异常: %v", err)
	}
	if _, err := uc.GetAccount(ctx, uuid.New()); errors.Reason(err) != errors.Reason(ErrInstitutionAccountNotFound) {
		t.Fatalf("不存在账号错误异常: %v", err)
	}
	list, err := uc.ListAccounts(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("列表查询异常: len=%d err=%v", len(list), err)
	}

	// 更新显示名称（清空）与手机号
	updated, err := uc.UpdateAccount(ctx, &InstitutionAccount{
		ID:          created.ID,
		LoginPhone:  " 13800138009 ",
		DisplayName: nil,
	})
	if err != nil {
		t.Fatalf("更新账号失败: %v", err)
	}
	if updated.LoginPhone != "13800138009" || updated.DisplayName != nil {
		t.Fatalf("更新结果异常: %+v", updated)
	}
	entry := rec.lastAction()
	if entry == nil || entry.Action != audit.ActionInstitutionAccountUpdate || entry.TargetID != created.ID.String() {
		t.Fatalf("更新审计异常: %+v", entry)
	}
	if entry.AdminID == nil || *entry.AdminID != adminID {
		t.Fatalf("更新审计应记录管理员 ID: %+v", entry.AdminID)
	}
	// 更新为重复手机号
	if _, err := uc.UpdateAccount(ctx, &InstitutionAccount{
		ID: created.ID, LoginPhone: other.LoginPhone,
	}); errors.Reason(err) != errors.Reason(ErrInstitutionAccountPhoneExists) {
		t.Fatalf("更新重复手机号错误异常: %v", err)
	}
	// 更新非法手机号
	if _, err := uc.UpdateAccount(ctx, &InstitutionAccount{
		ID: created.ID, LoginPhone: "123",
	}); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionAccountParameter) {
		t.Fatalf("更新非法手机号错误异常: %v", err)
	}
	// 更新不存在账号
	if _, err := uc.UpdateAccount(ctx, &InstitutionAccount{
		ID: uuid.New(), LoginPhone: "13800138009",
	}); errors.Reason(err) != errors.Reason(ErrInstitutionAccountNotFound) {
		t.Fatalf("更新不存在账号错误异常: %v", err)
	}
	// 空手机号更新
	if _, err := uc.UpdateAccount(ctx, &InstitutionAccount{
		ID: created.ID, LoginPhone: "",
	}); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionAccountParameter) {
		t.Fatalf("更新空手机号错误异常: %v", err)
	}

	// 停用 / 启用
	disabled, err := uc.DisableAccount(ctx, created.ID)
	if err != nil || disabled.Status != AccountStatusDisabled {
		t.Fatalf("停用账号失败: %+v %v", disabled, err)
	}
	if e := rec.lastAction(); e == nil || e.Action != audit.ActionInstitutionAccountDisable {
		t.Fatalf("停用审计异常: %+v", e)
	}
	enabled, err := uc.EnableAccount(ctx, created.ID)
	if err != nil || enabled.Status != AccountStatusActive {
		t.Fatalf("启用账号失败: %+v %v", enabled, err)
	}
	if e := rec.lastAction(); e == nil || e.Action != audit.ActionInstitutionAccountEnable {
		t.Fatalf("启用审计异常: %+v", e)
	}
	if _, err := uc.DisableAccount(ctx, uuid.New()); errors.Reason(err) != errors.Reason(ErrInstitutionAccountNotFound) {
		t.Fatalf("停用不存在账号错误异常: %v", err)
	}

	// 重置密码
	if err := uc.ResetPassword(ctx, created.ID, "1234567"); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionAccountParameter) {
		t.Fatalf("重置短密码错误异常: %v", err)
	}
	if err := uc.ResetPassword(ctx, uuid.New(), "NewPass@123"); errors.Reason(err) != errors.Reason(ErrInstitutionAccountNotFound) {
		t.Fatalf("重置不存在账号错误异常: %v", err)
	}
	if err := uc.ResetPassword(ctx, created.ID, "NewPass@123"); err != nil {
		t.Fatalf("重置密码失败: %v", err)
	}
	entry = rec.lastAction()
	if entry == nil || entry.Action != audit.ActionInstitutionAccountResetPassword {
		t.Fatalf("重置密码审计异常: %+v", entry)
	}
	detail, _ := json.Marshal(entry.Detail)
	if strings.Contains(string(detail), "NewPass@123") {
		t.Fatalf("重置密码审计不应包含明文密码: %s", detail)
	}
	if _, _, err := uc.Login(ctx, updated.LoginPhone, "Init@12345"); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionCredentials) {
		t.Fatalf("旧密码应登录失败，实际=%v", err)
	}
	if acct, _, err := uc.Login(ctx, updated.LoginPhone, "NewPass@123"); err != nil || acct.ID != created.ID {
		t.Fatalf("新密码应登录成功: %+v %v", acct, err)
	}

	// 登出审计
	if err := uc.Logout(ctx, created.ID, inst.ID); err != nil {
		t.Fatalf("登出失败: %v", err)
	}
	entry = rec.lastAction()
	if entry == nil || entry.Action != audit.ActionInstitutionLogout || entry.TargetID != created.ID.String() {
		t.Fatalf("登出审计异常: %+v", entry)
	}
	if err := uc.Logout(ctx, uuid.New(), inst.ID); errors.Reason(err) != errors.Reason(ErrInstitutionAccountNotFound) {
		t.Fatalf("登出不存在账号错误异常: %v", err)
	}
}

// 确保错误 reason 与 proto 枚举一致。
func TestInstitutionAccountErrorReasonsMatchAPI(t *testing.T) {
	pairs := []struct {
		err  error
		want institutionv1.ErrorReason
	}{
		{ErrInstitutionAccountNotFound, institutionv1.ErrorReason_INSTITUTION_ACCOUNT_NOT_FOUND},
		{ErrInvalidInstitutionAccountID, institutionv1.ErrorReason_INVALID_INSTITUTION_ACCOUNT_ID},
		{ErrInvalidInstitutionAccountParameter, institutionv1.ErrorReason_INVALID_INSTITUTION_ACCOUNT_PARAMETER},
		{ErrInstitutionAccountPhoneExists, institutionv1.ErrorReason_INSTITUTION_ACCOUNT_PHONE_EXISTS},
		{ErrInstitutionAccountDisabled, institutionv1.ErrorReason_INSTITUTION_ACCOUNT_DISABLED},
		{ErrInvalidInstitutionCredentials, institutionv1.ErrorReason_INVALID_INSTITUTION_CREDENTIALS},
		{ErrInstitutionDisabled, institutionv1.ErrorReason_INSTITUTION_DISABLED},
	}
	for _, p := range pairs {
		if got := errors.Reason(p.err); got != p.want.String() {
			t.Fatalf("reason=%q，期望 %q", got, p.want.String())
		}
	}
}
