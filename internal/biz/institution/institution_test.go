package institution

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

// fakeInstitutionRepo 是内存版仓储，用于隔离测试 biz 规则。
type fakeInstitutionRepo struct {
	items  map[uuid.UUID]*Institution
	byName map[string]uuid.UUID
	byCode map[string]uuid.UUID
}

func newFakeRepo() *fakeInstitutionRepo {
	return &fakeInstitutionRepo{
		items:  make(map[uuid.UUID]*Institution),
		byName: make(map[string]uuid.UUID),
		byCode: make(map[string]uuid.UUID),
	}
}

func cloneInstitution(in *Institution) *Institution {
	if in == nil {
		return nil
	}
	out := *in
	if in.ShortName != nil {
		v := *in.ShortName
		out.ShortName = &v
	}
	if in.ContactName != nil {
		v := *in.ContactName
		out.ContactName = &v
	}
	if in.ContactPhone != nil {
		v := *in.ContactPhone
		out.ContactPhone = &v
	}
	if in.ReferralCode != nil {
		v := *in.ReferralCode
		out.ReferralCode = &v
	}
	return &out
}

func (r *fakeInstitutionRepo) seed(in *Institution) *Institution {
	c := cloneInstitution(in)
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	now := time.Now().UTC()
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	c.UpdatedAt = now
	r.items[c.ID] = c
	r.byName[c.Name] = c.ID
	if c.ReferralCode != nil {
		r.byCode[*c.ReferralCode] = c.ID
	}
	return cloneInstitution(c)
}

func (r *fakeInstitutionRepo) FindByID(_ context.Context, id uuid.UUID) (*Institution, error) {
	in, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionNotFound
	}
	return cloneInstitution(in), nil
}

func (r *fakeInstitutionRepo) FindByReferralCode(_ context.Context, code string) (*Institution, error) {
	id, ok := r.byCode[code]
	if !ok {
		return nil, ErrInstitutionNotFound
	}
	return cloneInstitution(r.items[id]), nil
}

func (r *fakeInstitutionRepo) ListInstitutions(_ context.Context, _ ...biz.ListOption) ([]*Institution, error) {
	out := make([]*Institution, 0, len(r.items))
	for _, in := range r.items {
		out = append(out, cloneInstitution(in))
	}
	return out, nil
}

func (r *fakeInstitutionRepo) CreateInstitution(_ context.Context, in *Institution) (*Institution, error) {
	if _, ok := r.byName[in.Name]; ok {
		return nil, ErrInstitutionNameExists
	}
	if in.ReferralCode != nil {
		if _, ok := r.byCode[*in.ReferralCode]; ok {
			return nil, ErrInstitutionReferralCodeExists
		}
	}
	if in.ID == uuid.Nil {
		in.ID = uuid.New()
	}
	now := time.Now().UTC()
	in.CreatedAt = now
	in.UpdatedAt = now
	stored := cloneInstitution(in)
	r.items[stored.ID] = stored
	r.byName[stored.Name] = stored.ID
	if stored.ReferralCode != nil {
		r.byCode[*stored.ReferralCode] = stored.ID
	}
	return cloneInstitution(stored), nil
}

func (r *fakeInstitutionRepo) UpdateInstitution(_ context.Context, in *Institution) (*Institution, error) {
	current, ok := r.items[in.ID]
	if !ok {
		return nil, ErrInstitutionNotFound
	}
	if id, exists := r.byName[in.Name]; exists && id != in.ID {
		return nil, ErrInstitutionNameExists
	}
	if in.ReferralCode != nil {
		if id, exists := r.byCode[*in.ReferralCode]; exists && id != in.ID {
			return nil, ErrInstitutionReferralCodeExists
		}
	}
	delete(r.byName, current.Name)
	if current.ReferralCode != nil {
		delete(r.byCode, *current.ReferralCode)
	}
	current.Name = in.Name
	current.ShortName = in.ShortName
	current.ContactName = in.ContactName
	current.ContactPhone = in.ContactPhone
	current.ReferralCode = in.ReferralCode
	current.CommissionRate = in.CommissionRate
	current.UpdatedAt = time.Now().UTC()
	r.byName[current.Name] = current.ID
	if current.ReferralCode != nil {
		r.byCode[*current.ReferralCode] = current.ID
	}
	return cloneInstitution(current), nil
}

func (r *fakeInstitutionRepo) UpdateInstitutionStatus(_ context.Context, id uuid.UUID, status string, now time.Time) (*Institution, error) {
	current, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionNotFound
	}
	current.Status = status
	current.UpdatedAt = now
	return cloneInstitution(current), nil
}

func requireReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string { return &s }

func TestCreateInstitution_ValidationAndNormalization(t *testing.T) {
	repo := newFakeRepo()
	uc := NewInstitutionUsecase(repo)
	ctx := context.Background()

	created, err := uc.CreateInstitution(ctx, &Institution{
		Name:           "  小天鹅舞蹈工作室  ",
		ShortName:      strPtr(" 小天鹅 "),
		ContactName:    strPtr(" 王老师 "),
		ContactPhone:   strPtr(" 13800138000 "),
		ReferralCode:   strPtr(" xte-2026 "),
		CommissionRate: 0,
		Status:         StatusActive,
	})
	if err != nil {
		t.Fatalf("创建机构失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Name != "小天鹅舞蹈工作室" {
		t.Fatalf("名称或 ID 异常: %+v", created)
	}
	if created.ShortName == nil || *created.ShortName != "小天鹅" ||
		created.ContactName == nil || *created.ContactName != "王老师" ||
		created.ContactPhone == nil || *created.ContactPhone != "13800138000" {
		t.Fatalf("可选字段未归一化: %+v", created)
	}
	if created.ReferralCode == nil || *created.ReferralCode != "XTE-2026" {
		t.Fatalf("推荐码应转大写并去空白: %v", created.ReferralCode)
	}
	if created.CommissionRate != 0 {
		t.Fatalf("比例 0 是合法值，实际=%d", created.CommissionRate)
	}
	if created.Status != StatusPending {
		t.Fatalf("新建机构默认应为 pending，实际=%s", created.Status)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未填充: %+v", created)
	}

	// 比例上限 10000 合法；空推荐码转 nil，允许多个机构无推荐码
	second, err := uc.CreateInstitution(ctx, &Institution{
		Name:           "第二机构",
		ReferralCode:   strPtr("   "),
		CommissionRate: MaxCommissionRate,
	})
	if err != nil {
		t.Fatalf("创建上限比例机构失败: %v", err)
	}
	if second.ReferralCode != nil {
		t.Fatalf("空白推荐码应归一化为 nil: %v", *second.ReferralCode)
	}
	if _, err := uc.CreateInstitution(ctx, &Institution{Name: "第三机构", CommissionRate: DefaultCommissionRate}); err != nil {
		t.Fatalf("无推荐码机构应可重复创建: %v", err)
	}

	// 名称/比例/推荐码校验
	cases := []struct {
		name string
		in   *Institution
	}{
		{"nil 机构", nil},
		{"空名称", &Institution{Name: "   "}},
		{"名称超长", &Institution{Name: strings.Repeat("机", 101)}},
		{"推荐码过短", &Institution{Name: "A", ReferralCode: strPtr("a")}},
		{"推荐码含空格", &Institution{Name: "A", ReferralCode: strPtr("bad code")}},
		{"推荐码含中文", &Institution{Name: "A", ReferralCode: strPtr("机构01")}},
		{"推荐码超长", &Institution{Name: "A", ReferralCode: strPtr(strings.Repeat("A", 33))}},
		{"比例负数", &Institution{Name: "A", CommissionRate: -1}},
		{"比例超上限", &Institution{Name: "A", CommissionRate: 10001}},
	}
	for _, tc := range cases {
		_, err := uc.CreateInstitution(ctx, tc.in)
		requireReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_PARAMETER.String())
		_ = tc.name
	}

	// 唯一冲突映射
	_, err = uc.CreateInstitution(ctx, &Institution{Name: "小天鹅舞蹈工作室"})
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NAME_EXISTS.String())
	_, err = uc.CreateInstitution(ctx, &Institution{Name: "新机构", ReferralCode: strPtr("xte-2026")})
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_REFERRAL_CODE_EXISTS.String())
}

func TestUpdateInstitution_Rules(t *testing.T) {
	repo := newFakeRepo()
	uc := NewInstitutionUsecase(repo)
	ctx := context.Background()

	first, err := uc.CreateInstitution(ctx, &Institution{
		Name: "第一机构", ContactName: strPtr("李老师"), ReferralCode: strPtr("FIRST-01"), CommissionRate: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.CreateInstitution(ctx, &Institution{Name: "第二机构", ReferralCode: strPtr("SECOND-01")}); err != nil {
		t.Fatal(err)
	}
	_, err = uc.UpdateInstitutionStatus(ctx, first.ID, StatusActive)
	if err != nil {
		t.Fatal(err)
	}
	createdAt := first.CreatedAt

	updated, err := uc.UpdateInstitution(ctx, &Institution{
		ID:             first.ID,
		Name:           " 第一机构（升级） ",
		ShortName:      strPtr(" 一机构 "),
		ContactPhone:   strPtr(" 13900139000 "),
		ReferralCode:   nil,
		CommissionRate: 2500,
		Status:         StatusDisabled, // 不可通过编辑接口改状态
	})
	if err != nil {
		t.Fatalf("更新机构失败: %v", err)
	}
	if updated.Name != "第一机构（升级）" || updated.ShortName == nil || *updated.ShortName != "一机构" {
		t.Fatalf("更新结果异常: %+v", updated)
	}
	if updated.ContactName != nil {
		t.Fatalf("未传入的联系人应被清空: %v", updated.ContactName)
	}
	if updated.ContactPhone == nil || *updated.ContactPhone != "13900139000" {
		t.Fatalf("联系电话更新异常: %v", updated.ContactPhone)
	}
	if updated.ReferralCode != nil {
		t.Fatalf("推荐码应可清空: %v", updated.ReferralCode)
	}
	if updated.CommissionRate != 2500 {
		t.Fatalf("比例更新异常: %d", updated.CommissionRate)
	}
	if updated.Status != StatusActive {
		t.Fatalf("编辑不应修改状态，实际=%s", updated.Status)
	}
	if !updated.CreatedAt.Equal(createdAt) {
		t.Fatalf("created_at 不应变化: %v -> %v", createdAt, updated.CreatedAt)
	}

	// 校验错误
	for _, in := range []*Institution{
		nil,
		{ID: uuid.Nil, Name: "x"},
		{ID: first.ID, Name: "  "},
		{ID: first.ID, Name: "x", CommissionRate: 10001},
		{ID: first.ID, Name: "x", ReferralCode: strPtr("bad code")},
	} {
		_, err := uc.UpdateInstitution(ctx, in)
		if err == nil {
			t.Fatalf("期望校验失败: %+v", in)
		}
	}

	// 唯一冲突
	_, err = uc.UpdateInstitution(ctx, &Institution{ID: first.ID, Name: "第二机构", CommissionRate: 1000})
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NAME_EXISTS.String())
	_, err = uc.UpdateInstitution(ctx, &Institution{ID: first.ID, Name: "第一机构", ReferralCode: strPtr("second-01"), CommissionRate: 1000})
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_REFERRAL_CODE_EXISTS.String())

	// 不存在
	_, err = uc.UpdateInstitution(ctx, &Institution{ID: uuid.New(), Name: "不存在", CommissionRate: 1000})
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())
}

func TestUpdateInstitutionStatus_Transitions(t *testing.T) {
	ctx := context.Background()

	// 允许的流转
	allowed := []struct{ from, to string }{
		{StatusPending, StatusActive},
		{StatusPending, StatusDisabled},
		{StatusActive, StatusDisabled},
		{StatusDisabled, StatusPending},
		{StatusPending, StatusPending},
		{StatusActive, StatusActive},
		{StatusDisabled, StatusDisabled},
	}
	for _, tc := range allowed {
		if !CanTransitionStatus(tc.from, tc.to) {
			t.Fatalf("应允许流转 %s -> %s", tc.from, tc.to)
		}
		repo := newFakeRepo()
		uc := NewInstitutionUsecase(repo)
		seeded := repo.seed(&Institution{Name: "机构", Status: tc.from, CommissionRate: 1000})
		got, err := uc.UpdateInstitutionStatus(ctx, seeded.ID, tc.to)
		if err != nil {
			t.Fatalf("流转 %s -> %s 失败: %v", tc.from, tc.to, err)
		}
		if got.Status != tc.to {
			t.Fatalf("期望状态 %s，实际 %s", tc.to, got.Status)
		}
		persisted, err := repo.FindByID(ctx, seeded.ID)
		if err != nil || persisted.Status != tc.to {
			t.Fatalf("状态未持久化: got=%+v err=%v", persisted, err)
		}
	}

	// 不允许的流转：disabled 不能直接 active，必须回到 pending 重新审核；active 不能回 pending
	disallowed := []struct{ from, to string }{
		{StatusDisabled, StatusActive},
		{StatusActive, StatusPending},
	}
	for _, tc := range disallowed {
		if CanTransitionStatus(tc.from, tc.to) {
			t.Fatalf("不应允许流转 %s -> %s", tc.from, tc.to)
		}
		repo := newFakeRepo()
		uc := NewInstitutionUsecase(repo)
		seeded := repo.seed(&Institution{Name: "机构", Status: tc.from, CommissionRate: 1000})
		_, err := uc.UpdateInstitutionStatus(ctx, seeded.ID, tc.to)
		requireReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_STATUS.String())
		persisted, _ := repo.FindByID(ctx, seeded.ID)
		if persisted.Status != tc.from {
			t.Fatalf("非法流转不应修改状态: %+v", persisted)
		}
	}

	// 重新启用需重新审核：disabled -> pending -> active
	repo := newFakeRepo()
	uc := NewInstitutionUsecase(repo)
	seeded := repo.seed(&Institution{Name: "机构", Status: StatusActive, CommissionRate: 1000})
	for _, target := range []string{StatusDisabled, StatusPending, StatusActive} {
		got, err := uc.UpdateInstitutionStatus(ctx, seeded.ID, target)
		if err != nil || got.Status != target {
			t.Fatalf("流转到 %s 失败: got=%+v err=%v", target, got, err)
		}
	}

	// 未知状态/不存在/非法 ID
	_, err := uc.UpdateInstitutionStatus(ctx, seeded.ID, "bogus")
	requireReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_STATUS.String())
	_, err = uc.UpdateInstitutionStatus(ctx, seeded.ID, "  ")
	requireReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_STATUS.String())
	_, err = uc.UpdateInstitutionStatus(ctx, uuid.New(), StatusActive)
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())
	_, err = uc.UpdateInstitutionStatus(ctx, uuid.Nil, StatusActive)
	requireReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_ID.String())
}

func TestInstitution_ActiveHelpersAndReferralResolution(t *testing.T) {
	ctx := context.Background()
	repo := newFakeRepo()
	uc := NewInstitutionUsecase(repo)

	pending := repo.seed(&Institution{Name: "待审核", Status: StatusPending, CommissionRate: 1000})
	active := repo.seed(&Institution{Name: "正常", Status: StatusActive, ReferralCode: strPtr("ACT-001"), CommissionRate: 1000})
	disabled := repo.seed(&Institution{Name: "停用", Status: StatusDisabled, ReferralCode: strPtr("DIS-001"), CommissionRate: 1000})
	pendingCode := repo.seed(&Institution{Name: "待审核推荐码", Status: StatusPending, ReferralCode: strPtr("PEN-001"), CommissionRate: 1000})

	for _, in := range []*Institution{pending, disabled, pendingCode} {
		if in.IsActive() || in.CanParticipateAttribution() || in.CanWithdraw() {
			t.Fatalf("非 active 机构不应参与业务: %+v", in)
		}
		requireReason(t, in.EnsureActive(), institutionv1.ErrorReason_INSTITUTION_NOT_ACTIVE.String())
	}
	if !active.IsActive() || !active.CanParticipateAttribution() || !active.CanWithdraw() {
		t.Fatalf("active 机构应可参与归属与提现: %+v", active)
	}
	if err := active.EnsureActive(); err != nil {
		t.Fatalf("active 机构 EnsureActive 失败: %v", err)
	}
	var nilInst *Institution
	if nilInst.IsActive() || nilInst.CanParticipateAttribution() || nilInst.CanWithdraw() {
		t.Fatal("nil 机构不应为 active")
	}
	requireReason(t, nilInst.EnsureActive(), institutionv1.ErrorReason_INSTITUTION_NOT_ACTIVE.String())

	// 推荐码解析：大小写归一化并去空白
	got, err := uc.ResolveReferralCode(ctx, " act-001 ")
	if err != nil || got.ID != active.ID {
		t.Fatalf("解析 active 推荐码失败: got=%+v err=%v", got, err)
	}
	if _, err := uc.ResolveReferralCode(ctx, "PEN-001"); err == nil {
		t.Fatal("pending 机构推荐码不应可参与归属")
	} else {
		requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_ACTIVE.String())
	}
	if _, err := uc.ResolveReferralCode(ctx, "DIS-001"); err == nil {
		t.Fatal("disabled 机构推荐码不应可参与归属")
	} else {
		requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_ACTIVE.String())
	}
	_, err = uc.ResolveReferralCode(ctx, "NOPE-99")
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())
	_, err = uc.ResolveReferralCode(ctx, "bad code")
	requireReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_PARAMETER.String())

	// 后台按推荐码查询不限制状态
	gotPending, err := uc.GetByReferralCode(ctx, "pen-001")
	if err != nil || gotPending.ID != pendingCode.ID {
		t.Fatalf("按推荐码查询 pending 机构失败: got=%+v err=%v", gotPending, err)
	}
	_, err = uc.GetByReferralCode(ctx, "NOPE-99")
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())

	// 详情查询
	if _, err := uc.GetInstitution(ctx, uuid.Nil); err == nil {
		t.Fatal("nil ID 应报错")
	} else {
		requireReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_ID.String())
	}
	if _, err := uc.GetInstitution(ctx, uuid.New()); err == nil {
		t.Fatal("不存在机构应报错")
	} else {
		requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())
	}
	listed, err := uc.ListInstitutions(ctx)
	if err != nil || len(listed) != 4 {
		t.Fatalf("列表查询异常: len=%d err=%v", len(listed), err)
	}
}
