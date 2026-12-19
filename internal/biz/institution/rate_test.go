package institution

import (
	"context"
	"errors"
	"testing"
	"time"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

// fakeInstitutionRateRepo 是内存版赛事专属比例仓储，用于隔离测试 biz 规则。
type fakeInstitutionRateRepo struct {
	items   map[string]*InstitutionEventRate
	findErr error
}

func rateKey(eventID, institutionID uuid.UUID) string {
	return eventID.String() + "|" + institutionID.String()
}

func newFakeRateRepo() *fakeInstitutionRateRepo {
	return &fakeInstitutionRateRepo{items: make(map[string]*InstitutionEventRate)}
}

func cloneRate(r *InstitutionEventRate) *InstitutionEventRate {
	if r == nil {
		return nil
	}
	out := *r
	if r.CreatedByAdminID != nil {
		v := *r.CreatedByAdminID
		out.CreatedByAdminID = &v
	}
	return &out
}

func (r *fakeInstitutionRateRepo) seed(rate *InstitutionEventRate) *InstitutionEventRate {
	c := cloneRate(rate)
	if c.ID == uuid.Nil {
		c.ID = uuid.New()
	}
	now := time.Now().UTC()
	if c.CreatedAt.IsZero() {
		c.CreatedAt = now
	}
	if c.UpdatedAt.IsZero() {
		c.UpdatedAt = now
	}
	r.items[rateKey(c.EventID, c.InstitutionID)] = c
	return cloneRate(c)
}

func (r *fakeInstitutionRateRepo) FindByEventInstitution(_ context.Context, eventID, institutionID uuid.UUID) (*InstitutionEventRate, error) {
	if r.findErr != nil {
		return nil, r.findErr
	}
	item, ok := r.items[rateKey(eventID, institutionID)]
	if !ok {
		return nil, ErrInstitutionRateNotFound
	}
	return cloneRate(item), nil
}

func (r *fakeInstitutionRateRepo) ListByEvent(_ context.Context, eventID uuid.UUID) ([]*InstitutionEventRate, error) {
	out := make([]*InstitutionEventRate, 0)
	for _, item := range r.items {
		if item.EventID == eventID {
			out = append(out, cloneRate(item))
		}
	}
	return out, nil
}

func (r *fakeInstitutionRateRepo) ListByInstitution(_ context.Context, institutionID uuid.UUID) ([]*InstitutionEventRate, error) {
	out := make([]*InstitutionEventRate, 0)
	for _, item := range r.items {
		if item.InstitutionID == institutionID {
			out = append(out, cloneRate(item))
		}
	}
	return out, nil
}

func (r *fakeInstitutionRateRepo) Upsert(_ context.Context, in *InstitutionEventRate) (*InstitutionEventRate, error) {
	key := rateKey(in.EventID, in.InstitutionID)
	now := time.Now().UTC()
	if existing, ok := r.items[key]; ok {
		existing.CommissionRate = in.CommissionRate
		if in.CreatedByAdminID != nil {
			v := *in.CreatedByAdminID
			existing.CreatedByAdminID = &v
		}
		existing.UpdatedAt = now
		return cloneRate(existing), nil
	}
	stored := cloneRate(in)
	stored.ID = uuid.New()
	stored.CreatedAt = now
	stored.UpdatedAt = now
	r.items[key] = stored
	return cloneRate(stored), nil
}

func (r *fakeInstitutionRateRepo) DeleteByEventInstitution(_ context.Context, eventID, institutionID uuid.UUID) error {
	key := rateKey(eventID, institutionID)
	if _, ok := r.items[key]; !ok {
		return ErrInstitutionRateNotFound
	}
	delete(r.items, key)
	return nil
}

// fakeRateEventRepo 仅需支持赛事存在性校验。
type fakeRateEventRepo struct {
	events map[uuid.UUID]*eventbiz.Event
}

func newFakeRateEventRepo() *fakeRateEventRepo {
	return &fakeRateEventRepo{events: make(map[uuid.UUID]*eventbiz.Event)}
}

func (r *fakeRateEventRepo) seed(id uuid.UUID) {
	r.events[id] = &eventbiz.Event{ID: id, Name: "测试赛事"}
}

func (r *fakeRateEventRepo) FindByID(_ context.Context, id uuid.UUID) (*eventbiz.Event, error) {
	e, ok := r.events[id]
	if !ok {
		return nil, eventbiz.ErrEventNotFound
	}
	return e, nil
}

func (r *fakeRateEventRepo) ListEvents(context.Context, ...biz.ListOption) ([]*eventbiz.Event, error) {
	return nil, errors.New("unexpected ListEvents call")
}

func (r *fakeRateEventRepo) CreateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, errors.New("unexpected CreateEvent call")
}

func (r *fakeRateEventRepo) UpdateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, errors.New("unexpected UpdateEvent call")
}

func (r *fakeRateEventRepo) DeleteEvent(context.Context, uuid.UUID) error {
	return errors.New("unexpected DeleteEvent call")
}

// capturedAuditRecorder 记录审计条目，便于断言 action/target/detail。
type capturedAuditRecorder struct {
	entries []audit.Entry
	err     error
}

func (r *capturedAuditRecorder) Record(_ context.Context, entry audit.Entry) error {
	r.entries = append(r.entries, entry)
	return r.err
}

func requireRateReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回 reason=%s，实际为 nil", want)
	}
	if got := kerrors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func adminCtx(adminID uuid.UUID) context.Context {
	return auth.NewContext(context.Background(), &auth.Auth{UserID: adminID, Access: auth.AccessAdmin})
}

func newRateTestUsecase() (*InstitutionRateUsecase, *fakeInstitutionRateRepo, *fakeInstitutionRepo, *fakeRateEventRepo, *capturedAuditRecorder) {
	rateRepo := newFakeRateRepo()
	instRepo := newFakeRepo()
	eventRepo := newFakeRateEventRepo()
	recorder := &capturedAuditRecorder{}
	uc := NewInstitutionRateUsecase(rateRepo, instRepo, eventRepo, recorder)
	return uc, rateRepo, instRepo, eventRepo, recorder
}

func TestInstitutionRate_SetValidationAndUpsert(t *testing.T) {
	ctx := adminCtx(uuid.New())
	uc, rateRepo, instRepo, eventRepo, recorder := newRateTestUsecase()
	eventID := uuid.New()
	eventRepo.seed(eventID)
	inst := instRepo.seed(&Institution{Name: "机构A", Status: StatusActive, CommissionRate: 1000})
	otherInstID := uuid.New()

	// ID 与比例校验
	cases := []struct {
		name          string
		eventID       uuid.UUID
		institutionID uuid.UUID
		rate          int
	}{
		{"赛事 ID 为空", uuid.Nil, inst.ID, 1000},
		{"机构 ID 为空", eventID, uuid.Nil, 1000},
		{"比例负数", eventID, inst.ID, -1},
		{"比例超上限", eventID, inst.ID, 10001},
	}
	for _, tc := range cases {
		_, err := uc.SetRate(ctx, tc.eventID, tc.institutionID, tc.rate)
		requireRateReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String())
	}
	if len(rateRepo.items) != 0 {
		t.Fatalf("校验失败不应落库: %+v", rateRepo.items)
	}

	// 赛事/机构不存在
	_, err := uc.SetRate(ctx, uuid.New(), inst.ID, 1000)
	requireRateReason(t, err, eventv1.ErrorReason_EVENT_NOT_FOUND.String())
	_, err = uc.SetRate(ctx, eventID, otherInstID, 1000)
	requireRateReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())

	// 新建：0 与 10000 为合法边界
	adminA := uuid.MustParse("01920000-0000-7000-8000-0000000000aa")
	created, err := uc.SetRate(adminCtx(adminA), eventID, inst.ID, 0)
	if err != nil {
		t.Fatalf("创建比例 0 失败: %v", err)
	}
	if created.ID == uuid.Nil || created.EventID != eventID || created.InstitutionID != inst.ID || created.CommissionRate != 0 {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if created.CreatedByAdminID == nil || *created.CreatedByAdminID != adminA {
		t.Fatalf("created_by_admin_id 应记录当前管理员: %+v", created.CreatedByAdminID)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未填充: %+v", created)
	}
	if len(recorder.entries) != 1 {
		t.Fatalf("应写入 1 条审计，实际=%d", len(recorder.entries))
	}
	setEntry := recorder.entries[0]
	if setEntry.Action != audit.ActionInstitutionRateSet || setEntry.TargetType != "institution_event_rate" || setEntry.TargetID != created.ID.String() {
		t.Fatalf("设置审计条目异常: %+v", setEntry)
	}
	detail, ok := setEntry.Detail.(map[string]any)
	if !ok || detail["before"] != nil || detail["after"] == nil {
		t.Fatalf("设置审计 detail 异常: %#v", setEntry.Detail)
	}

	maxRate, err := uc.SetRate(adminCtx(adminA), eventID, inst.ID, MaxCommissionRate)
	if err != nil {
		t.Fatalf("更新比例 10000 失败: %v", err)
	}
	if maxRate.ID != created.ID || maxRate.CommissionRate != MaxCommissionRate {
		t.Fatalf("upsert 应保留 ID 并更新比例: %+v", maxRate)
	}
	if !maxRate.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("upsert 不应改变 created_at: %v -> %v", created.CreatedAt, maxRate.CreatedAt)
	}

	// 再次 upsert：同一 (event, institution) 仍只有一行，操作管理员与比例同步更新
	adminB := uuid.MustParse("01920000-0000-7000-8000-0000000000bb")
	updated, err := uc.SetRate(adminCtx(adminB), eventID, inst.ID, 2500)
	if err != nil {
		t.Fatalf("upsert 更新失败: %v", err)
	}
	if updated.ID != created.ID || updated.CommissionRate != 2500 {
		t.Fatalf("upsert 结果异常: %+v", updated)
	}
	if updated.CreatedByAdminID == nil || *updated.CreatedByAdminID != adminB {
		t.Fatalf("upsert 应更新操作管理员: %+v", updated.CreatedByAdminID)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("upsert 不应改变 created_at: %v -> %v", created.CreatedAt, updated.CreatedAt)
	}
	if len(rateRepo.items) != 1 {
		t.Fatalf("同一 (event, institution) 不应产生多行: %+v", rateRepo.items)
	}
	if len(recorder.entries) != 3 {
		t.Fatalf("应累计 3 条审计，实际=%d", len(recorder.entries))
	}
	upsertEntry := recorder.entries[2]
	before, _ := upsertEntry.Detail.(map[string]any)["before"].(map[string]any)
	after, _ := upsertEntry.Detail.(map[string]any)["after"].(map[string]any)
	if before == nil || before["commission_rate"] != MaxCommissionRate || after == nil || after["commission_rate"] != 2500 {
		t.Fatalf("upsert 审计应包含前后变化: %#v", upsertEntry.Detail)
	}
	if upsertEntry.TargetID != created.ID.String() {
		t.Fatalf("upsert 审计 target_id 应为 rate id: %+v", upsertEntry)
	}
}

func TestInstitutionRate_GetListDelete(t *testing.T) {
	ctx := adminCtx(uuid.New())
	uc, rateRepo, instRepo, eventRepo, recorder := newRateTestUsecase()
	eventA, eventB := uuid.New(), uuid.New()
	eventRepo.seed(eventA)
	eventRepo.seed(eventB)
	instA := instRepo.seed(&Institution{Name: "机构A", Status: StatusActive, CommissionRate: 1000})
	instB := instRepo.seed(&Institution{Name: "机构B", Status: StatusActive, CommissionRate: 1000})

	rateA1, err := uc.SetRate(ctx, eventA, instA.ID, 1100)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.SetRate(ctx, eventA, instB.ID, 1200); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.SetRate(ctx, eventB, instA.ID, 1300); err != nil {
		t.Fatal(err)
	}

	// 查询单个
	got, err := uc.GetRate(ctx, eventA, instA.ID)
	if err != nil || got.ID != rateA1.ID {
		t.Fatalf("查询单个比例失败: got=%+v err=%v", got, err)
	}
	_, err = uc.GetRate(ctx, eventB, instB.ID)
	requireRateReason(t, err, institutionv1.ErrorReason_INSTITUTION_RATE_NOT_FOUND.String())
	_, err = uc.GetRate(ctx, uuid.Nil, instA.ID)
	requireRateReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String())
	_, err = uc.GetRate(ctx, eventA, uuid.Nil)
	requireRateReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String())

	// 按赛事列表
	byEvent, err := uc.ListRatesByEvent(ctx, eventA)
	if err != nil || len(byEvent) != 2 {
		t.Fatalf("按赛事列表异常: len=%d err=%v", len(byEvent), err)
	}
	for _, item := range byEvent {
		if item.EventID != eventA {
			t.Fatalf("按赛事列表混入其他赛事: %+v", item)
		}
	}
	_, err = uc.ListRatesByEvent(ctx, uuid.New())
	requireRateReason(t, err, eventv1.ErrorReason_EVENT_NOT_FOUND.String())
	_, err = uc.ListRatesByEvent(ctx, uuid.Nil)
	requireRateReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String())

	// 按机构列表
	byInst, err := uc.ListRatesByInstitution(ctx, instA.ID)
	if err != nil || len(byInst) != 2 {
		t.Fatalf("按机构列表异常: len=%d err=%v", len(byInst), err)
	}
	for _, item := range byInst {
		if item.InstitutionID != instA.ID {
			t.Fatalf("按机构列表混入其他机构: %+v", item)
		}
	}
	_, err = uc.ListRatesByInstitution(ctx, uuid.New())
	requireRateReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())
	_, err = uc.ListRatesByInstitution(ctx, uuid.Nil)
	requireRateReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String())

	// 删除
	beforeLogs := len(recorder.entries)
	if err := uc.DeleteRate(ctx, eventA, instA.ID); err != nil {
		t.Fatalf("删除比例失败: %v", err)
	}
	if _, err := uc.GetRate(ctx, eventA, instA.ID); err == nil {
		t.Fatal("删除后不应再查到")
	} else {
		requireRateReason(t, err, institutionv1.ErrorReason_INSTITUTION_RATE_NOT_FOUND.String())
	}
	if err := uc.DeleteRate(ctx, eventA, instA.ID); err == nil {
		t.Fatal("重复删除应返回不存在")
	} else {
		requireRateReason(t, err, institutionv1.ErrorReason_INSTITUTION_RATE_NOT_FOUND.String())
	}
	if err := uc.DeleteRate(ctx, uuid.Nil, instA.ID); err == nil {
		t.Fatal("非法赛事 ID 删除应报错")
	} else {
		requireRateReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String())
	}
	if len(recorder.entries) != beforeLogs+1 {
		t.Fatalf("删除应写入 1 条审计，实际新增=%d", len(recorder.entries)-beforeLogs)
	}
	delEntry := recorder.entries[len(recorder.entries)-1]
	if delEntry.Action != audit.ActionInstitutionRateDelete || delEntry.TargetType != "institution_event_rate" || delEntry.TargetID != rateA1.ID.String() {
		t.Fatalf("删除审计条目异常: %+v", delEntry)
	}
	delDetail, ok := delEntry.Detail.(map[string]any)
	if !ok || delDetail["before"] == nil || delDetail["after"] != nil {
		t.Fatalf("删除审计 detail 异常: %#v", delEntry.Detail)
	}
	if _, ok := rateRepo.items[rateKey(eventA, instA.ID)]; ok {
		t.Fatal("删除后仓储仍有记录")
	}
}

func TestInstitutionRate_ResolveCommissionRatePriority(t *testing.T) {
	ctx := context.Background()
	uc, rateRepo, instRepo, eventRepo, _ := newRateTestUsecase()
	eventA, eventB := uuid.New(), uuid.New()
	eventRepo.seed(eventA)
	eventRepo.seed(eventB)
	instA := instRepo.seed(&Institution{Name: "机构A", Status: StatusActive, CommissionRate: 1500})
	instB := instRepo.seed(&Institution{Name: "机构B", Status: StatusPending, CommissionRate: 2000})

	// 无赛事专属覆盖时回退机构默认比例
	got, err := uc.ResolveCommissionRate(ctx, eventA, instA.ID)
	if err != nil || got != 1500 {
		t.Fatalf("回退默认比例异常: got=%d err=%v", got, err)
	}
	// pending 机构也可解析默认比例（解析本身不限制机构状态）
	got, err = uc.ResolveCommissionRate(ctx, eventA, instB.ID)
	if err != nil || got != 2000 {
		t.Fatalf("回退默认比例（非 active 机构）异常: got=%d err=%v", got, err)
	}

	// 赛事专属比例优先，含 0 覆盖
	rateRepo.seed(&InstitutionEventRate{EventID: eventA, InstitutionID: instA.ID, CommissionRate: 3300})
	got, err = uc.ResolveCommissionRate(ctx, eventA, instA.ID)
	if err != nil || got != 3300 {
		t.Fatalf("赛事专属比例应优先: got=%d err=%v", got, err)
	}
	rateRepo.seed(&InstitutionEventRate{EventID: eventB, InstitutionID: instA.ID, CommissionRate: 0})
	got, err = uc.ResolveCommissionRate(ctx, eventB, instA.ID)
	if err != nil || got != 0 {
		t.Fatalf("赛事专属比例 0 应覆盖默认值: got=%d err=%v", got, err)
	}
	// 其他机构的覆盖不影响当前机构
	rateRepo.seed(&InstitutionEventRate{EventID: eventA, InstitutionID: instB.ID, CommissionRate: 4400})
	got, err = uc.ResolveCommissionRate(ctx, eventB, instB.ID)
	if err != nil || got != 2000 {
		t.Fatalf("其他赛事覆盖不应影响当前赛事: got=%d err=%v", got, err)
	}

	// 机构不存在
	_, err = uc.ResolveCommissionRate(ctx, eventA, uuid.New())
	requireRateReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())
	// 非法 ID
	_, err = uc.ResolveCommissionRate(ctx, uuid.Nil, instA.ID)
	requireRateReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String())
	_, err = uc.ResolveCommissionRate(ctx, eventA, uuid.Nil)
	requireRateReason(t, err, institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String())

	// 仓储返回非 NotFound 错误时原样透传
	unexpected := errors.New("db unavailable")
	rateRepo.findErr = unexpected
	_, err = uc.ResolveCommissionRate(ctx, eventA, instA.ID)
	if !errors.Is(err, unexpected) {
		t.Fatalf("应透传仓储错误，实际=%v", err)
	}
}
