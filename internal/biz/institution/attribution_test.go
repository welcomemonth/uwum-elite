package institution

import (
	"context"
	stderrors "errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

// fakeAttributionRepo 是归属仓储的内存替身，模拟部分唯一 active 约束与事务内换机构。
type fakeAttributionRepo struct {
	items       map[uuid.UUID]*EventStudentInstitution
	createCalls int
	changeCalls int
}

func newFakeAttributionRepo() *fakeAttributionRepo {
	return &fakeAttributionRepo{items: make(map[uuid.UUID]*EventStudentInstitution)}
}

func cloneAttribution(in *EventStudentInstitution) *EventStudentInstitution {
	if in == nil {
		return nil
	}
	out := *in
	if in.ClaimID != nil {
		v := *in.ClaimID
		out.ClaimID = &v
	}
	if in.CreatedByUserID != nil {
		v := *in.CreatedByUserID
		out.CreatedByUserID = &v
	}
	if in.CreatedByAdminID != nil {
		v := *in.CreatedByAdminID
		out.CreatedByAdminID = &v
	}
	if in.RevokedAt != nil {
		v := *in.RevokedAt
		out.RevokedAt = &v
	}
	if in.RevokeReason != nil {
		v := *in.RevokeReason
		out.RevokeReason = &v
	}
	return &out
}

func (r *fakeAttributionRepo) activeFor(eventID, playerID uuid.UUID) *EventStudentInstitution {
	for _, it := range r.items {
		if it.EventID == eventID && it.PlayerID == playerID && it.Status == StatusAttributionActive {
			return it
		}
	}
	return nil
}

func (r *fakeAttributionRepo) FindByID(_ context.Context, id uuid.UUID) (*EventStudentInstitution, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, ErrAttributionNotFound
	}
	return cloneAttribution(it), nil
}

func (r *fakeAttributionRepo) FindActive(_ context.Context, eventID, playerID uuid.UUID) (*EventStudentInstitution, error) {
	it := r.activeFor(eventID, playerID)
	if it == nil {
		return nil, ErrAttributionNotFound
	}
	return cloneAttribution(it), nil
}

func (r *fakeAttributionRepo) ListAttributions(_ context.Context, _ ...biz.ListOption) ([]*EventStudentInstitution, error) {
	out := make([]*EventStudentInstitution, 0, len(r.items))
	for _, it := range r.items {
		out = append(out, cloneAttribution(it))
	}
	return out, nil
}

func (r *fakeAttributionRepo) ListByEvent(_ context.Context, eventID uuid.UUID) ([]*EventStudentInstitution, error) {
	out := make([]*EventStudentInstitution, 0)
	for _, it := range r.items {
		if it.EventID == eventID {
			out = append(out, cloneAttribution(it))
		}
	}
	return out, nil
}

func (r *fakeAttributionRepo) ListByInstitution(_ context.Context, institutionID uuid.UUID, eventID *uuid.UUID) ([]*EventStudentInstitution, error) {
	out := make([]*EventStudentInstitution, 0)
	for _, it := range r.items {
		if it.InstitutionID != institutionID {
			continue
		}
		if eventID != nil && it.EventID != *eventID {
			continue
		}
		out = append(out, cloneAttribution(it))
	}
	return out, nil
}

func (r *fakeAttributionRepo) ListHistory(_ context.Context, eventID, playerID uuid.UUID) ([]*EventStudentInstitution, error) {
	out := make([]*EventStudentInstitution, 0)
	for _, it := range r.items {
		if it.EventID == eventID && it.PlayerID == playerID {
			out = append(out, cloneAttribution(it))
		}
	}
	return out, nil
}

func (r *fakeAttributionRepo) CreateAttribution(_ context.Context, in *EventStudentInstitution) (*EventStudentInstitution, error) {
	r.createCalls++
	if r.activeFor(in.EventID, in.PlayerID) != nil {
		return nil, ErrAttributionAlreadyActive
	}
	stored := cloneAttribution(in)
	if stored.ID == uuid.Nil {
		stored.ID = uuid.New()
	}
	if stored.Status == "" {
		stored.Status = StatusAttributionActive
	}
	now := time.Now().UTC()
	if stored.CreatedAt.IsZero() {
		stored.CreatedAt = now
	}
	stored.UpdatedAt = now
	r.items[stored.ID] = stored
	return cloneAttribution(stored), nil
}

func (r *fakeAttributionRepo) RevokeAttribution(_ context.Context, id uuid.UUID, at time.Time, reason string) (*EventStudentInstitution, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, ErrAttributionNotFound
	}
	if it.Status != StatusAttributionActive {
		return nil, ErrAttributionAlreadyRevoked
	}
	it.Status = StatusAttributionRevoked
	it.RevokedAt = &at
	if reason != "" {
		it.RevokeReason = &reason
	} else {
		it.RevokeReason = nil
	}
	it.UpdatedAt = at
	return cloneAttribution(it), nil
}

func (r *fakeAttributionRepo) ChangeAttribution(_ context.Context, currentID uuid.UUID, at time.Time, reason string, next *EventStudentInstitution) (*EventStudentInstitution, error) {
	r.changeCalls++
	current, ok := r.items[currentID]
	if !ok {
		return nil, ErrAttributionNotFound
	}
	if current.Status != StatusAttributionActive {
		return nil, ErrAttributionAlreadyRevoked
	}
	backup := cloneAttribution(current)
	current.Status = StatusAttributionRevoked
	current.RevokedAt = &at
	if reason != "" {
		current.RevokeReason = &reason
	}
	current.UpdatedAt = at
	created, err := r.CreateAttribution(context.Background(), next)
	if err != nil {
		// 模拟事务回滚
		r.items[currentID] = backup
		return nil, err
	}
	return created, nil
}

type fakeEventRepo struct {
	eventbiz.EventRepo
	events map[uuid.UUID]*eventbiz.Event
}

func (r *fakeEventRepo) ListEvents(_ context.Context, _ ...biz.ListOption) ([]*eventbiz.Event, error) {
	out := make([]*eventbiz.Event, 0, len(r.events))
	for _, ev := range r.events {
		cp := *ev
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeEventRepo) FindByID(_ context.Context, id uuid.UUID) (*eventbiz.Event, error) {
	ev, ok := r.events[id]
	if !ok {
		return nil, eventbiz.ErrEventNotFound
	}
	cp := *ev
	return &cp, nil
}

type fakePlayerRepo struct {
	playerbiz.PlayerRepo
	players map[uuid.UUID]*playerbiz.Player
}

func (r *fakePlayerRepo) FindByID(_ context.Context, id uuid.UUID) (*playerbiz.Player, error) {
	p, ok := r.players[id]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	cp := *p
	return &cp, nil
}

type recordingRecorder struct {
	entries []audit.Entry
	err     error
}

func (r *recordingRecorder) Record(_ context.Context, e audit.Entry) error {
	if r.err != nil {
		return r.err
	}
	r.entries = append(r.entries, e)
	return nil
}

type attributionFixture struct {
	uc           *AttributionUsecase
	attrs        *fakeAttributionRepo
	institutions *fakeInstitutionRepo
	events       *fakeEventRepo
	players      *fakePlayerRepo
	recorder     *recordingRecorder
	adminID      uuid.UUID
	ctx          context.Context
	event1       uuid.UUID
	event2       uuid.UUID
	offlineEvent uuid.UUID
	player1      uuid.UUID
	player2      uuid.UUID
	mergedPlayer uuid.UUID
	instActive1  string
	instActive2  string
	instPending  uuid.UUID
	instDisabled uuid.UUID
}

func newAttributionFixture() *attributionFixture {
	f := &attributionFixture{}
	institutions := newFakeRepo()
	f.instActive1 = "ACTIVE-1"
	f.instActive2 = "ACTIVE-2"
	i1 := institutions.seed(&Institution{Name: "机构一", ReferralCode: strPtr(f.instActive1), Status: StatusActive})
	i2 := institutions.seed(&Institution{Name: "机构二", ReferralCode: strPtr(f.instActive2), Status: StatusActive})
	i3 := institutions.seed(&Institution{Name: "待审机构", Status: StatusPending})
	i4 := institutions.seed(&Institution{Name: "停用机构", Status: StatusDisabled})
	f.instActive1 = i1.ID.String()
	f.instActive2 = i2.ID.String()
	f.instPending = i3.ID
	f.instDisabled = i4.ID

	f.event1, f.event2, f.offlineEvent = uuid.New(), uuid.New(), uuid.New()
	f.events = &fakeEventRepo{events: map[uuid.UUID]*eventbiz.Event{
		f.event1:       {ID: f.event1, Status: eventbiz.EventStatusRegistering},
		f.event2:       {ID: f.event2, Status: eventbiz.EventStatusFinished},
		f.offlineEvent: {ID: f.offlineEvent, Status: eventbiz.EventStatusOffline},
	}}

	f.player1, f.player2, f.mergedPlayer = uuid.New(), uuid.New(), uuid.New()
	f.players = &fakePlayerRepo{players: map[uuid.UUID]*playerbiz.Player{
		f.player1:      {ID: f.player1, Name: "选手一"},
		f.player2:      {ID: f.player2, Name: "选手二"},
		f.mergedPlayer: {ID: f.mergedPlayer, Name: "已合并且", MergedInto: &f.player1},
	}}

	f.attrs = newFakeAttributionRepo()
	f.recorder = &recordingRecorder{}
	f.adminID = uuid.New()
	f.ctx = auth.NewContext(context.Background(), &auth.Auth{UserID: f.adminID, Access: auth.AccessAdmin})
	f.uc = NewAttributionUsecase(f.attrs, NewInstitutionUsecase(institutions), f.events, f.players, f.recorder)
	return f
}

func (f *attributionFixture) instID1() uuid.UUID { id, _ := uuid.Parse(f.instActive1); return id }
func (f *attributionFixture) instID2() uuid.UUID { id, _ := uuid.Parse(f.instActive2); return id }

func TestAttributionAssign_ValidationConflictAndAudit(t *testing.T) {
	f := newAttributionFixture()

	// 成功指定：source 固定 admin，记录 created_by_admin_id
	created, err := f.uc.Assign(f.ctx, f.event1, f.player1, f.instID1(), nil)
	if err != nil {
		t.Fatalf("后台指定归属失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Source != SourceAdmin || created.Status != StatusAttributionActive {
		t.Fatalf("归属字段异常: %+v", created)
	}
	if created.CreatedByAdminID == nil || *created.CreatedByAdminID != f.adminID {
		t.Fatalf("created_by_admin_id 应取上下文管理员: %+v", created.CreatedByAdminID)
	}
	if created.ClaimID != nil || created.CreatedByUserID != nil || created.RevokedAt != nil || created.RevokeReason != nil {
		t.Fatalf("后台指定的无关字段应为空: %+v", created)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未填充: %+v", created)
	}

	// active 唯一冲突
	_, err = f.uc.Assign(f.ctx, f.event1, f.player1, f.instID2(), &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_ALREADY_ACTIVE.String())

	// 不同赛事同一选手可分别归属不同机构
	other, err := f.uc.Assign(f.ctx, f.event2, f.player1, f.instID2(), &f.adminID)
	if err != nil {
		t.Fatalf("跨赛事归属应允许: %v", err)
	}
	if other.EventID != f.event2 || other.InstitutionID != f.instID2() {
		t.Fatalf("跨赛事归属字段异常: %+v", other)
	}

	// 赛事不存在 / 已下架
	_, err = f.uc.Assign(f.ctx, uuid.New(), f.player1, f.instID1(), &f.adminID)
	requireReason(t, err, "EVENT_NOT_FOUND")
	_, err = f.uc.Assign(f.ctx, f.offlineEvent, f.player2, f.instID1(), &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_EVENT_NOT_AVAILABLE.String())

	// 选手不存在 / 已合并
	_, err = f.uc.Assign(f.ctx, f.event1, uuid.New(), f.instID1(), &f.adminID)
	requireReason(t, err, "PLAYER_NOT_FOUND")
	_, err = f.uc.Assign(f.ctx, f.event1, f.mergedPlayer, f.instID1(), &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_PLAYER_MERGED.String())

	// 机构不存在 / 非 active
	_, err = f.uc.Assign(f.ctx, f.event1, f.player2, uuid.New(), &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())
	_, err = f.uc.Assign(f.ctx, f.event1, f.player2, f.instPending, &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_ACTIVE.String())
	_, err = f.uc.Assign(f.ctx, f.event1, f.player2, f.instDisabled, &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_ACTIVE.String())

	// 审计日志记录前后值
	if len(f.recorder.entries) != 2 {
		t.Fatalf("应有 2 条归属审计日志，实际=%d", len(f.recorder.entries))
	}
	entry := f.recorder.entries[0]
	if entry.Action != audit.ActionInstitutionAttributionAssign ||
		entry.TargetType != "event_student_institution" || entry.TargetID != created.ID.String() {
		t.Fatalf("指定归属审计条目异常: %+v", entry)
	}
	if entry.AdminID == nil || *entry.AdminID != f.adminID {
		t.Fatalf("审计应关联操作管理员: %+v", entry.AdminID)
	}
	detail, ok := entry.Detail.(map[string]any)
	if !ok {
		t.Fatalf("审计 detail 类型异常: %T", entry.Detail)
	}
	if detail["before"] != nil {
		t.Fatalf("新建归属 before 应为 nil: %+v", detail)
	}
	after, ok := detail["after"].(map[string]any)
	if !ok || after["institution_id"] != f.instActive1 || after["source"] != SourceAdmin || after["status"] != StatusAttributionActive {
		t.Fatalf("审计 after 内容异常: %+v", detail)
	}

	// 审计写入失败不阻断业务
	f.recorder.err = stderrors.New("audit down")
	if _, err := f.uc.Assign(f.ctx, f.event2, f.player2, f.instID1(), &f.adminID); err != nil {
		t.Fatalf("审计失败不应阻断归属指定: %v", err)
	}
	f.recorder.err = nil
}

func TestAttributionRevokeAndChange_PreservesHistory(t *testing.T) {
	f := newAttributionFixture()
	a1, err := f.uc.Assign(f.ctx, f.event1, f.player1, f.instID1(), nil)
	if err != nil {
		t.Fatalf("初始归属失败: %v", err)
	}

	// 撤销异常路径
	_, err = f.uc.Revoke(f.ctx, uuid.New(), "不存在")
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_NOT_FOUND.String())
	_, err = f.uc.Revoke(f.ctx, a1.ID, strings.Repeat("长", 501))
	requireReason(t, err, institutionv1.ErrorReason_INVALID_ATTRIBUTION_PARAMETER.String())

	// 撤销成功并留痕
	revoked, err := f.uc.Revoke(f.ctx, a1.ID, "  重复录入  ")
	if err != nil {
		t.Fatalf("撤销归属失败: %v", err)
	}
	if revoked.Status != StatusAttributionRevoked || revoked.RevokedAt == nil || revoked.RevokeReason == nil ||
		*revoked.RevokeReason != "重复录入" {
		t.Fatalf("撤销留痕字段异常: %+v", revoked)
	}
	// 历史归属字段不被改写
	if revoked.InstitutionID != f.instID1() || revoked.Source != SourceAdmin || revoked.EventID != f.event1 || revoked.PlayerID != f.player1 {
		t.Fatalf("撤销不应改写原归属信息: %+v", revoked)
	}
	_, err = f.uc.Revoke(f.ctx, a1.ID, "再次撤销")
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_ALREADY_REVOKED.String())

	// 撤销后同一赛事选手可重新指定新机构
	a2, err := f.uc.Assign(f.ctx, f.event1, f.player1, f.instID2(), &f.adminID)
	if err != nil {
		t.Fatalf("撤销后重新指定失败: %v", err)
	}
	if a2.ID == a1.ID {
		t.Fatal("重新指定应生成新归属记录")
	}

	// 换机构：旧归属撤销留痕、新归属 active，原机构归属记录保留
	a3, err := f.uc.ChangeInstitution(f.ctx, f.event1, f.player1, f.instID1(), "家长申请换机构", nil)
	if err != nil {
		t.Fatalf("换机构失败: %v", err)
	}
	if a3.InstitutionID != f.instID1() || a3.Status != StatusAttributionActive || a3.Source != SourceAdmin {
		t.Fatalf("新归属字段异常: %+v", a3)
	}
	old2, err := f.uc.GetAttribution(f.ctx, a2.ID)
	if err != nil {
		t.Fatalf("查询旧归属失败: %v", err)
	}
	if old2.Status != StatusAttributionRevoked || old2.RevokedAt == nil || old2.RevokeReason == nil ||
		*old2.RevokeReason != "家长申请换机构" {
		t.Fatalf("旧归属未撤销留痕: %+v", old2)
	}
	if old2.InstitutionID != f.instID2() {
		t.Fatalf("历史归属机构被改写: %+v", old2)
	}
	history, err := f.uc.ListHistory(f.ctx, f.event1, f.player1)
	if err != nil {
		t.Fatalf("查询历史归属失败: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("历史归属应保留 3 条（含撤销），实际=%d", len(history))
	}
	active, err := f.uc.GetActiveAttribution(f.ctx, f.event1, f.player1)
	if err != nil || active.ID != a3.ID {
		t.Fatalf("当前 active 归属异常: active=%+v err=%v", active, err)
	}

	// 换机构错误路径
	_, err = f.uc.ChangeInstitution(f.ctx, f.event1, f.player1, f.instID1(), "同机构", &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_SAME_INSTITUTION.String())
	_, err = f.uc.ChangeInstitution(f.ctx, f.event1, f.player1, f.instPending, "停用机构", &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_ACTIVE.String())
	_, err = f.uc.ChangeInstitution(f.ctx, f.event2, f.player2, f.instID1(), "无归属", &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_NOT_FOUND.String())
	_, err = f.uc.ChangeInstitution(f.ctx, f.offlineEvent, f.player2, f.instID1(), "已下架", &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_EVENT_NOT_AVAILABLE.String())

	if f.attrs.changeCalls != 1 {
		t.Fatalf("成功换机构应在仓储事务方法内完成，调用次数=%d", f.attrs.changeCalls)
	}

	// 审计：撤销与换机构 detail 含前后值与原因
	foundRevoke, foundChange := false, false
	for _, e := range f.recorder.entries {
		switch e.Action {
		case audit.ActionInstitutionAttributionRevoke:
			if e.TargetID == a1.ID.String() {
				foundRevoke = true
				d := e.Detail.(map[string]any)
				if d["reason"] != "重复录入" {
					t.Fatalf("撤销审计缺少原因: %+v", d)
				}
				before := d["before"].(map[string]any)
				after := d["after"].(map[string]any)
				if before["status"] != StatusAttributionActive || after["status"] != StatusAttributionRevoked {
					t.Fatalf("撤销审计前后状态异常: %+v", d)
				}
			}
		case audit.ActionInstitutionAttributionChange:
			if e.TargetID == a3.ID.String() {
				foundChange = true
				d := e.Detail.(map[string]any)
				if d["reason"] != "家长申请换机构" {
					t.Fatalf("换机构审计缺少原因: %+v", d)
				}
				before := d["before"].(map[string]any)
				after := d["after"].(map[string]any)
				if before["institution_id"] != f.instActive2 || after["institution_id"] != f.instActive1 {
					t.Fatalf("换机构审计前后机构异常: %+v", d)
				}
				if d["revoked_attribution_id"] != a2.ID.String() {
					t.Fatalf("换机构审计应记录被撤销归属 ID: %+v", d)
				}
			}
		}
	}
	if !foundRevoke || !foundChange {
		t.Fatalf("缺少撤销或换机构审计日志: %+v", f.recorder.entries)
	}
}

func TestAttributionSelfSelectedReferralClaimAndQueries(t *testing.T) {
	f := newAttributionFixture()
	userID := uuid.New()

	// 家长自助选择
	self, err := f.uc.CreateSelfSelected(f.ctx, f.event1, f.player1, f.instID1(), &userID)
	if err != nil {
		t.Fatalf("家长自助归属失败: %v", err)
	}
	if self.Source != SourceSelfSelected || self.CreatedByUserID == nil || *self.CreatedByUserID != userID ||
		self.CreatedByAdminID != nil || self.Status != StatusAttributionActive {
		t.Fatalf("自助归属字段异常: %+v", self)
	}
	// 同机构重复选择幂等复用
	again, err := f.uc.CreateSelfSelected(f.ctx, f.event1, f.player1, f.instID1(), &userID)
	if err != nil || again.ID != self.ID {
		t.Fatalf("同机构重复选择应幂等返回: again=%+v err=%v", again, err)
	}
	if f.attrs.createCalls != 1 {
		t.Fatalf("幂等复用不应重复创建，createCalls=%d", f.attrs.createCalls)
	}
	// 已有其他机构 active 归属冲突
	_, err = f.uc.CreateSelfSelected(f.ctx, f.event1, f.player1, f.instID2(), &userID)
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_ALREADY_ACTIVE.String())

	// 推荐码入口
	byRef, err := f.uc.CreateByReferralCode(f.ctx, f.event1, f.player2, " active-2 ", &userID)
	if err != nil {
		t.Fatalf("推荐码归属失败: %v", err)
	}
	if byRef.Source != SourceInstitutionReferral || byRef.InstitutionID != f.instID2() ||
		byRef.CreatedByUserID == nil || *byRef.CreatedByUserID != userID {
		t.Fatalf("推荐码归属字段异常: %+v", byRef)
	}
	if _, err := f.uc.CreateByReferralCode(f.ctx, f.event2, f.player2, "NOPE-99", &userID); err == nil {
		t.Fatal("不存在推荐码应报错")
	} else {
		requireReason(t, err, institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String())
	}

	// 认领审批通过入口
	claimID := uuid.New()
	claim, err := f.uc.CreateClaimApproved(f.ctx, f.event2, f.player2, f.instID1(), claimID, &f.adminID)
	if err != nil {
		t.Fatalf("认领归属失败: %v", err)
	}
	if claim.Source != SourceClaimApproved || claim.ClaimID == nil || *claim.ClaimID != claimID ||
		claim.CreatedByAdminID == nil || *claim.CreatedByAdminID != f.adminID {
		t.Fatalf("认领归属字段异常: %+v", claim)
	}
	// 同机构已有 active 归属时幂等返回，不覆盖来源
	same, err := f.uc.CreateClaimApproved(f.ctx, f.event2, f.player2, f.instID1(), uuid.New(), &f.adminID)
	if err != nil || same.ID != claim.ID {
		t.Fatalf("同机构已有归属应幂等: same=%+v err=%v", same, err)
	}
	// 其他机构已经归属
	_, err = f.uc.CreateClaimApproved(f.ctx, f.event1, f.player2, f.instID1(), uuid.New(), &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_ALREADY_ACTIVE.String())
	// 缺少 claim_id
	_, err = f.uc.CreateClaimApproved(f.ctx, f.event1, f.player2, f.instID1(), uuid.Nil, &f.adminID)
	requireReason(t, err, institutionv1.ErrorReason_INVALID_ATTRIBUTION_PARAMETER.String())

	// 查询：当前归属、按赛事、按机构、历史
	active, err := f.uc.GetActiveAttribution(f.ctx, f.event1, f.player1)
	if err != nil || active.ID != self.ID {
		t.Fatalf("按 event+player 查 active 失败: %+v %v", active, err)
	}
	if _, err := f.uc.GetActiveAttribution(f.ctx, f.event1, uuid.New()); err == nil {
		t.Fatal("无归属应返回 ErrAttributionNotFound")
	} else {
		requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_NOT_FOUND.String())
	}
	byEvent, err := f.uc.ListByEvent(f.ctx, f.event1)
	if err != nil || len(byEvent) != 2 {
		t.Fatalf("按赛事列表异常: %+v err=%v", byEvent, err)
	}
	byInst, err := f.uc.ListByInstitution(f.ctx, f.instID1(), &f.event2)
	if err != nil || len(byInst) != 1 || byInst[0].ID != claim.ID {
		t.Fatalf("按机构+赛事列表异常: %+v err=%v", byInst, err)
	}
	all, err := f.uc.ListAttributions(f.ctx)
	if err != nil || len(all) != 3 {
		t.Fatalf("归属总列表异常: %+v err=%v", all, err)
	}
	if _, err := f.uc.GetAttribution(f.ctx, uuid.New()); err == nil {
		t.Fatal("不存在归属应报错")
	} else {
		requireReason(t, err, institutionv1.ErrorReason_ATTRIBUTION_NOT_FOUND.String())
	}
}
