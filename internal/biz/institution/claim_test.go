package institution

import (
	"context"
	stderrors "errors"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

// fakeClaimRepo 是认领申请仓储的内存替身，模拟 pending 部分唯一约束与事务回滚。
type fakeClaimRepo struct {
	items       map[uuid.UUID]*InstitutionStudentClaim
	attr        *fakeAttributionRepo
	createCalls int
	inTxCalls   int
}

func newFakeClaimRepo() *fakeClaimRepo {
	return &fakeClaimRepo{items: make(map[uuid.UUID]*InstitutionStudentClaim)}
}

func cloneClaim(in *InstitutionStudentClaim) *InstitutionStudentClaim {
	if in == nil {
		return nil
	}
	out := *in
	if in.ReviewedByAdminID != nil {
		v := *in.ReviewedByAdminID
		out.ReviewedByAdminID = &v
	}
	if in.ReviewedAt != nil {
		v := *in.ReviewedAt
		out.ReviewedAt = &v
	}
	if in.RejectReason != nil {
		v := *in.RejectReason
		out.RejectReason = &v
	}
	return &out
}

func (r *fakeClaimRepo) snapshot() map[uuid.UUID]*InstitutionStudentClaim {
	out := make(map[uuid.UUID]*InstitutionStudentClaim, len(r.items))
	for id, it := range r.items {
		out[id] = cloneClaim(it)
	}
	return out
}

func (r *fakeClaimRepo) pendingExists(institutionID, eventID, playerID uuid.UUID) bool {
	for _, it := range r.items {
		if it.InstitutionID == institutionID && it.EventID == eventID &&
			it.PlayerID == playerID && it.Status == ClaimStatusPending {
			return true
		}
	}
	return false
}

func (r *fakeClaimRepo) FindByID(_ context.Context, id uuid.UUID) (*InstitutionStudentClaim, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionClaimNotFound
	}
	return cloneClaim(it), nil
}

func (r *fakeClaimRepo) ListClaims(_ context.Context, _ ...biz.ListOption) ([]*InstitutionStudentClaim, error) {
	out := make([]*InstitutionStudentClaim, 0, len(r.items))
	for _, it := range r.items {
		out = append(out, cloneClaim(it))
	}
	return out, nil
}

func (r *fakeClaimRepo) ListByInstitution(_ context.Context, institutionID uuid.UUID, status string, eventID *uuid.UUID, limit, offset int) ([]*InstitutionStudentClaim, error) {
	matched := make([]*InstitutionStudentClaim, 0)
	for _, it := range r.items {
		if it.InstitutionID != institutionID {
			continue
		}
		if status != "" && it.Status != status {
			continue
		}
		if eventID != nil && it.EventID != *eventID {
			continue
		}
		matched = append(matched, cloneClaim(it))
	}
	if offset >= len(matched) {
		return []*InstitutionStudentClaim{}, nil
	}
	matched = matched[offset:]
	if limit > 0 && limit < len(matched) {
		matched = matched[:limit]
	}
	return matched, nil
}

func (r *fakeClaimRepo) CreateClaim(_ context.Context, in *InstitutionStudentClaim) (*InstitutionStudentClaim, error) {
	r.createCalls++
	if r.pendingExists(in.InstitutionID, in.EventID, in.PlayerID) {
		return nil, ErrInstitutionClaimAlreadyPending
	}
	stored := cloneClaim(in)
	if stored.ID == uuid.Nil {
		stored.ID = uuid.New()
	}
	if stored.Status == "" {
		stored.Status = ClaimStatusPending
	}
	now := time.Now().UTC()
	if stored.CreatedAt.IsZero() {
		stored.CreatedAt = now
	}
	stored.UpdatedAt = now
	r.items[stored.ID] = stored
	return cloneClaim(stored), nil
}

func (r *fakeClaimRepo) CancelClaim(_ context.Context, id, institutionID uuid.UUID, now time.Time) (*InstitutionStudentClaim, error) {
	it, ok := r.items[id]
	if !ok || it.InstitutionID != institutionID {
		return nil, ErrInstitutionClaimNotFound
	}
	if it.Status != ClaimStatusPending {
		return nil, ErrInstitutionClaimNotPending
	}
	it.Status = ClaimStatusCanceled
	it.UpdatedAt = now
	return cloneClaim(it), nil
}

func (r *fakeClaimRepo) ApproveClaim(_ context.Context, id uuid.UUID, adminID *uuid.UUID, reviewedAt time.Time) (*InstitutionStudentClaim, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionClaimNotFound
	}
	if it.Status != ClaimStatusPending {
		return nil, ErrInstitutionClaimNotPending
	}
	it.Status = ClaimStatusApproved
	it.ReviewedByAdminID = cloneUUIDPtr(adminID)
	reviewed := reviewedAt
	it.ReviewedAt = &reviewed
	it.RejectReason = nil
	it.UpdatedAt = reviewedAt
	return cloneClaim(it), nil
}

func (r *fakeClaimRepo) RejectClaim(_ context.Context, id uuid.UUID, adminID *uuid.UUID, reviewedAt time.Time, reason string) (*InstitutionStudentClaim, error) {
	it, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionClaimNotFound
	}
	if it.Status != ClaimStatusPending {
		return nil, ErrInstitutionClaimNotPending
	}
	it.Status = ClaimStatusRejected
	it.ReviewedByAdminID = cloneUUIDPtr(adminID)
	reviewed := reviewedAt
	it.ReviewedAt = &reviewed
	reasonCopy := reason
	it.RejectReason = &reasonCopy
	it.UpdatedAt = reviewedAt
	return cloneClaim(it), nil
}

func cloneUUIDPtr(id *uuid.UUID) *uuid.UUID {
	if id == nil {
		return nil
	}
	v := *id
	return &v
}

// RunInTx 模拟事务：回调失败时同时回滚认领表与归属表的内存状态。
func (r *fakeClaimRepo) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	r.inTxCalls++
	claimsBackup := r.snapshot()
	var attrBackup map[uuid.UUID]*EventStudentInstitution
	if r.attr != nil {
		attrBackup = make(map[uuid.UUID]*EventStudentInstitution, len(r.attr.items))
		for id, it := range r.attr.items {
			attrBackup[id] = cloneAttribution(it)
		}
	}
	if err := fn(ctx); err != nil {
		r.items = claimsBackup
		if r.attr != nil {
			r.attr.items = attrBackup
		}
		return err
	}
	return nil
}

// fakeClaimPlayerRepo 是完整实现 PlayerRepo 的内存替身，配合真实 PlayerUsecase 校验 HMAC 检索。
type fakeClaimPlayerRepo struct {
	items map[uuid.UUID]*playerbiz.Player
}

func newFakeClaimPlayerRepo() *fakeClaimPlayerRepo {
	return &fakeClaimPlayerRepo{items: make(map[uuid.UUID]*playerbiz.Player)}
}

func (r *fakeClaimPlayerRepo) FindByID(_ context.Context, id uuid.UUID) (*playerbiz.Player, error) {
	p, ok := r.items[id]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	cp := *p
	return &cp, nil
}

func (r *fakeClaimPlayerRepo) FindByPlayerNo(_ context.Context, playerNo string) (*playerbiz.Player, error) {
	for _, p := range r.items {
		if p.PlayerNo == playerNo {
			cp := *p
			return &cp, nil
		}
	}
	return nil, playerbiz.ErrPlayerNotFound
}

func (r *fakeClaimPlayerRepo) FindByIDCardHash(_ context.Context, hash string) (*playerbiz.Player, error) {
	for _, p := range r.items {
		if p.IDCardHash != nil && *p.IDCardHash == hash {
			cp := *p
			return &cp, nil
		}
	}
	return nil, playerbiz.ErrPlayerNotFound
}

func (r *fakeClaimPlayerRepo) ListPlayers(context.Context, ...biz.ListOption) ([]*playerbiz.Player, error) {
	out := make([]*playerbiz.Player, 0, len(r.items))
	for _, p := range r.items {
		cp := *p
		out = append(out, &cp)
	}
	return out, nil
}

func (r *fakeClaimPlayerRepo) CreatePlayer(_ context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	for _, existing := range r.items {
		if existing.PlayerNo == p.PlayerNo {
			return nil, playerbiz.ErrPlayerNoConflict
		}
		if p.IDCardHash != nil && existing.IDCardHash != nil && *existing.IDCardHash == *p.IDCardHash {
			return nil, playerbiz.ErrPlayerIDCardExists
		}
	}
	if p.ID == uuid.Nil {
		p.ID = uuid.New()
	}
	now := time.Now().UTC()
	cp := *p
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = now
	}
	cp.UpdatedAt = now
	r.items[cp.ID] = &cp
	return cloneClaimPlayer(&cp), nil
}

func (r *fakeClaimPlayerRepo) UpdatePlayer(_ context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	existing, ok := r.items[p.ID]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	for id, other := range r.items {
		if id == p.ID {
			continue
		}
		if p.IDCardHash != nil && other.IDCardHash != nil && *p.IDCardHash == *other.IDCardHash {
			return nil, playerbiz.ErrPlayerIDCardExists
		}
	}
	cp := *p
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = existing.CreatedAt
	}
	cp.UpdatedAt = time.Now().UTC()
	r.items[cp.ID] = &cp
	return cloneClaimPlayer(&cp), nil
}

func cloneClaimPlayer(p *playerbiz.Player) *playerbiz.Player {
	if p == nil {
		return nil
	}
	out := *p
	if p.IDCardHash != nil {
		v := *p.IDCardHash
		out.IDCardHash = &v
	}
	if p.MergedInto != nil {
		v := *p.MergedInto
		out.MergedInto = &v
	}
	return &out
}

type backfillCall struct {
	eventID       uuid.UUID
	playerID      uuid.UUID
	institutionID uuid.UUID
	attributionID uuid.UUID
}

type fakeCommissionBackfiller struct {
	calls []backfillCall
	err   error
}

func (f *fakeCommissionBackfiller) BackfillPaidOrderCommissions(
	_ context.Context,
	eventID, playerID, institutionID, attributionID uuid.UUID,
) error {
	f.calls = append(f.calls, backfillCall{eventID, playerID, institutionID, attributionID})
	return f.err
}

type claimFixture struct {
	uc           *InstitutionStudentClaimUsecase
	claims       *fakeClaimRepo
	attrs        *fakeAttributionRepo
	attrUC       *AttributionUsecase
	accounts     *fakeAccountRepo
	accountUC    *InstitutionAccountUsecase
	events       *fakeEventRepo
	playerRepo   *fakeClaimPlayerRepo
	players      *playerbiz.PlayerUsecase
	institutions *fakeInstitutionRepo
	instUC       *InstitutionUsecase
	recorder     *recordingRecorder
	backfiller   *fakeCommissionBackfiller
	adminID      uuid.UUID
	adminCtx     context.Context
	inst1        uuid.UUID
	inst2        uuid.UUID
	instPending  uuid.UUID
	event1       uuid.UUID
	event2       uuid.UUID
	offlineEv    uuid.UUID
	player1      uuid.UUID
	player2      uuid.UUID
	acct1        uuid.UUID
	acct2        uuid.UUID
	acctPending  uuid.UUID
	acctDisabled uuid.UUID
}

func newClaimFixture(t *testing.T) *claimFixture {
	t.Helper()
	t.Setenv("ID_CARD_HMAC_KEY", "claim-test-secret")
	ctx := context.Background()
	f := &claimFixture{}

	f.institutions = newFakeRepo()
	i1 := f.institutions.seed(&Institution{Name: "机构甲", Status: StatusActive, CommissionRate: 1000})
	i2 := f.institutions.seed(&Institution{Name: "机构乙", Status: StatusActive, CommissionRate: 1000})
	i3 := f.institutions.seed(&Institution{Name: "待审机构", Status: StatusPending, CommissionRate: 1000})
	f.inst1, f.inst2, f.instPending = i1.ID, i2.ID, i3.ID
	f.instUC = NewInstitutionUsecase(f.institutions)

	f.event1, f.event2, f.offlineEv = uuid.New(), uuid.New(), uuid.New()
	f.events = &fakeEventRepo{events: map[uuid.UUID]*eventbiz.Event{
		f.event1:    {ID: f.event1, Status: eventbiz.EventStatusRegistering},
		f.event2:    {ID: f.event2, Status: eventbiz.EventStatusFinished},
		f.offlineEv: {ID: f.offlineEv, Status: eventbiz.EventStatusOffline},
	}}

	f.playerRepo = newFakeClaimPlayerRepo()
	f.players = playerbiz.NewPlayerUsecase(f.playerRepo, nil)
	p1, err := f.players.CreatePlayer(ctx, &playerbiz.Player{Name: "张小雨", IDType: playerbiz.IDTypeIDCard}, "11010120140101123x")
	if err != nil {
		t.Fatalf("创建测试选手一失败: %v", err)
	}
	p2, err := f.players.CreatePlayer(ctx, &playerbiz.Player{Name: "李明", IDType: playerbiz.IDTypeIDCard}, "110101201402021234")
	if err != nil {
		t.Fatalf("创建测试选手二失败: %v", err)
	}
	f.player1, f.player2 = p1.ID, p2.ID

	f.accounts = newFakeAccountRepo()
	a1 := f.accounts.seed(&InstitutionAccount{InstitutionID: f.inst1, LoginPhone: "13800138011", PasswordHash: "x", Status: AccountStatusActive})
	a2 := f.accounts.seed(&InstitutionAccount{InstitutionID: f.inst2, LoginPhone: "13800138012", PasswordHash: "x", Status: AccountStatusActive})
	ap := f.accounts.seed(&InstitutionAccount{InstitutionID: f.instPending, LoginPhone: "13800138013", PasswordHash: "x", Status: AccountStatusActive})
	ad := f.accounts.seed(&InstitutionAccount{InstitutionID: f.inst1, LoginPhone: "13800138014", PasswordHash: "x", Status: AccountStatusDisabled})
	f.acct1, f.acct2, f.acctPending, f.acctDisabled = a1.ID, a2.ID, ap.ID, ad.ID
	f.accountUC = NewInstitutionAccountUsecase(f.accounts, f.institutions, nil)

	f.attrs = newFakeAttributionRepo()
	f.attrUC = NewAttributionUsecase(f.attrs, f.instUC, f.events, f.playerRepo, nil)

	f.claims = newFakeClaimRepo()
	f.claims.attr = f.attrs
	f.recorder = &recordingRecorder{}
	f.backfiller = &fakeCommissionBackfiller{}
	f.adminID = uuid.New()
	f.adminCtx = auth.NewContext(ctx, &auth.Auth{UserID: f.adminID, Access: auth.AccessAdmin})
	f.uc = NewInstitutionStudentClaimUsecase(
		f.claims, f.accountUC, f.events, f.players, f.attrUC, f.backfiller, f.recorder,
	)
	return f
}

func (f *claimFixture) applyInst1(eventID uuid.UUID, name, idCard string) (*InstitutionStudentClaim, error) {
	return f.uc.Apply(context.Background(), &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.inst1,
		AccountID:     f.acct1,
		EventID:       eventID,
		PlayerName:    name,
		IDCard:        idCard,
		IDType:        playerbiz.IDTypeIDCard,
	})
}

func requireClaimReason(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", errors.Reason(want))
	}
	if got, expected := errors.Reason(err), errors.Reason(want); got != expected {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", expected, got, err)
	}
}

func TestClaimApply_MatchPlayerValidationAndAuditFailure(t *testing.T) {
	f := newClaimFixture(t)
	ctx := context.Background()

	// 姓名与证件号归一化后匹配已有选手档案（证件号末尾 x/X 视为一致）
	claim, err := f.uc.Apply(ctx, &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.inst1,
		AccountID:     f.acct1,
		EventID:       f.event1,
		PlayerName:    "  张小雨  ",
		IDCard:        " 11010120140101123X ",
		IDType:        playerbiz.IDTypeIDCard,
	})
	if err != nil {
		t.Fatalf("申请认领失败: %v", err)
	}
	if claim.ID == uuid.Nil || claim.Status != ClaimStatusPending || claim.PlayerID != f.player1 ||
		claim.InstitutionID != f.inst1 || claim.EventID != f.event1 ||
		claim.NameSnapshot != "张小雨" || claim.AppliedByAccountID != f.acct1 {
		t.Fatalf("申请认领结果异常: %+v", claim)
	}
	if claim.ReviewedByAdminID != nil || claim.ReviewedAt != nil || claim.RejectReason != nil {
		t.Fatalf("新建申请不应包含审核字段: %+v", claim)
	}
	if claim.CreatedAt.IsZero() || claim.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未填充: %+v", claim)
	}
	if len(f.recorder.entries) != 1 || f.recorder.entries[0].Action != audit.ActionInstitutionClaimApply ||
		f.recorder.entries[0].TargetType != "institution_student_claim" ||
		f.recorder.entries[0].TargetID != claim.ID.String() {
		t.Fatalf("申请审计日志异常: %+v", f.recorder.entries)
	}

	// 重复 pending 申请冲突
	_, err = f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	requireClaimReason(t, err, ErrInstitutionClaimAlreadyPending)

	// 姓名与证件号不匹配
	_, err = f.applyInst1(f.event1, "张小雨改", "11010120140101123x")
	requireClaimReason(t, err, ErrInstitutionClaimPlayerNameMismatch)

	// 未建档证件号
	_, err = f.applyInst1(f.event1, "未建档", "110101201499991234")
	requireClaimReason(t, err, ErrInstitutionClaimPlayerNotRegistered)

	// 已合并选手档案
	merged, err := f.players.CreatePlayer(ctx, &playerbiz.Player{Name: "已合并", IDType: playerbiz.IDTypeIDCard}, "110101201403031234")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.players.MergePlayer(ctx, merged.ID, f.player1); err != nil {
		t.Fatal(err)
	}
	_, err = f.applyInst1(f.event1, "已合并", "110101201403031234")
	requireClaimReason(t, err, ErrInstitutionClaimPlayerMerged)

	// 已下架赛事不可申请
	_, err = f.applyInst1(f.offlineEv, "张小雨", "11010120140101123x")
	requireClaimReason(t, err, ErrInstitutionClaimEventNotAvailable)

	// 参数校验
	for _, in := range []*ApplyInstitutionStudentClaimInput{
		{InstitutionID: f.inst1, AccountID: f.acct1, EventID: f.event1, PlayerName: "  ", IDCard: "x"},
		{InstitutionID: f.inst1, AccountID: f.acct1, EventID: f.event1, PlayerName: "张小雨", IDCard: "  "},
		{InstitutionID: f.inst1, AccountID: f.acct1, EventID: f.event1, PlayerName: "张小雨", IDCard: "x", IDType: "bogus"},
		{InstitutionID: f.inst1, AccountID: f.acct1, EventID: uuid.Nil, PlayerName: "张小雨", IDCard: "11010120140101123x"},
		{InstitutionID: f.inst1, AccountID: uuid.Nil, EventID: f.event1, PlayerName: "张小雨", IDCard: "11010120140101123x"},
	} {
		_, err := f.uc.Apply(ctx, in)
		requireClaimReason(t, err, ErrInvalidInstitutionClaimParameter)
	}

	// 操作账号归属其他机构
	_, err = f.uc.Apply(ctx, &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.inst1, AccountID: f.acct2, EventID: f.event1,
		PlayerName: "李明", IDCard: "110101201402021234", IDType: playerbiz.IDTypeIDCard,
	})
	requireClaimReason(t, err, ErrInstitutionAccountNotFound)

	// 停用账号
	_, err = f.uc.Apply(ctx, &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.inst1, AccountID: f.acctDisabled, EventID: f.event1,
		PlayerName: "李明", IDCard: "110101201402021234", IDType: playerbiz.IDTypeIDCard,
	})
	requireClaimReason(t, err, ErrInstitutionAccountDisabled)

	// pending 机构不能申请
	_, err = f.uc.Apply(ctx, &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.instPending, AccountID: f.acctPending, EventID: f.event1,
		PlayerName: "李明", IDCard: "110101201402021234", IDType: playerbiz.IDTypeIDCard,
	})
	requireClaimReason(t, err, ErrInstitutionNotActive)

	// 审计写入失败不阻断业务
	f.recorder.err = stderrors.New("audit down")
	c2, err := f.applyInst1(f.event2, "李明", "110101201402021234")
	if err != nil || c2.Status != ClaimStatusPending {
		t.Fatalf("审计失败不应阻断申请: claim=%+v err=%v", c2, err)
	}
}

func TestClaimApply_PendingUniqueAndReapplyAfterCancel(t *testing.T) {
	f := newClaimFixture(t)
	ctx := context.Background()

	first, err := f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	if err != nil {
		t.Fatal(err)
	}
	// 同机构同赛事同选手 pending 唯一
	_, err = f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	requireClaimReason(t, err, ErrInstitutionClaimAlreadyPending)

	// 其他机构可同时存在 pending 申请
	other, err := f.uc.Apply(ctx, &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.inst2, AccountID: f.acct2, EventID: f.event1,
		PlayerName: "张小雨", IDCard: "11010120140101123x", IDType: playerbiz.IDTypeIDCard,
	})
	if err != nil || other.Status != ClaimStatusPending {
		t.Fatalf("其他机构 pending 申请应允许: %+v err=%v", other, err)
	}

	// 取消后可再次申请（部分唯一仅约束 pending）
	if _, err := f.uc.Cancel(ctx, f.inst1, f.acct1, first.ID); err != nil {
		t.Fatalf("取消申请失败: %v", err)
	}
	again, err := f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	if err != nil || again.Status != ClaimStatusPending {
		t.Fatalf("取消后重新申请失败: %+v err=%v", again, err)
	}

	// 驳回后同样可再次申请
	if _, err := f.uc.Reject(f.adminCtx, again.ID, &f.adminID, "信息有误"); err != nil {
		t.Fatalf("驳回申请失败: %v", err)
	}
	third, err := f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	if err != nil || third.Status != ClaimStatusPending {
		t.Fatalf("驳回后重新申请失败: %+v err=%v", third, err)
	}
}

func TestClaimCancelOwnershipListAndAuditFailure(t *testing.T) {
	f := newClaimFixture(t)
	ctx := context.Background()

	c1, err := f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	if err != nil {
		t.Fatal(err)
	}
	c2, err := f.applyInst1(f.event2, "张小雨", "11010120140101123x")
	if err != nil {
		t.Fatal(err)
	}

	// 其他机构不能取消/查询本机构申请
	_, err = f.uc.Cancel(ctx, f.inst2, f.acct2, c1.ID)
	requireClaimReason(t, err, ErrInstitutionClaimNotFound)
	_, err = f.uc.GetForInstitution(ctx, f.inst2, f.acct2, c1.ID)
	requireClaimReason(t, err, ErrInstitutionClaimNotFound)

	// 参数校验
	_, err = f.uc.Cancel(ctx, f.inst1, f.acct1, uuid.Nil)
	requireClaimReason(t, err, ErrInvalidInstitutionClaimID)
	_, err = f.uc.Cancel(ctx, f.inst1, f.acct1, uuid.New())
	requireClaimReason(t, err, ErrInstitutionClaimNotFound)
	_, err = f.uc.GetForInstitution(ctx, f.inst1, f.acct1, uuid.Nil)
	requireClaimReason(t, err, ErrInvalidInstitutionClaimID)
	_, err = f.uc.GetForInstitution(ctx, f.inst1, f.acct1, uuid.New())
	requireClaimReason(t, err, ErrInstitutionClaimNotFound)

	// 本机构取消成功，重复取消冲突
	canceled, err := f.uc.Cancel(ctx, f.inst1, f.acct1, c1.ID)
	if err != nil || canceled.Status != ClaimStatusCanceled {
		t.Fatalf("取消申请异常: %+v err=%v", canceled, err)
	}
	_, err = f.uc.Cancel(ctx, f.inst1, f.acct1, c1.ID)
	requireClaimReason(t, err, ErrInstitutionClaimNotPending)

	// 审计失败不阻断取消
	f.recorder.err = stderrors.New("audit down")
	canceled2, err := f.uc.Cancel(ctx, f.inst1, f.acct1, c2.ID)
	if err != nil || canceled2.Status != ClaimStatusCanceled {
		t.Fatalf("审计失败不应阻断取消: %+v err=%v", canceled2, err)
	}
	f.recorder.err = nil

	// 列表：按机构隔离、状态与赛事过滤、分页
	if _, err := f.applyInst1(f.event1, "张小雨", "11010120140101123x"); err != nil {
		t.Fatalf("重新提交张小雨申请失败: %v", err)
	}
	if _, err := f.uc.Apply(ctx, &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.inst1, AccountID: f.acct1, EventID: f.event1,
		PlayerName: "李明", IDCard: "110101201402021234", IDType: playerbiz.IDTypeIDCard,
	}); err != nil {
		t.Fatalf("提交李明申请失败: %v", err)
	}
	// 为机构 2 创建一条，确认列表隔离
	if _, err := f.uc.Apply(ctx, &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.inst2, AccountID: f.acct2, EventID: f.event2,
		PlayerName: "李明", IDCard: "110101201402021234", IDType: playerbiz.IDTypeIDCard,
	}); err != nil {
		t.Fatal(err)
	}
	pending, err := f.uc.ListForInstitution(ctx, f.inst1, f.acct1, ClaimStatusPending, &f.event1, 10, 0)
	if err != nil {
		t.Fatalf("机构列表查询失败: %v", err)
	}
	for _, it := range pending {
		if it.InstitutionID != f.inst1 || it.EventID != f.event1 || it.Status != ClaimStatusPending {
			t.Fatalf("机构列表过滤异常: %+v", it)
		}
	}
	if len(pending) == 0 {
		t.Fatal("机构列表应包含刚创建的 pending 申请")
	}
	allInst1, err := f.uc.ListForInstitution(ctx, f.inst1, f.acct1, "", nil, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range allInst1 {
		if it.InstitutionID != f.inst1 {
			t.Fatalf("机构列表泄漏其他机构记录: %+v", it)
		}
	}
	// 非法状态参数
	_, err = f.uc.ListForInstitution(ctx, f.inst1, f.acct1, "bogus", nil, 10, 0)
	requireClaimReason(t, err, ErrInvalidInstitutionClaimParameter)

	// 后台列表/详情
	adminList, err := f.uc.ListAll(ctx)
	if err != nil || len(adminList) == 0 {
		t.Fatalf("后台列表查询失败: len=%d err=%v", len(adminList), err)
	}
	got, err := f.uc.Get(ctx, c1.ID)
	if err != nil || got.ID != c1.ID || got.Status != ClaimStatusCanceled {
		t.Fatalf("后台详情异常: %+v err=%v", got, err)
	}
	_, err = f.uc.Get(ctx, uuid.Nil)
	requireClaimReason(t, err, ErrInvalidInstitutionClaimID)
	_, err = f.uc.Get(ctx, uuid.New())
	requireClaimReason(t, err, ErrInstitutionClaimNotFound)
	// 停用账号查询被拒绝
	_, err = f.uc.ListForInstitution(ctx, f.inst1, f.acctDisabled, "", nil, 10, 0)
	requireClaimReason(t, err, ErrInstitutionAccountDisabled)
}

func TestClaimApprove_AttributionIdempotentConflictAndBackfill(t *testing.T) {
	f := newClaimFixture(t)
	ctx := context.Background()

	claim, err := f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	if err != nil {
		t.Fatal(err)
	}

	approved, err := f.uc.Approve(f.adminCtx, claim.ID, &f.adminID)
	if err != nil {
		t.Fatalf("审批通过失败: %v", err)
	}
	if approved.Status != ClaimStatusApproved || approved.ReviewedByAdminID == nil ||
		*approved.ReviewedByAdminID != f.adminID || approved.ReviewedAt == nil || approved.RejectReason != nil {
		t.Fatalf("审批结果字段异常: %+v", approved)
	}
	attr := f.attrs.activeFor(f.event1, f.player1)
	if attr == nil || attr.InstitutionID != f.inst1 || attr.Source != SourceClaimApproved ||
		attr.ClaimID == nil || *attr.ClaimID != claim.ID || attr.Status != StatusAttributionActive ||
		attr.CreatedByAdminID == nil || *attr.CreatedByAdminID != f.adminID {
		t.Fatalf("审批通过应写入 claim_approved 归属: %+v", attr)
	}
	if len(f.backfiller.calls) != 1 {
		t.Fatalf("佣金补建应调用一次，实际=%d", len(f.backfiller.calls))
	}
	call := f.backfiller.calls[0]
	if call.eventID != f.event1 || call.playerID != f.player1 || call.institutionID != f.inst1 || call.attributionID != attr.ID {
		t.Fatalf("佣金补建参数异常: %+v", call)
	}
	if len(f.recorder.entries) == 0 {
		t.Fatal("审批通过应写审计日志")
	}
	approveLog := f.recorder.entries[len(f.recorder.entries)-1]
	if approveLog.Action != audit.ActionInstitutionClaimApprove || approveLog.TargetID != claim.ID.String() ||
		approveLog.AdminID == nil || *approveLog.AdminID != f.adminID {
		t.Fatalf("审批审计日志异常: %+v", approveLog)
	}

	// 已审核申请不可再次审核
	_, err = f.uc.Approve(f.adminCtx, claim.ID, &f.adminID)
	requireClaimReason(t, err, ErrInstitutionClaimNotPending)

	// 同机构已有 active 归属：幂等成功并确保新 claim 置 approved，不新建归属
	sameClaim, err := f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	if err != nil {
		t.Fatalf("审批通过后同机构可再次提交申请: %v", err)
	}
	createCallsBefore := f.attrs.createCalls
	sameApproved, err := f.uc.Approve(f.adminCtx, sameClaim.ID, &f.adminID)
	if err != nil {
		t.Fatalf("同机构归属幂等审批失败: %v", err)
	}
	if sameApproved.Status != ClaimStatusApproved {
		t.Fatalf("同机构幂等审批应置 approved: %+v", sameApproved)
	}
	if f.attrs.createCalls != createCallsBefore {
		t.Fatalf("同机构已有归属不应再次创建归属: before=%d after=%d", createCallsBefore, f.attrs.createCalls)
	}
	if again := f.attrs.activeFor(f.event1, f.player1); again == nil || again.ID != attr.ID {
		t.Fatalf("同机构已有归属不应变化: %+v", again)
	}
	if len(f.backfiller.calls) != 2 || f.backfiller.calls[1].attributionID != attr.ID {
		t.Fatalf("同机构幂等审批也应调用补建（幂等）: %+v", f.backfiller.calls)
	}

	// 其他机构 active 归属存在：拒绝审批（提示撤销），claim 保持 pending（事务回滚）
	otherClaim, err := f.uc.Apply(ctx, &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.inst2, AccountID: f.acct2, EventID: f.event1,
		PlayerName: "张小雨", IDCard: "11010120140101123x", IDType: playerbiz.IDTypeIDCard,
	})
	if err != nil {
		t.Fatal(err)
	}
	backfillBefore := len(f.backfiller.calls)
	_, err = f.uc.Approve(f.adminCtx, otherClaim.ID, &f.adminID)
	requireClaimReason(t, err, ErrInstitutionClaimAttributionConflict)
	if !strings.Contains(err.Error(), "撤销") {
		t.Fatalf("归属冲突错误应提示先撤销: %v", err)
	}
	stillPending, err := f.claims.FindByID(ctx, otherClaim.ID)
	if err != nil || stillPending.Status != ClaimStatusPending || stillPending.ReviewedAt != nil {
		t.Fatalf("审批冲突应回滚 claim 状态: %+v err=%v", stillPending, err)
	}
	if len(f.backfiller.calls) != backfillBefore {
		t.Fatal("审批冲突不应调用佣金补建")
	}
	if active := f.attrs.activeFor(f.event1, f.player1); active == nil || active.InstitutionID != f.inst1 {
		t.Fatalf("原归属不应被修改: %+v", active)
	}

	// 管理员撤销旧归属后可审批通过，新归属 source=claim_approved 且 claim_id 指向新申请
	if _, err := f.attrUC.Revoke(f.adminCtx, attr.ID, "机构变更"); err != nil {
		t.Fatalf("撤销旧归属失败: %v", err)
	}
	otherApproved, err := f.uc.Approve(f.adminCtx, otherClaim.ID, &f.adminID)
	if err != nil {
		t.Fatalf("撤销后审批通过失败: %v", err)
	}
	if otherApproved.Status != ClaimStatusApproved {
		t.Fatalf("撤销后审批结果异常: %+v", otherApproved)
	}
	newAttr := f.attrs.activeFor(f.event1, f.player1)
	if newAttr == nil || newAttr.InstitutionID != f.inst2 || newAttr.Source != SourceClaimApproved ||
		newAttr.ClaimID == nil || *newAttr.ClaimID != otherClaim.ID || newAttr.ID == attr.ID {
		t.Fatalf("撤销后新归属异常: %+v", newAttr)
	}

	// 审批时机构已被停用：拒绝并回滚
	disabledClaim, err := f.applyInst1(f.event2, "张小雨", "11010120140101123x")
	if err != nil {
		t.Fatal(err)
	}
	inst := f.institutions.items[f.inst1]
	inst.Status = StatusDisabled
	_, err = f.uc.Approve(f.adminCtx, disabledClaim.ID, &f.adminID)
	requireClaimReason(t, err, ErrInstitutionNotActive)
	stillPending, err = f.claims.FindByID(ctx, disabledClaim.ID)
	if err != nil || stillPending.Status != ClaimStatusPending {
		t.Fatalf("审批失败应回滚 claim 状态: %+v err=%v", stillPending, err)
	}
}

func TestClaimApprove_BackfillFailureRollsBackAndAuditFailureNonBlocking(t *testing.T) {
	f := newClaimFixture(t)
	ctx := context.Background()

	claim, err := f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	if err != nil {
		t.Fatal(err)
	}
	backfillErr := stderrors.New("backfill commission failed")
	f.backfiller.err = backfillErr
	_, err = f.uc.Approve(f.adminCtx, claim.ID, &f.adminID)
	if !stderrors.Is(err, backfillErr) {
		t.Fatalf("期望返回补建佣金错误，实际=%v", err)
	}
	// 回滚：claim 仍待审核、归属未创建、未写审计
	pending, err := f.claims.FindByID(ctx, claim.ID)
	if err != nil || pending.Status != ClaimStatusPending || pending.ReviewedByAdminID != nil || pending.ReviewedAt != nil {
		t.Fatalf("补建失败应回滚 claim 状态: %+v err=%v", pending, err)
	}
	if f.attrs.activeFor(f.event1, f.player1) != nil || len(f.attrs.items) != 0 {
		t.Fatalf("补建失败应回滚归属写入: attrs=%+v items=%d", f.attrs.activeFor(f.event1, f.player1), len(f.attrs.items))
	}
	if len(f.recorder.entries) != 1 { // 仅申请审计，审批不应写入
		t.Fatalf("补建失败不应写审批审计: %+v", f.recorder.entries)
	}

	// 失败后重试成功
	f.backfiller.err = nil
	approved, err := f.uc.Approve(f.adminCtx, claim.ID, &f.adminID)
	if err != nil || approved.Status != ClaimStatusApproved {
		t.Fatalf("重试审批失败: %+v err=%v", approved, err)
	}
	if f.attrs.activeFor(f.event1, f.player1) == nil {
		t.Fatal("重试成功后应写入归属")
	}

	// 审计失败不阻断审批
	f.recorder.err = stderrors.New("audit down")
	c2, err := f.uc.Apply(ctx, &ApplyInstitutionStudentClaimInput{
		InstitutionID: f.inst1, AccountID: f.acct1, EventID: f.event2,
		PlayerName: "张小雨", IDCard: "11010120140101123x", IDType: playerbiz.IDTypeIDCard,
	})
	if err != nil {
		t.Fatalf("审计失败不应阻断申请: %v", err)
	}
	if _, err := f.uc.Approve(f.adminCtx, c2.ID, &f.adminID); err != nil {
		t.Fatalf("审计失败不应阻断审批: %v", err)
	}
}

func TestClaimRejectAndGetForInstitution(t *testing.T) {
	f := newClaimFixture(t)
	ctx := context.Background()

	claim, err := f.applyInst1(f.event1, "张小雨", "11010120140101123x")
	if err != nil {
		t.Fatal(err)
	}
	// 参数校验
	_, err = f.uc.Reject(f.adminCtx, uuid.Nil, &f.adminID, "x")
	requireClaimReason(t, err, ErrInvalidInstitutionClaimID)
	_, err = f.uc.Reject(f.adminCtx, uuid.New(), &f.adminID, "x")
	requireClaimReason(t, err, ErrInstitutionClaimNotFound)
	_, err = f.uc.Reject(f.adminCtx, claim.ID, &f.adminID, "   ")
	requireClaimReason(t, err, ErrInvalidInstitutionClaimParameter)
	_, err = f.uc.Reject(f.adminCtx, claim.ID, &f.adminID, strings.Repeat("长", 501))
	requireClaimReason(t, err, ErrInvalidInstitutionClaimParameter)

	rejected, err := f.uc.Reject(f.adminCtx, claim.ID, &f.adminID, "  资料不符  ")
	if err != nil {
		t.Fatalf("驳回申请失败: %v", err)
	}
	if rejected.Status != ClaimStatusRejected || rejected.ReviewedByAdminID == nil ||
		*rejected.ReviewedByAdminID != f.adminID || rejected.ReviewedAt == nil ||
		rejected.RejectReason == nil || *rejected.RejectReason != "资料不符" {
		t.Fatalf("驳回结果字段异常: %+v", rejected)
	}
	last := f.recorder.entries[len(f.recorder.entries)-1]
	if last.Action != audit.ActionInstitutionClaimReject || last.TargetID != claim.ID.String() {
		t.Fatalf("驳回审计异常: %+v", last)
	}
	// 已驳回不可再次审核/取消
	_, err = f.uc.Reject(f.adminCtx, claim.ID, &f.adminID, "再次")
	requireClaimReason(t, err, ErrInstitutionClaimNotPending)
	_, err = f.uc.Approve(f.adminCtx, claim.ID, &f.adminID)
	requireClaimReason(t, err, ErrInstitutionClaimNotPending)
	_, err = f.uc.Cancel(ctx, f.inst1, f.acct1, claim.ID)
	requireClaimReason(t, err, ErrInstitutionClaimNotPending)

	// 机构详情可查本机构申请
	got, err := f.uc.GetForInstitution(ctx, f.inst1, f.acct1, claim.ID)
	if err != nil || got.ID != claim.ID || got.Status != ClaimStatusRejected {
		t.Fatalf("机构详情异常: %+v err=%v", got, err)
	}
}
