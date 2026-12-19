package institution

import (
	"context"
	"strings"
	"testing"
	"time"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// fakeBalanceRepo 是机构余额仓储的内存替身，模拟条件更新、幂等键与流水恒等式。
type fakeBalanceRepo struct {
	balances map[uuid.UUID]*InstitutionBalance
	logs     map[string]*InstitutionBalanceLog
	logOrder []*InstitutionBalanceLog
}

func newFakeBalanceRepo() *fakeBalanceRepo {
	return &fakeBalanceRepo{
		balances: make(map[uuid.UUID]*InstitutionBalance),
		logs:     make(map[string]*InstitutionBalanceLog),
	}
}

func cloneBalance(in *InstitutionBalance) *InstitutionBalance {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneBalanceLog(in *InstitutionBalanceLog) *InstitutionBalanceLog {
	if in == nil {
		return nil
	}
	out := *in
	if in.RefType != nil {
		v := *in.RefType
		out.RefType = &v
	}
	if in.RefID != nil {
		v := *in.RefID
		out.RefID = &v
	}
	if in.OperatorAdminID != nil {
		v := *in.OperatorAdminID
		out.OperatorAdminID = &v
	}
	if in.Remark != nil {
		v := *in.Remark
		out.Remark = &v
	}
	return &out
}

func (r *fakeBalanceRepo) ApplyBalanceChange(
	_ context.Context,
	change *BalanceChange,
) (*InstitutionBalanceLog, *InstitutionBalance, bool, error) {
	if existing, ok := r.logs[change.IdempotencyKey]; ok {
		return cloneBalanceLog(existing), cloneBalance(r.balances[change.InstitutionID]), false, nil
	}
	bal, ok := r.balances[change.InstitutionID]
	if !ok {
		now := time.Now().UTC()
		bal = &InstitutionBalance{InstitutionID: change.InstitutionID, CreatedAt: now, UpdatedAt: now}
		r.balances[change.InstitutionID] = bal
	}
	pendingAfter := bal.PendingAmount + change.PendingDelta
	availableAfter := bal.AvailableAmount + change.AvailableDelta
	withdrawingAfter := bal.WithdrawingAmount + change.WithdrawingDelta
	if pendingAfter < 0 || withdrawingAfter < 0 {
		return nil, nil, false, ErrInstitutionBalanceInsufficient
	}
	if availableAfter < 0 && !change.AllowNegativeAvailable {
		return nil, nil, false, ErrInstitutionBalanceInsufficient
	}
	before := *bal
	now := time.Now().UTC()
	bal.PendingAmount = pendingAfter
	bal.AvailableAmount = availableAfter
	bal.WithdrawingAmount = withdrawingAfter
	bal.TotalEarned += change.TotalEarnedDelta
	bal.TotalWithdrawn += change.TotalWithdrawnDelta
	bal.UpdatedAt = now
	logEntry := &InstitutionBalanceLog{
		ID:                uuid.New(),
		InstitutionID:     change.InstitutionID,
		Type:              change.Type,
		Amount:            change.Amount,
		PendingBefore:     before.PendingAmount,
		PendingAfter:      pendingAfter,
		AvailableBefore:   before.AvailableAmount,
		AvailableAfter:    availableAfter,
		WithdrawingBefore: before.WithdrawingAmount,
		WithdrawingAfter:  withdrawingAfter,
		RefType:           change.RefType,
		RefID:             change.RefID,
		IdempotencyKey:    change.IdempotencyKey,
		OperatorAdminID:   change.OperatorAdminID,
		Remark:            change.Remark,
		CreatedAt:         now,
	}
	r.logs[change.IdempotencyKey] = logEntry
	r.logOrder = append(r.logOrder, logEntry)
	return cloneBalanceLog(logEntry), cloneBalance(bal), true, nil
}

func (r *fakeBalanceRepo) FindBalance(_ context.Context, institutionID uuid.UUID) (*InstitutionBalance, error) {
	bal, ok := r.balances[institutionID]
	if !ok {
		return nil, ErrInstitutionBalanceNotFound
	}
	return cloneBalance(bal), nil
}

func (r *fakeBalanceRepo) ListBalances(_ context.Context, _ ...biz.ListOption) ([]*InstitutionBalance, error) {
	out := make([]*InstitutionBalance, 0, len(r.balances))
	for _, b := range r.balances {
		out = append(out, cloneBalance(b))
	}
	return out, nil
}

func (r *fakeBalanceRepo) ListBalanceLogs(_ context.Context, _ ...biz.ListOption) ([]*InstitutionBalanceLog, error) {
	out := make([]*InstitutionBalanceLog, 0, len(r.logOrder))
	for _, l := range r.logOrder {
		out = append(out, cloneBalanceLog(l))
	}
	return out, nil
}

func (r *fakeBalanceRepo) FindBalanceLogByIdempotencyKey(_ context.Context, key string) (*InstitutionBalanceLog, error) {
	if l, ok := r.logs[key]; ok {
		return cloneBalanceLog(l), nil
	}
	return nil, nil
}

// fakeBalanceAuditRecorder 记录审计条目用于断言。
type fakeBalanceAuditRecorder struct {
	entries []audit.Entry
}

func (r *fakeBalanceAuditRecorder) Record(_ context.Context, entry audit.Entry) error {
	r.entries = append(r.entries, entry)
	return nil
}

func requireBalanceReason(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", kerrors.Reason(want))
	}
	if got, expected := kerrors.Reason(err), kerrors.Reason(want); got != expected {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", expected, got, err)
	}
}

func TestBalanceUsecase_ThreeBucketsInvariantAndAllTypes(t *testing.T) {
	ctx := context.Background()
	repo := newFakeBalanceRepo()
	uc := NewBalanceUsecase(repo, nil)
	instID := uuid.New()
	ref := uuid.New()
	otherRef := uuid.New()

	apply := func(req *BalanceRequest) *InstitutionBalanceLog {
		t.Helper()
		before, err := repo.FindBalance(ctx, instID)
		if err != nil {
			before = &InstitutionBalance{}
		}
		logEntry, bal, _, err := uc.ApplyBalanceChange(ctx, req)
		if err != nil {
			t.Fatalf("动账 %s 失败: %v", req.Type, err)
		}
		// 恒等式：before 与昨次余额一致，after 与本次余额一致
		if logEntry.PendingBefore != before.PendingAmount ||
			logEntry.AvailableBefore != before.AvailableAmount ||
			logEntry.WithdrawingBefore != before.WithdrawingAmount {
			t.Fatalf("流水 before 与变动前余额不一致: log=%+v before=%+v", logEntry, before)
		}
		if logEntry.PendingAfter != bal.PendingAmount ||
			logEntry.AvailableAfter != bal.AvailableAmount ||
			logEntry.WithdrawingAfter != bal.WithdrawingAmount {
			t.Fatalf("流水 after 与变动后余额不一致: log=%+v bal=%+v", logEntry, bal)
		}
		return logEntry
	}

	// 佣金链路：commission -> settle -> commission_cancel -> commission_reverse（允许 available 为负）
	l := apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeCommission, Amount: 10000,
		RefID: &ref, IdempotencyKey: "commission:c1"})
	if l.PendingBefore != 0 || l.PendingAfter != 10000 || l.AvailableAfter != 0 || l.RefType == nil || *l.RefType != BalanceRefTypeCommission {
		t.Fatalf("commission 流水异常: %+v", l)
	}
	l = apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeSettle, Amount: 6000,
		RefID: &ref, IdempotencyKey: "settle:c1"})
	if l.PendingBefore != 10000 || l.PendingAfter != 4000 ||
		l.AvailableBefore != 0 || l.AvailableAfter != 6000 {
		t.Fatalf("settle 流水异常: %+v", l)
	}
	bal, _ := uc.GetBalance(ctx, instID)
	if bal.TotalEarned != 6000 {
		t.Fatalf("settle 后 total_earned 应为 6000，实际 %d", bal.TotalEarned)
	}
	l = apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeCommissionCancel, Amount: 1500,
		RefID: &otherRef, IdempotencyKey: "commission_cancel:c2"})
	if l.PendingBefore != 4000 || l.PendingAfter != 2500 {
		t.Fatalf("commission_cancel 流水异常: %+v", l)
	}
	l = apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeCommissionReverse, Amount: 2000,
		RefID: &ref, IdempotencyKey: "commission_reverse:r1"})
	if l.AvailableBefore != 6000 || l.AvailableAfter != 4000 {
		t.Fatalf("commission_reverse 流水异常: %+v", l)
	}
	l = apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeCommissionReverse, Amount: 5000,
		RefID: &ref, IdempotencyKey: "commission_reverse:r2"})
	if l.AvailableBefore != 4000 || l.AvailableAfter != -1000 {
		t.Fatalf("大额 commission_reverse 应允许 available 为负: %+v", l)
	}
	bal, _ = uc.GetBalance(ctx, instID)
	if bal.AvailableAmount != -1000 || bal.PendingAmount != 2500 || bal.TotalEarned != -1000 {
		t.Fatalf("冲正后余额异常: %+v", bal)
	}

	// 提现链路：adjust 充值后再冻结/成功/解冻
	l = apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeAdjust,
		AvailableDelta: 10000, OperatorAdminID: &otherRef, Remark: strPtr("历史余额补录"),
		IdempotencyKey: "adjust:a0"})
	if l.AvailableBefore != -1000 || l.AvailableAfter != 9000 || l.RefType == nil || *l.RefType != BalanceRefTypeAdmin {
		t.Fatalf("adjust 流水异常: %+v", l)
	}
	l = apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeWithdrawFreeze, Amount: 4000,
		RefID: &ref, IdempotencyKey: "withdraw_freeze:w1"})
	if l.AvailableBefore != 9000 || l.AvailableAfter != 5000 ||
		l.WithdrawingBefore != 0 || l.WithdrawingAfter != 4000 || *l.RefType != BalanceRefTypeWithdrawal {
		t.Fatalf("withdraw_freeze 流水异常: %+v", l)
	}
	l = apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeWithdrawSuccess, Amount: 4000,
		ActualAmount: 3900, RefID: &ref, IdempotencyKey: "withdraw_success:w1"})
	if l.WithdrawingBefore != 4000 || l.WithdrawingAfter != 0 {
		t.Fatalf("withdraw_success 流水异常: %+v", l)
	}
	bal, _ = uc.GetBalance(ctx, instID)
	if bal.TotalWithdrawn != 3900 {
		t.Fatalf("withdraw_success 后 total_withdrawn 应为 3900，实际 %d", bal.TotalWithdrawn)
	}
	l = apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeWithdrawFreeze, Amount: 3000,
		RefID: &otherRef, IdempotencyKey: "withdraw_freeze:w2"})
	if l.AvailableAfter != 2000 || l.WithdrawingAfter != 3000 {
		t.Fatalf("第二次冻结流水异常: %+v", l)
	}
	l = apply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeWithdrawUnfreeze, Amount: 3000,
		RefID: &otherRef, IdempotencyKey: "withdraw_unfreeze:w2"})
	if l.WithdrawingBefore != 3000 || l.WithdrawingAfter != 0 ||
		l.AvailableBefore != 2000 || l.AvailableAfter != 5000 {
		t.Fatalf("withdraw_unfreeze 流水异常: %+v", l)
	}
	bal, _ = uc.GetBalance(ctx, instID)
	if bal.PendingAmount != 2500 || bal.AvailableAmount != 5000 || bal.WithdrawingAmount != 0 ||
		bal.TotalEarned != -1000 || bal.TotalWithdrawn != 3900 {
		t.Fatalf("最终余额异常: %+v", bal)
	}
}

func TestBalanceUsecase_ConditionalUpdatePreventsOverdraft(t *testing.T) {
	ctx := context.Background()
	repo := newFakeBalanceRepo()
	uc := NewBalanceUsecase(repo, nil)
	instID := uuid.New()
	ref := uuid.New()
	admin := uuid.New()

	// 先入账 pending=1000、available=500、withdrawing=200
	mustApply := func(req *BalanceRequest) {
		t.Helper()
		if _, _, _, err := uc.ApplyBalanceChange(ctx, req); err != nil {
			t.Fatalf("准备数据失败: %v", err)
		}
	}
	mustApply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeCommission, Amount: 1000,
		RefID: &ref, IdempotencyKey: "c1"})
	mustApply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeAdjust,
		AvailableDelta: 700, OperatorAdminID: &admin,
		Remark: strPtr("准备"), IdempotencyKey: "a1"})
	mustApply(&BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeWithdrawFreeze, Amount: 200,
		RefID: &ref, IdempotencyKey: "wf1"})

	before, _ := uc.GetBalance(ctx, instID)
	beforeLogs := len(repo.logOrder)

	cases := []struct {
		name string
		req  *BalanceRequest
	}{
		{"提现冻结超过可提现余额", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeWithdrawFreeze,
			Amount: 600, RefID: &ref, IdempotencyKey: "wf_over"}},
		{"佣金取消超过未结算余额", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeCommissionCancel,
			Amount: 1001, RefID: &ref, IdempotencyKey: "cancel_over"}},
		{"佣金结算超过未结算余额", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeSettle,
			Amount: 1001, RefID: &ref, IdempotencyKey: "settle_over"}},
		{"提现成功超过提现中余额", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeWithdrawSuccess,
			Amount: 201, ActualAmount: 201, RefID: &ref, IdempotencyKey: "success_over"}},
		{"提现解冻超过提现中余额", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeWithdrawUnfreeze,
			Amount: 201, RefID: &ref, IdempotencyKey: "unfreeze_over"}},
		{"调账扣减导致可提现为负", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeAdjust,
			AvailableDelta: -501, OperatorAdminID: &admin, Remark: strPtr("调减"), IdempotencyKey: "adj_over"}},
		{"调账扣减导致未结算为负", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeAdjust,
			PendingDelta: -1001, OperatorAdminID: &admin, Remark: strPtr("调减"), IdempotencyKey: "adj_pending_over"}},
	}
	for _, tc := range cases {
		_, _, created, err := uc.ApplyBalanceChange(ctx, tc.req)
		if created {
			t.Fatalf("%s: 不应成功动账", tc.name)
		}
		requireBalanceReason(t, err, ErrInstitutionBalanceInsufficient)
	}
	after, _ := uc.GetBalance(ctx, instID)
	if *after != *before {
		t.Fatalf("透支失败后余额不应变化: before=%+v after=%+v", before, after)
	}
	if len(repo.logOrder) != beforeLogs {
		t.Fatalf("透支失败不应写入流水: before=%d after=%d", beforeLogs, len(repo.logOrder))
	}
}

func TestBalanceUsecase_IdempotencyKey(t *testing.T) {
	ctx := context.Background()
	repo := newFakeBalanceRepo()
	uc := NewBalanceUsecase(repo, nil)
	instID := uuid.New()
	ref := uuid.New()
	req := &BalanceRequest{
		InstitutionID: instID, Type: BalanceLogTypeCommission, Amount: 3086,
		RefID: &ref, IdempotencyKey: "commission:fixed-key",
	}
	first, bal1, created, err := uc.ApplyBalanceChange(ctx, req)
	if err != nil || !created {
		t.Fatalf("首次动账失败: created=%v err=%v", created, err)
	}
	second, bal2, created, err := uc.ApplyBalanceChange(ctx, req)
	if err != nil {
		t.Fatalf("幂等重放失败: %v", err)
	}
	if created {
		t.Fatal("幂等重放不应 created=true")
	}
	if second.ID != first.ID || second.IdempotencyKey != req.IdempotencyKey {
		t.Fatalf("应返回已有流水: first=%+v second=%+v", first, second)
	}
	if bal2.PendingAmount != 3086 || bal1.PendingAmount != 3086 {
		t.Fatalf("幂等重放不应重复入账: bal1=%+v bal2=%+v", bal1, bal2)
	}
	if len(repo.logOrder) != 1 {
		t.Fatalf("幂等重放不应新增流水，实际 %d 条", len(repo.logOrder))
	}
}

func TestBalanceUsecase_Validation(t *testing.T) {
	ctx := context.Background()
	repo := newFakeBalanceRepo()
	uc := NewBalanceUsecase(repo, nil)
	instID := uuid.New()
	ref := uuid.New()
	admin := uuid.New()

	cases := []struct {
		name   string
		req    *BalanceRequest
		reason error
	}{
		{"非法类型", &BalanceRequest{InstitutionID: instID, Type: "bogus", Amount: 1, RefID: &ref, IdempotencyKey: "k1"}, ErrInvalidInstitutionBalanceChangeType},
		{"缺少机构", &BalanceRequest{Type: BalanceLogTypeCommission, Amount: 1, RefID: &ref, IdempotencyKey: "k2"}, ErrInvalidInstitutionBalanceParameter},
		{"缺少幂等键", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeCommission, Amount: 1, RefID: &ref}, ErrInvalidInstitutionBalanceParameter},
		{"金额非正", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeCommission, Amount: 0, RefID: &ref, IdempotencyKey: "k3"}, ErrInvalidInstitutionBalanceParameter},
		{"缺少关联佣金", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeCommission, Amount: 10, IdempotencyKey: "k4"}, ErrInvalidInstitutionBalanceParameter},
		{"实际到账超出申请金额", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeWithdrawSuccess, Amount: 10, ActualAmount: 11, RefID: &ref, IdempotencyKey: "k5"}, ErrInvalidInstitutionBalanceParameter},
		{"调账缺少管理员", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeAdjust, AvailableDelta: 10, Remark: strPtr("x"), IdempotencyKey: "k6"}, ErrInvalidInstitutionBalanceParameter},
		{"调账缺少备注", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeAdjust, AvailableDelta: 10, OperatorAdminID: &admin, IdempotencyKey: "k7"}, ErrInvalidInstitutionBalanceParameter},
		{"调账增量为 0", &BalanceRequest{InstitutionID: instID, Type: BalanceLogTypeAdjust, OperatorAdminID: &admin, Remark: strPtr("x"), IdempotencyKey: "k8"}, ErrInvalidInstitutionBalanceParameter},
	}
	for _, tc := range cases {
		_, _, _, err := uc.ApplyBalanceChange(ctx, tc.req)
		requireBalanceReason(t, err, tc.reason)
	}
	if len(repo.logOrder) != 0 {
		t.Fatalf("校验失败不应写入流水，实际 %d 条", len(repo.logOrder))
	}
}

func TestBalanceUsecase_AdjustAuditAndGeneratedKey(t *testing.T) {
	ctx := context.Background()
	repo := newFakeBalanceRepo()
	recorder := &fakeBalanceAuditRecorder{}
	uc := NewBalanceUsecase(repo, recorder)
	instID := uuid.New()
	admin := uuid.New()
	remark := "历史数据修正"

	logEntry, bal, created, err := uc.AdjustBalance(ctx, &BalanceRequest{
		InstitutionID: instID, Type: BalanceLogTypeAdjust,
		AvailableDelta:  5000,
		OperatorAdminID: &admin, Remark: &remark,
	})
	if err != nil || !created {
		t.Fatalf("调账失败: created=%v err=%v", created, err)
	}
	if bal.AvailableAmount != 5000 || logEntry.Type != BalanceLogTypeAdjust ||
		logEntry.Amount != 5000 || logEntry.Remark == nil || *logEntry.Remark != remark ||
		!strings.HasPrefix(logEntry.IdempotencyKey, "adjust:") {
		t.Fatalf("调账结果异常: log=%+v bal=%+v", logEntry, bal)
	}
	if len(recorder.entries) != 1 {
		t.Fatalf("调账应写 1 条审计，实际 %d", len(recorder.entries))
	}
	entry := recorder.entries[0]
	if entry.Action != audit.ActionInstitutionBalanceAdjust || entry.TargetType != balanceAuditTarget ||
		entry.TargetID != instID.String() || entry.AdminID == nil || *entry.AdminID != admin {
		t.Fatalf("调账审计条目异常: %+v", entry)
	}

	// 复用幂等键重放：不重复调账、不重复写审计
	key := logEntry.IdempotencyKey
	replayLog, replayBal, created, err := uc.AdjustBalance(ctx, &BalanceRequest{
		InstitutionID: instID, Type: BalanceLogTypeAdjust,
		AvailableDelta: 5000, IdempotencyKey: key,
		OperatorAdminID: &admin, Remark: &remark,
	})
	if err != nil || created {
		t.Fatalf("幂等重放结果异常: created=%v err=%v", created, err)
	}
	if replayLog.ID != logEntry.ID || replayBal.AvailableAmount != 5000 {
		t.Fatalf("幂等重放应返回已有流水与余额: log=%+v bal=%+v", replayLog, replayBal)
	}
	if len(recorder.entries) != 1 {
		t.Fatalf("幂等重放不应重复写审计，实际 %d 条", len(recorder.entries))
	}
}

func TestCommissionAccrualAndCancel_BalanceIntegration(t *testing.T) {
	f := newCommissionFixture(t)
	ctx := context.Background()

	// 支付成功计提佣金：同事务写入 pending 余额与 commission 流水
	orderID := uuid.New()
	itemID := uuid.New()
	f.seedOrder(orderID, string(orderbiz.StatusPaid), &CommissionOrderItem{
		OrderItemID: itemID, ItemType: orderbiz.ItemTypeRegistrationFee, Amount: 98000,
	})
	if err := f.uc.AccrueForOrder(ctx, orderID); err != nil {
		t.Fatalf("佣金计提失败: %v", err)
	}
	commission, err := f.repo.FindByOrderItemID(ctx, itemID)
	if err != nil {
		t.Fatal(err)
	}
	if commission.CommissionAmount != 9800 {
		t.Fatalf("佣金金额异常: %+v", commission)
	}
	bal, err := f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if err != nil {
		t.Fatalf("查询余额失败: %v", err)
	}
	if bal.PendingAmount != 9800 || bal.AvailableAmount != 0 || bal.WithdrawingAmount != 0 {
		t.Fatalf("计提后余额异常: %+v", bal)
	}
	logs, _ := f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 1 {
		t.Fatalf("期望 1 条 commission 流水，实际 %d", len(logs))
	}
	if logs[0].Type != BalanceLogTypeCommission || logs[0].Amount != 9800 ||
		logs[0].IdempotencyKey != "commission:"+commission.ID.String() ||
		logs[0].RefType == nil || *logs[0].RefType != BalanceRefTypeCommission ||
		logs[0].RefID == nil || *logs[0].RefID != commission.ID ||
		logs[0].PendingBefore != 0 || logs[0].PendingAfter != 9800 {
		t.Fatalf("commission 流水异常: %+v", logs[0])
	}

	// 幂等重放计提（例如重复回调）：不重复写佣金也不重复动账
	if err := f.uc.AccrueForOrder(ctx, orderID); err != nil {
		t.Fatalf("重复计提失败: %v", err)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 1 {
		t.Fatalf("重复计提不应新增流水，实际 %d 条", len(logs))
	}

	// 取消 pending 佣金：同事务扣减 pending 余额并写 commission_cancel 流水
	canceled, err := f.uc.CancelCommission(ctx, commission.ID, "full_refund")
	if err != nil {
		t.Fatalf("取消佣金失败: %v", err)
	}
	if canceled.Status != CommissionStatusCanceled || canceled.CanceledAt == nil ||
		canceled.CancelReason == nil || *canceled.CancelReason != "full_refund" {
		t.Fatalf("取消佣金结果异常: %+v", canceled)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.institution.ID)
	if bal.PendingAmount != 0 || bal.AvailableAmount != 0 {
		t.Fatalf("取消佣金后余额异常: %+v", bal)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 {
		t.Fatalf("期望 2 条流水，实际 %d", len(logs))
	}
	cancelLog := logs[1]
	if cancelLog.Type != BalanceLogTypeCommissionCancel || cancelLog.Amount != 9800 ||
		cancelLog.IdempotencyKey != "commission_cancel:"+commission.ID.String() ||
		cancelLog.PendingBefore != 9800 || cancelLog.PendingAfter != 0 {
		t.Fatalf("commission_cancel 流水异常: %+v", cancelLog)
	}

	// 重复取消幂等：不新增流水，余额不变
	again, err := f.uc.CancelCommission(ctx, commission.ID, "full_refund")
	if err != nil || again.Status != CommissionStatusCanceled {
		t.Fatalf("重复取消失败: %+v err=%v", again, err)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 {
		t.Fatalf("重复取消不应新增流水，实际 %d 条", len(logs))
	}
}
