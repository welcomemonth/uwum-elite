package institution

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// fakePayoutRepo 是内存版收款账户仓储，模拟部分唯一索引与事务语义。
type fakePayoutRepo struct {
	items                map[uuid.UUID]*InstitutionPayoutAccount
	order                []uuid.UUID
	forceDefaultConflict bool
}

func newFakePayoutRepo() *fakePayoutRepo {
	return &fakePayoutRepo{items: make(map[uuid.UUID]*InstitutionPayoutAccount)}
}

func clonePayoutAccount(a *InstitutionPayoutAccount) *InstitutionPayoutAccount {
	if a == nil {
		return nil
	}
	out := *a
	cloneStr := func(v *string) *string {
		if v == nil {
			return nil
		}
		s := *v
		return &s
	}
	out.WxAppID = cloneStr(a.WxAppID)
	out.WxOpenID = cloneStr(a.WxOpenID)
	out.BankName = cloneStr(a.BankName)
	out.BankAccount = cloneStr(a.BankAccount)
	out.BankHolder = cloneStr(a.BankHolder)
	return &out
}

func (r *fakePayoutRepo) seed(a *InstitutionPayoutAccount) *InstitutionPayoutAccount {
	c := clonePayoutAccount(a)
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	if c.Status == "" {
		c.Status = PayoutStatusActive
	}
	now := time.Now().UTC()
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	r.items[c.ID] = c
	r.order = append(r.order, c.ID)
	return clonePayoutAccount(c)
}

func (r *fakePayoutRepo) activeDefault(institutionID uuid.UUID, exclude uuid.UUID) *InstitutionPayoutAccount {
	for _, item := range r.items {
		if item.InstitutionID == institutionID && item.IsDefault && item.Status == PayoutStatusActive && item.ID != exclude {
			return item
		}
	}
	return nil
}

func (r *fakePayoutRepo) FindByID(_ context.Context, id uuid.UUID) (*InstitutionPayoutAccount, error) {
	a, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	return clonePayoutAccount(a), nil
}

func (r *fakePayoutRepo) FindDefaultByInstitution(_ context.Context, institutionID uuid.UUID) (*InstitutionPayoutAccount, error) {
	item := r.activeDefault(institutionID, uuid.Nil)
	if item == nil {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	return clonePayoutAccount(item), nil
}

func (r *fakePayoutRepo) ListAll(_ context.Context, _ ...biz.ListOption) ([]*InstitutionPayoutAccount, error) {
	out := make([]*InstitutionPayoutAccount, 0, len(r.order))
	for _, id := range r.order {
		if item, ok := r.items[id]; ok {
			out = append(out, clonePayoutAccount(item))
		}
	}
	return out, nil
}

func (r *fakePayoutRepo) ListByInstitution(_ context.Context, institutionID uuid.UUID, _ ...biz.ListOption) ([]*InstitutionPayoutAccount, error) {
	out := make([]*InstitutionPayoutAccount, 0)
	for _, id := range r.order {
		item, ok := r.items[id]
		if ok && item.InstitutionID == institutionID {
			out = append(out, clonePayoutAccount(item))
		}
	}
	return out, nil
}

func (r *fakePayoutRepo) Create(_ context.Context, in *InstitutionPayoutAccount) (*InstitutionPayoutAccount, error) {
	c := clonePayoutAccount(in)
	if c.Status == "" {
		c.Status = PayoutStatusActive
	}
	if c.IsDefault && c.Status == PayoutStatusActive {
		if other := r.activeDefault(c.InstitutionID, uuid.Nil); other != nil {
			other.IsDefault = false
			other.UpdatedAt = time.Now().UTC()
		}
	}
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	now := time.Now().UTC()
	c.CreatedAt = now
	c.UpdatedAt = now
	r.items[c.ID] = c
	r.order = append(r.order, c.ID)
	return clonePayoutAccount(c), nil
}

func (r *fakePayoutRepo) Update(_ context.Context, in *InstitutionPayoutAccount) (*InstitutionPayoutAccount, error) {
	cur, ok := r.items[in.ID]
	if !ok {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	if in.IsDefault && in.Status == PayoutStatusActive && r.forceDefaultConflict {
		return nil, ErrInstitutionPayoutAccountDefaultConflict
	}
	if in.IsDefault && in.Status == PayoutStatusActive {
		if other := r.activeDefault(in.InstitutionID, in.ID); other != nil {
			return nil, ErrInstitutionPayoutAccountDefaultConflict
		}
	}
	updated := clonePayoutAccount(in)
	updated.CreatedAt = cur.CreatedAt
	updated.UpdatedAt = time.Now().UTC()
	r.items[in.ID] = updated
	return clonePayoutAccount(updated), nil
}

func (r *fakePayoutRepo) Disable(_ context.Context, institutionID, id uuid.UUID, now time.Time) (*InstitutionPayoutAccount, error) {
	cur, ok := r.items[id]
	if !ok || cur.InstitutionID != institutionID {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	cur.Status = PayoutStatusDisabled
	cur.IsDefault = false
	cur.UpdatedAt = now
	return clonePayoutAccount(cur), nil
}

func (r *fakePayoutRepo) SetDefault(_ context.Context, institutionID, id uuid.UUID, now time.Time) (*InstitutionPayoutAccount, error) {
	if r.forceDefaultConflict {
		return nil, ErrInstitutionPayoutAccountDefaultConflict
	}
	cur, ok := r.items[id]
	if !ok || cur.InstitutionID != institutionID {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	if cur.Status != PayoutStatusActive {
		return nil, ErrInstitutionPayoutAccountDisabled
	}
	for _, item := range r.items {
		if item.InstitutionID == institutionID && item.IsDefault && item.Status == PayoutStatusActive && item.ID != id {
			item.IsDefault = false
			item.UpdatedAt = now
		}
	}
	cur.IsDefault = true
	cur.UpdatedAt = now
	return clonePayoutAccount(cur), nil
}

func (r *fakePayoutRepo) SetVerified(_ context.Context, id uuid.UUID, verified bool, now time.Time) (*InstitutionPayoutAccount, error) {
	cur, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionPayoutAccountNotFound
	}
	cur.Verified = verified
	cur.UpdatedAt = now
	return clonePayoutAccount(cur), nil
}

// payoutFixture 准备机构、账号与收款账户用例。
type payoutFixture struct {
	instRepo   *fakeInstitutionRepo
	acctRepo   *fakeAccountRepo
	payoutRepo *fakePayoutRepo
	rec        *fakeAuditRecorder
	instUC     *InstitutionAccountUsecase
	uc         *InstitutionPayoutAccountUsecase
}

func newPayoutFixture() *payoutFixture {
	instRepo := newFakeRepo()
	acctRepo := newFakeAccountRepo()
	payoutRepo := newFakePayoutRepo()
	rec := &fakeAuditRecorder{}
	instUC := NewInstitutionAccountUsecase(acctRepo, instRepo, rec)
	uc := NewInstitutionPayoutAccountUsecase(payoutRepo, instUC, rec)
	return &payoutFixture{
		instRepo: instRepo, acctRepo: acctRepo, payoutRepo: payoutRepo, rec: rec,
		instUC: instUC, uc: uc,
	}
}

func (f *payoutFixture) activeInstitution(name, phone string) (*Institution, *InstitutionAccount) {
	inst := f.instRepo.seed(&Institution{Name: name, Status: StatusActive, CommissionRate: 1000})
	hashed := "$2a$10$abcdefghijklmnopqrstuv"
	acct := f.acctRepo.seed(&InstitutionAccount{
		InstitutionID: inst.ID,
		LoginPhone:    phone,
		PasswordHash:  hashed,
		Status:        AccountStatusActive,
	})
	return inst, acct
}

func wxAccount(institutionID uuid.UUID, appID, openID, payee string) *InstitutionPayoutAccount {
	return &InstitutionPayoutAccount{
		InstitutionID: institutionID,
		Channel:       ChannelWxTransfer,
		WxAppID:       strPtr(appID),
		WxOpenID:      strPtr(openID),
		PayeeName:     payee,
	}
}

func bankAccount(institutionID uuid.UUID, bankName, account, holder, payee string) *InstitutionPayoutAccount {
	return &InstitutionPayoutAccount{
		InstitutionID: institutionID,
		Channel:       ChannelBankTransfer,
		PayeeName:     payee,
		BankName:      strPtr(bankName),
		BankAccount:   strPtr(account),
		BankHolder:    strPtr(holder),
	}
}

func requirePayoutReason(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", errors.Reason(want))
	}
	if errors.Reason(err) != errors.Reason(want) {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", errors.Reason(want), errors.Reason(err), err)
	}
}

func TestPayoutAccountCreate_ChannelValidationAndAuditMasking(t *testing.T) {
	f := newPayoutFixture()
	inst, acct := f.activeInstitution("正常机构", "13800138000")
	ctx := context.Background()

	// 渠道与必填字段校验
	invalidCases := []*InstitutionPayoutAccount{
		{Channel: "", PayeeName: "张三"},
		{Channel: "alipay", PayeeName: "张三"},
		{Channel: ChannelWxTransfer, PayeeName: "张三"}, // 缺 wx_app_id / wx_openid
		{Channel: ChannelWxTransfer, WxAppID: strPtr("wx-app"), PayeeName: "张三"},
		{Channel: ChannelWxTransfer, WxOpenID: strPtr("oUpF8uMuAJO_M2pxb1Q9zNjWeS6o"), PayeeName: "张三"},
		{Channel: ChannelWxTransfer, WxAppID: strPtr("wx-app"), WxOpenID: strPtr("oUpF8uMuAJO_M2pxb1Q9zNjWeS6o")}, // 缺 payee_name
		{Channel: ChannelBankTransfer, PayeeName: "张三"},
		{Channel: ChannelBankTransfer, PayeeName: "张三", BankName: strPtr("招商银行")},
		{Channel: ChannelBankTransfer, PayeeName: "张三", BankName: strPtr("招商银行"), BankAccount: strPtr("6222021234567890123")},
		{Channel: ChannelBankTransfer, PayeeName: "张三", BankName: strPtr("招商银行"), BankHolder: strPtr("李四")},
	}
	for _, in := range invalidCases {
		_, err := f.uc.Create(ctx, acct.ID, inst.ID, in)
		requirePayoutReason(t, err, ErrInvalidInstitutionPayoutAccountParameter)
	}
	if _, err := f.uc.Create(ctx, acct.ID, inst.ID, nil); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionPayoutAccountParameter) {
		t.Fatalf("nil 输入应返回参数错误: %v", err)
	}
	// 字段超长
	long := strings.Repeat("字", 51)
	_, err := f.uc.Create(ctx, acct.ID, inst.ID, &InstitutionPayoutAccount{
		Channel: ChannelWxTransfer, WxAppID: strPtr("wx-app"), WxOpenID: strPtr("openid-1234567890"), PayeeName: long,
	})
	requirePayoutReason(t, err, ErrInvalidInstitutionPayoutAccountParameter)

	// wx_transfer 创建成功：裁剪空白、忽略 bank 字段、强制 verified=false、审计脱敏
	wxIn := &InstitutionPayoutAccount{
		Channel:     " wx_transfer ",
		WxAppID:     strPtr(" wxapp-123 "),
		WxOpenID:    strPtr(" oUpF8uMuAJO_M2pxb1Q9zNjWeS6o "),
		PayeeName:   " 张三丰 ",
		BankName:    strPtr("不应保留银行"),
		BankAccount: strPtr("6222021234567890123"),
		BankHolder:  strPtr("李四"),
		Verified:    true,
	}
	created, err := f.uc.Create(ctx, acct.ID, inst.ID, wxIn)
	if err != nil {
		t.Fatalf("创建 wx_transfer 账户失败: %v", err)
	}
	if created.InstitutionID != inst.ID || created.Channel != ChannelWxTransfer || created.Status != PayoutStatusActive {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if created.WxAppID == nil || *created.WxAppID != "wxapp-123" ||
		created.WxOpenID == nil || *created.WxOpenID != "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o" ||
		created.PayeeName != "张三丰" {
		t.Fatalf("字段归一化异常: %+v", created)
	}
	if created.BankName != nil || created.BankAccount != nil || created.BankHolder != nil {
		t.Fatalf("wx_transfer 不应保留对公字段: %+v", created)
	}
	if created.Verified {
		t.Fatal("机构端创建不得直接设置 verified=true")
	}
	if created.IsDefault {
		t.Fatal("未指定默认时 is_default 应为 false")
	}
	entry := f.rec.lastAction()
	if entry == nil || entry.Action != audit.ActionInstitutionPayoutAccountCreate ||
		entry.TargetType != "institution_payout_account" || entry.TargetID != created.ID.String() || entry.AdminID != nil {
		t.Fatalf("创建审计条目异常: %+v", entry)
	}
	detail, _ := json.Marshal(entry.Detail)
	raw := string(detail)
	if strings.Contains(raw, "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o") || strings.Contains(raw, "张三丰") {
		t.Fatalf("审计详情不应包含明文收款信息: %s", raw)
	}
	if !strings.Contains(raw, "oUpF****eS6o") || !strings.Contains(raw, "张**") {
		t.Fatalf("审计详情应包含脱敏字段: %s", raw)
	}

	// bank_transfer 创建成功：清理 wx 字段、账号去空白、支持 is_default
	bankIn := &InstitutionPayoutAccount{
		Channel:     ChannelBankTransfer,
		WxAppID:     strPtr("wx-should-clear"),
		WxOpenID:    strPtr("openid-should-clear"),
		PayeeName:   "李四",
		BankName:    strPtr(" 招商银行北京分行 "),
		BankAccount: strPtr(" 6222 0212 3456 7890 123 "),
		BankHolder:  strPtr(" 李四 "),
		IsDefault:   true,
	}
	bankCreated, err := f.uc.Create(ctx, acct.ID, inst.ID, bankIn)
	if err != nil {
		t.Fatalf("创建 bank_transfer 账户失败: %v", err)
	}
	if bankCreated.WxAppID != nil || bankCreated.WxOpenID != nil {
		t.Fatalf("bank_transfer 不应保留 wx 字段: %+v", bankCreated)
	}
	if bankCreated.BankName == nil || *bankCreated.BankName != "招商银行北京分行" ||
		bankCreated.BankAccount == nil || *bankCreated.BankAccount != "6222021234567890123" ||
		bankCreated.BankHolder == nil || *bankCreated.BankHolder != "李四" {
		t.Fatalf("对公字段归一化异常: %+v", bankCreated)
	}
	if !bankCreated.IsDefault || bankCreated.Verified {
		t.Fatalf("默认/核验状态异常: %+v", bankCreated)
	}
	detail, _ = json.Marshal(f.rec.lastAction().Detail)
	raw = string(detail)
	if strings.Contains(raw, "6222021234567890123") || strings.Contains(raw, "李四") {
		t.Fatalf("对公审计详情不应包含明文账号/户名: %s", raw)
	}
	if !strings.Contains(raw, "****0123") {
		t.Fatalf("对公审计详情应包含脱敏账号: %s", raw)
	}
}

func TestPayoutAccountCreate_RequiresActiveInstitutionAndAccount(t *testing.T) {
	f := newPayoutFixture()
	pendingInst := f.instRepo.seed(&Institution{Name: "待审核机构", Status: StatusPending, CommissionRate: 1000})
	disabledInst := f.instRepo.seed(&Institution{Name: "停用机构", Status: StatusDisabled, CommissionRate: 1000})
	activeInst, activeAcct := f.activeInstitution("正常机构", "13800138001")
	pendingAcct := seedInstitutionAccount(t, f.acctRepo, pendingInst.ID, "13800138002", "Init@12345", AccountStatusActive)
	disabledAcct := seedInstitutionAccount(t, f.acctRepo, activeInst.ID, "13800138003", "Init@12345", AccountStatusDisabled)
	disabledInstAcct := seedInstitutionAccount(t, f.acctRepo, disabledInst.ID, "13800138004", "Init@12345", AccountStatusActive)
	ctx := context.Background()
	in := wxAccount(activeInst.ID, "wx-app", "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "张三")

	_, err := f.uc.Create(ctx, pendingAcct.ID, pendingInst.ID, in)
	requirePayoutReason(t, err, ErrInstitutionNotActive)
	_, err = f.uc.Create(ctx, disabledInstAcct.ID, disabledInst.ID, in)
	requirePayoutReason(t, err, ErrInstitutionNotActive)
	_, err = f.uc.Create(ctx, disabledAcct.ID, activeInst.ID, in)
	requirePayoutReason(t, err, ErrInstitutionAccountDisabled)
	// 账号与机构不匹配
	_, err = f.uc.Create(ctx, activeAcct.ID, pendingInst.ID, in)
	requirePayoutReason(t, err, ErrInstitutionAccountNotFound)
	// active 账号 + active 机构：即使传入其他 institution_id 也强制归属 token 机构
	created, err := f.uc.Create(ctx, activeAcct.ID, activeInst.ID, wxAccount(uuid.New(), "wx-app", "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "张三"))
	if err != nil {
		t.Fatalf("正常机构创建失败: %v", err)
	}
	if created.InstitutionID != activeInst.ID {
		t.Fatalf("institution_id 必须取自 token: %+v", created)
	}
}

func TestPayoutAccountUpdate_ScopingAndVerifyReset(t *testing.T) {
	f := newPayoutFixture()
	instA, acctA := f.activeInstitution("机构A", "13800138010")
	instB, acctB := f.activeInstitution("机构B", "13800138011")
	ctx := context.Background()

	created, err := f.uc.Create(ctx, acctA.ID, instA.ID, wxAccount(instA.ID, "wx-app", "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "张三"))
	if err != nil {
		t.Fatalf("创建账户失败: %v", err)
	}
	if _, err := f.uc.Verify(adminContext(uuid.New()), created.ID, true); err != nil {
		t.Fatalf("核验账户失败: %v", err)
	}
	beforeCount := len(f.rec.entries)

	// 跨机构更新 -> NotFound
	_, err = f.uc.Update(ctx, acctB.ID, instB.ID, created.ID, wxAccount(instB.ID, "wx-app", "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "李四"))
	requirePayoutReason(t, err, ErrInstitutionPayoutAccountNotFound)
	// 非法字段
	_, err = f.uc.Update(ctx, acctA.ID, instA.ID, created.ID, &InstitutionPayoutAccount{Channel: ChannelBankTransfer, PayeeName: "张三"})
	requirePayoutReason(t, err, ErrInvalidInstitutionPayoutAccountParameter)
	// 不存在 ID
	_, err = f.uc.Update(ctx, acctA.ID, instA.ID, uuid.New(), wxAccount(instA.ID, "wx-app", "openid-1234567890", "张三"))
	requirePayoutReason(t, err, ErrInstitutionPayoutAccountNotFound)

	// 内容未变化时保留 verified
	same, err := f.uc.Update(ctx, acctA.ID, instA.ID, created.ID, wxAccount(instA.ID, "wx-app", "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "张三"))
	if err != nil {
		t.Fatalf("无变化更新失败: %v", err)
	}
	if !same.Verified {
		t.Fatal("收款字段未变化时应保留 verified")
	}
	// 修改收款字段后重置 verified=false，并写审计
	updated, err := f.uc.Update(ctx, acctA.ID, instA.ID, created.ID, &InstitutionPayoutAccount{
		Channel:   ChannelWxTransfer,
		WxAppID:   strPtr("wx-app-new"),
		WxOpenID:  strPtr("oNewOpenID1234567890abcd"),
		PayeeName: "王五",
		IsDefault: true,
		Verified:  true,
	})
	if err != nil {
		t.Fatalf("更新账户失败: %v", err)
	}
	if updated.Verified || updated.IsDefault || updated.WxOpenID == nil || *updated.WxOpenID != "oNewOpenID1234567890abcd" {
		t.Fatalf("更新结果异常: %+v", updated)
	}
	if len(f.rec.entries) != beforeCount+2 {
		t.Fatalf("更新审计数量异常: %d", len(f.rec.entries)-beforeCount)
	}
	last := f.rec.lastAction()
	if last.Action != audit.ActionInstitutionPayoutAccountUpdate || last.AdminID != nil {
		t.Fatalf("更新审计异常: %+v", last)
	}
	detail, _ := json.Marshal(last.Detail)
	if strings.Contains(string(detail), "oNewOpenID1234567890abcd") || strings.Contains(string(detail), "王五") {
		t.Fatalf("更新审计不应包含明文: %s", detail)
	}

	// 修改为对公渠道会清空 wx 字段并重置 verified
	switched, err := f.uc.Update(ctx, acctA.ID, instA.ID, created.ID, bankAccount(instA.ID, "工商银行", "6222021234567890123", "王五", "王五"))
	if err != nil {
		t.Fatalf("切换渠道失败: %v", err)
	}
	if switched.Channel != ChannelBankTransfer || switched.WxAppID != nil || switched.WxOpenID != nil || switched.BankAccount == nil {
		t.Fatalf("渠道切换字段异常: %+v", switched)
	}
	if switched.Verified {
		t.Fatal("切换渠道后 verified 应为 false")
	}

	// 停用账户不可更新
	if _, err := f.uc.Disable(ctx, acctA.ID, instA.ID, created.ID); err != nil {
		t.Fatalf("停用账户失败: %v", err)
	}
	_, err = f.uc.Update(ctx, acctA.ID, instA.ID, created.ID, bankAccount(instA.ID, "工商银行", "6222021234567890999", "王五", "王五"))
	requirePayoutReason(t, err, ErrInstitutionPayoutAccountDisabled)
}

func TestPayoutAccountSetDefaultAndDisable(t *testing.T) {
	f := newPayoutFixture()
	instA, acctA := f.activeInstitution("机构A", "13800138020")
	instB, acctB := f.activeInstitution("机构B", "13800138021")
	ctx := context.Background()

	first, err := f.uc.Create(ctx, acctA.ID, instA.ID, &InstitutionPayoutAccount{
		Channel: ChannelWxTransfer, WxAppID: strPtr("wx-app"), WxOpenID: strPtr("oUpF8uMuAJO_M2pxb1Q9zNjWeS6o"),
		PayeeName: "张三", IsDefault: true,
	})
	if err != nil {
		t.Fatalf("创建默认账户失败: %v", err)
	}
	second, err := f.uc.Create(ctx, acctA.ID, instA.ID, wxAccount(instA.ID, "wx-app", "oSecondOpenID1234567890", "李四"))
	if err != nil {
		t.Fatalf("创建第二账户失败: %v", err)
	}
	other, err := f.uc.Create(ctx, acctB.ID, instB.ID, &InstitutionPayoutAccount{
		Channel: ChannelWxTransfer, WxAppID: strPtr("wx-app"), WxOpenID: strPtr("oOtherOpenID1234567890"), PayeeName: "王五", IsDefault: true,
	})
	if err != nil {
		t.Fatalf("创建其他机构账户失败: %v", err)
	}

	// 设默认：旧默认取消、新默认生效，仅一条 active 默认
	switched, err := f.uc.SetDefault(ctx, acctA.ID, instA.ID, second.ID)
	if err != nil {
		t.Fatalf("设默认失败: %v", err)
	}
	if !switched.IsDefault || switched.Status != PayoutStatusActive {
		t.Fatalf("设默认结果异常: %+v", switched)
	}
	old, _ := f.payoutRepo.FindByID(ctx, first.ID)
	if old.IsDefault {
		t.Fatalf("旧默认应被取消: %+v", old)
	}
	def, err := f.uc.FindDefaultByInstitution(ctx, instA.ID)
	if err != nil || def.ID != second.ID {
		t.Fatalf("默认账户查询异常: %+v err=%v", def, err)
	}
	// 其他机构默认不受影响
	if otherDef, err := f.uc.FindDefaultByInstitution(ctx, instB.ID); err != nil || otherDef.ID != other.ID {
		t.Fatalf("其他机构默认不应受影响: %+v err=%v", otherDef, err)
	}
	entry := f.rec.lastAction()
	if entry.Action != audit.ActionInstitutionPayoutAccountSetDefault || entry.TargetID != second.ID.String() {
		t.Fatalf("设默认审计异常: %+v", entry)
	}
	detail, _ := json.Marshal(entry.Detail)
	if strings.Contains(string(detail), "oSecondOpenID1234567890") || strings.Contains(string(detail), "李四") {
		t.Fatalf("设默认审计不应包含明文: %s", detail)
	}

	// 跨机构设默认 -> NotFound
	_, err = f.uc.SetDefault(ctx, acctA.ID, instA.ID, other.ID)
	requirePayoutReason(t, err, ErrInstitutionPayoutAccountNotFound)
	// 部分唯一冲突映射
	f.payoutRepo.forceDefaultConflict = true
	_, err = f.uc.SetDefault(ctx, acctA.ID, instA.ID, first.ID)
	requirePayoutReason(t, err, ErrInstitutionPayoutAccountDefaultConflict)
	f.payoutRepo.forceDefaultConflict = false

	// 停用默认账户：status=disabled 且 is_default=false
	disabled, err := f.uc.Disable(ctx, acctA.ID, instA.ID, second.ID)
	if err != nil {
		t.Fatalf("停用失败: %v", err)
	}
	if disabled.Status != PayoutStatusDisabled || disabled.IsDefault {
		t.Fatalf("停用结果异常: %+v", disabled)
	}
	if _, err := f.uc.FindDefaultByInstitution(ctx, instA.ID); errors.Reason(err) != errors.Reason(ErrInstitutionPayoutAccountNotFound) {
		t.Fatalf("停用后不应再有默认账户: %v", err)
	}
	// 停用幂等，不重复写审计
	entriesAfterDisable := len(f.rec.entries)
	again, err := f.uc.Disable(ctx, acctA.ID, instA.ID, second.ID)
	if err != nil || again.Status != PayoutStatusDisabled {
		t.Fatalf("重复停用应幂等: %+v err=%v", again, err)
	}
	if len(f.rec.entries) != entriesAfterDisable {
		t.Fatal("重复停用不应重复写审计")
	}
	// 停用账户不可设默认
	_, err = f.uc.SetDefault(ctx, acctA.ID, instA.ID, second.ID)
	requirePayoutReason(t, err, ErrInstitutionPayoutAccountDisabled)
	// 跨机构停用 -> NotFound
	_, err = f.uc.Disable(ctx, acctA.ID, instA.ID, other.ID)
	requirePayoutReason(t, err, ErrInstitutionPayoutAccountNotFound)
}

func TestPayoutAccountListGet_ReadScoping(t *testing.T) {
	f := newPayoutFixture()
	instA, acctA := f.activeInstitution("机构A", "13800138030")
	instB, acctB := f.activeInstitution("机构B", "13800138031")
	pendingInst := f.instRepo.seed(&Institution{Name: "待审核机构", Status: StatusPending, CommissionRate: 1000})
	pendingAcct := seedInstitutionAccount(t, f.acctRepo, pendingInst.ID, "13800138032", "Init@12345", AccountStatusActive)
	disabledInst := f.instRepo.seed(&Institution{Name: "停用机构", Status: StatusDisabled, CommissionRate: 1000})
	disabledInstAcct := seedInstitutionAccount(t, f.acctRepo, disabledInst.ID, "13800138033", "Init@12345", AccountStatusActive)
	disabledAcct := seedInstitutionAccount(t, f.acctRepo, instA.ID, "13800138034", "Init@12345", AccountStatusDisabled)
	ctx := context.Background()

	a1, err := f.uc.Create(ctx, acctA.ID, instA.ID, wxAccount(instA.ID, "wx-app", "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "张三"))
	if err != nil {
		t.Fatal(err)
	}
	b1, err := f.uc.Create(ctx, acctB.ID, instB.ID, wxAccount(instB.ID, "wx-app", "oOtherOpenID1234567890", "李四"))
	if err != nil {
		t.Fatal(err)
	}

	list, err := f.uc.List(ctx, acctA.ID, instA.ID)
	if err != nil {
		t.Fatalf("列表失败: %v", err)
	}
	if len(list) != 1 || list[0].ID != a1.ID {
		t.Fatalf("机构列表应只返回本机构账户: %+v", list)
	}
	got, err := f.uc.Get(ctx, acctA.ID, instA.ID, a1.ID)
	if err != nil || got.ID != a1.ID {
		t.Fatalf("详情查询失败: %+v err=%v", got, err)
	}
	// 跨机构详情 -> NotFound
	_, err = f.uc.Get(ctx, acctA.ID, instA.ID, b1.ID)
	requirePayoutReason(t, err, ErrInstitutionPayoutAccountNotFound)
	// 非法 ID
	_, err = f.uc.Get(ctx, acctA.ID, instA.ID, uuid.Nil)
	requirePayoutReason(t, err, ErrInvalidInstitutionPayoutAccountID)
	_, err = f.uc.Get(ctx, acctA.ID, instA.ID, uuid.New())
	requirePayoutReason(t, err, ErrInstitutionPayoutAccountNotFound)

	// pending 机构可读取（写操作才要求 active）
	if _, err := f.uc.Create(ctx, pendingAcct.ID, pendingInst.ID, wxAccount(pendingInst.ID, "wx-app", "oPendingOpenID12345678", "王五")); errors.Reason(err) != errors.Reason(ErrInstitutionNotActive) {
		t.Fatalf("pending 机构写操作应被拒绝: %v", err)
	}
	f.payoutRepo.seed(wxAccount(pendingInst.ID, "wx-app", "oPendingOpenID12345678", "王五"))
	if list, err := f.uc.List(ctx, pendingAcct.ID, pendingInst.ID); err != nil || len(list) != 1 {
		t.Fatalf("pending 机构应可读取列表: %+v err=%v", list, err)
	}
	// 停用机构/停用账号读取被拒绝
	_, err = f.uc.List(ctx, disabledInstAcct.ID, disabledInst.ID)
	requirePayoutReason(t, err, ErrInstitutionDisabled)
	_, err = f.uc.List(ctx, disabledAcct.ID, instA.ID)
	requirePayoutReason(t, err, ErrInstitutionAccountDisabled)
}

func TestPayoutAccountAdminVerifyAndT10Lookup(t *testing.T) {
	f := newPayoutFixture()
	instA, acctA := f.activeInstitution("机构A", "13800138040")
	instB, acctB := f.activeInstitution("机构B", "13800138041")
	ctx := context.Background()
	adminID := uuid.New()
	adminCtx := adminContext(adminID)

	a1, err := f.uc.Create(ctx, acctA.ID, instA.ID, wxAccount(instA.ID, "wx-app", "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o", "张三"))
	if err != nil {
		t.Fatal(err)
	}
	b1, err := f.uc.Create(ctx, acctB.ID, instB.ID, bankAccount(instB.ID, "招商银行", "6222021234567890123", "李四", "李四"))
	if err != nil {
		t.Fatal(err)
	}

	// 后台列表与详情跨机构可见
	all, err := f.uc.ListAll(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("后台列表异常: %+v err=%v", all, err)
	}
	got, err := f.uc.GetByID(ctx, b1.ID)
	if err != nil || got.InstitutionID != instB.ID {
		t.Fatalf("后台详情异常: %+v err=%v", got, err)
	}
	if _, err := f.uc.GetByID(ctx, uuid.Nil); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionPayoutAccountID) {
		t.Fatalf("非法 ID 错误异常: %v", err)
	}
	if _, err := f.uc.GetByID(ctx, uuid.New()); errors.Reason(err) != errors.Reason(ErrInstitutionPayoutAccountNotFound) {
		t.Fatalf("不存在错误异常: %v", err)
	}

	// 后台核验 true/false 并写审计（admin_id 来自上下文）
	verified, err := f.uc.Verify(adminCtx, a1.ID, true)
	if err != nil || !verified.Verified {
		t.Fatalf("核验 true 失败: %+v err=%v", verified, err)
	}
	entry := f.rec.lastAction()
	if entry.Action != audit.ActionInstitutionPayoutAccountVerify || entry.TargetType != "institution_payout_account" ||
		entry.TargetID != a1.ID.String() || entry.AdminID == nil || *entry.AdminID != adminID {
		t.Fatalf("核验审计异常: %+v", entry)
	}
	detail, _ := json.Marshal(entry.Detail)
	if !strings.Contains(string(detail), `"verified":true`) || strings.Contains(string(detail), "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o") {
		t.Fatalf("核验审计详情异常: %s", detail)
	}
	unverified, err := f.uc.Verify(adminCtx, a1.ID, false)
	if err != nil || unverified.Verified {
		t.Fatalf("取消核验失败: %+v err=%v", unverified, err)
	}
	if _, err := f.uc.Verify(adminCtx, uuid.New(), true); errors.Reason(err) != errors.Reason(ErrInstitutionPayoutAccountNotFound) {
		t.Fatalf("核验不存在账户错误异常: %v", err)
	}

	// T10 提现快照使用：按机构查询默认账户返回原始（未脱敏）字段
	if _, err := f.uc.FindDefaultByInstitution(ctx, instA.ID); errors.Reason(err) != errors.Reason(ErrInstitutionPayoutAccountNotFound) {
		t.Fatalf("无默认账户错误异常: %v", err)
	}
	if _, err := f.uc.FindDefaultByInstitution(ctx, uuid.Nil); errors.Reason(err) != errors.Reason(ErrInvalidInstitutionID) {
		t.Fatalf("空机构 ID 错误异常: %v", err)
	}
	if _, err := f.uc.SetDefault(ctx, acctB.ID, instB.ID, b1.ID); err != nil {
		t.Fatalf("设默认失败: %v", err)
	}
	snap, err := f.uc.FindDefaultByInstitution(ctx, instB.ID)
	if err != nil {
		t.Fatalf("查询默认账户失败: %v", err)
	}
	if snap.InstitutionID != instB.ID || snap.Channel != ChannelBankTransfer ||
		snap.BankAccount == nil || *snap.BankAccount != "6222021234567890123" ||
		snap.BankHolder == nil || *snap.BankHolder != "李四" || snap.PayeeName != "李四" {
		t.Fatalf("提现快照应返回原始收款字段: %+v", snap)
	}
}
