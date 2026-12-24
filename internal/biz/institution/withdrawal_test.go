package institution

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	kerrors "github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// fakeWithdrawalRepo 是提现单仓储的内存替身，模拟唯一约束、条件更新与事务回滚。
type fakeWithdrawalRepo struct {
	items       map[uuid.UUID]*InstitutionWithdrawal
	order       []uuid.UUID
	balanceRepo *fakeBalanceRepo
}

func newFakeWithdrawalRepo(balanceRepo *fakeBalanceRepo) *fakeWithdrawalRepo {
	return &fakeWithdrawalRepo{
		items:       make(map[uuid.UUID]*InstitutionWithdrawal),
		balanceRepo: balanceRepo,
	}
}

func cloneWithdrawal(w *InstitutionWithdrawal) *InstitutionWithdrawal {
	if w == nil {
		return nil
	}
	out := *w
	cpStr := func(v *string) *string {
		if v == nil {
			return nil
		}
		s := *v
		return &s
	}
	cpUUID := func(v *uuid.UUID) *uuid.UUID {
		if v == nil {
			return nil
		}
		u := *v
		return &u
	}
	cpTime := func(v *time.Time) *time.Time {
		if v == nil {
			return nil
		}
		t := *v
		return &t
	}
	out.RequestID = cpStr(w.RequestID)
	out.PayoutOpenID = cpStr(w.PayoutOpenID)
	out.PayoutInfo = cpStr(w.PayoutInfo)
	out.WxTransferID = cpStr(w.WxTransferID)
	out.LastError = cpStr(w.LastError)
	out.ApprovedByAdminID = cpUUID(w.ApprovedByAdminID)
	out.ApprovedAt = cpTime(w.ApprovedAt)
	out.PaidAt = cpTime(w.PaidAt)
	out.FailedAt = cpTime(w.FailedAt)
	out.RejectReason = cpStr(w.RejectReason)
	out.FailReason = cpStr(w.FailReason)
	out.Remark = cpStr(w.Remark)
	return &out
}

func (r *fakeWithdrawalRepo) snapshot() (map[uuid.UUID]*InstitutionWithdrawal, []uuid.UUID, map[uuid.UUID]*InstitutionBalance, map[string]*InstitutionBalanceLog, []*InstitutionBalanceLog) {
	items := make(map[uuid.UUID]*InstitutionWithdrawal, len(r.items))
	for k, v := range r.items {
		items[k] = cloneWithdrawal(v)
	}
	order := append([]uuid.UUID{}, r.order...)
	var bals map[uuid.UUID]*InstitutionBalance
	var logs map[string]*InstitutionBalanceLog
	var logOrder []*InstitutionBalanceLog
	if r.balanceRepo != nil {
		bals = make(map[uuid.UUID]*InstitutionBalance, len(r.balanceRepo.balances))
		for k, v := range r.balanceRepo.balances {
			bals[k] = cloneBalance(v)
		}
		logs = make(map[string]*InstitutionBalanceLog, len(r.balanceRepo.logs))
		for k, v := range r.balanceRepo.logs {
			logs[k] = cloneBalanceLog(v)
		}
		logOrder = append([]*InstitutionBalanceLog{}, r.balanceRepo.logOrder...)
	}
	return items, order, bals, logs, logOrder
}

func (r *fakeWithdrawalRepo) restore(items map[uuid.UUID]*InstitutionWithdrawal, order []uuid.UUID, bals map[uuid.UUID]*InstitutionBalance, logs map[string]*InstitutionBalanceLog, logOrder []*InstitutionBalanceLog) {
	r.items = items
	r.order = order
	if r.balanceRepo != nil {
		r.balanceRepo.balances = bals
		r.balanceRepo.logs = logs
		r.balanceRepo.logOrder = logOrder
	}
}

func (r *fakeWithdrawalRepo) RunInTx(ctx context.Context, fn func(context.Context) error) error {
	items, order, bals, logs, logOrder := r.snapshot()
	if err := fn(ctx); err != nil {
		r.restore(items, order, bals, logs, logOrder)
		return err
	}
	return nil
}

func (r *fakeWithdrawalRepo) FindByID(_ context.Context, id uuid.UUID) (*InstitutionWithdrawal, error) {
	w, ok := r.items[id]
	if !ok {
		return nil, ErrInstitutionWithdrawalNotFound
	}
	return cloneWithdrawal(w), nil
}

func (r *fakeWithdrawalRepo) FindByInstitutionRequest(_ context.Context, institutionID uuid.UUID, requestID string) (*InstitutionWithdrawal, error) {
	for _, id := range r.order {
		w := r.items[id]
		if w.InstitutionID == institutionID && w.RequestID != nil && *w.RequestID == requestID {
			return cloneWithdrawal(w), nil
		}
	}
	return nil, ErrInstitutionWithdrawalNotFound
}

func (r *fakeWithdrawalRepo) list(baseInst *uuid.UUID, opts ...biz.ListOption) ([]*InstitutionWithdrawal, error) {
	o := biz.ListOptions{Limit: 20}
	for _, opt := range opts {
		opt(&o)
	}
	out := make([]*InstitutionWithdrawal, 0)
	for _, id := range r.order {
		w, ok := r.items[id]
		if !ok {
			continue
		}
		if baseInst != nil && w.InstitutionID != *baseInst {
			continue
		}
		out = append(out, cloneWithdrawal(w))
	}
	if o.Offset >= len(out) {
		return []*InstitutionWithdrawal{}, nil
	}
	out = out[o.Offset:]
	if o.Limit >= 0 && o.Limit < len(out) {
		out = out[:o.Limit]
	}
	return out, nil
}

func (r *fakeWithdrawalRepo) ListWithdrawals(_ context.Context, opts ...biz.ListOption) ([]*InstitutionWithdrawal, error) {
	return r.list(nil, opts...)
}

func (r *fakeWithdrawalRepo) ListByInstitution(_ context.Context, institutionID uuid.UUID, opts ...biz.ListOption) ([]*InstitutionWithdrawal, error) {
	return r.list(&institutionID, opts...)
}

func (r *fakeWithdrawalRepo) CreateWithdrawal(_ context.Context, in *InstitutionWithdrawal) (*InstitutionWithdrawal, error) {
	for _, existing := range r.items {
		if existing.WithdrawalNo == in.WithdrawalNo || existing.WxTransferNo == in.WxTransferNo {
			return nil, ErrInstitutionWithdrawalNoConflict
		}
		if in.RequestID != nil && existing.InstitutionID == in.InstitutionID &&
			existing.RequestID != nil && *existing.RequestID == *in.RequestID {
			return nil, ErrInstitutionWithdrawalRequestConflict
		}
	}
	created := cloneWithdrawal(in)
	if created.ID == uuid.Nil {
		created.ID = uuid.New()
	}
	now := time.Now().UTC()
	if created.CreatedAt.IsZero() {
		created.CreatedAt = now
	}
	created.UpdatedAt = now
	if created.Status == "" {
		created.Status = WithdrawalStatusPending
	}
	r.items[created.ID] = created
	r.order = append(r.order, created.ID)
	return cloneWithdrawal(created), nil
}

func (r *fakeWithdrawalRepo) ApproveWithdrawal(_ context.Context, id, adminID uuid.UUID, now time.Time) (*InstitutionWithdrawal, bool, error) {
	w, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionWithdrawalNotFound
	}
	if w.Status != WithdrawalStatusPending {
		return cloneWithdrawal(w), false, nil
	}
	w.Status = WithdrawalStatusApproved
	w.ApprovedByAdminID = &adminID
	at := now
	w.ApprovedAt = &at
	w.UpdatedAt = now
	return cloneWithdrawal(w), true, nil
}

func (r *fakeWithdrawalRepo) RejectWithdrawal(_ context.Context, id uuid.UUID, reason string, now time.Time) (*InstitutionWithdrawal, bool, error) {
	w, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionWithdrawalNotFound
	}
	if w.Status != WithdrawalStatusPending {
		return cloneWithdrawal(w), false, nil
	}
	w.Status = WithdrawalStatusRejected
	rr := reason
	w.RejectReason = &rr
	w.UpdatedAt = now
	return cloneWithdrawal(w), true, nil
}

func (r *fakeWithdrawalRepo) StartPay(_ context.Context, id uuid.UUID, fromStatus string, now time.Time) (*InstitutionWithdrawal, bool, error) {
	w, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionWithdrawalNotFound
	}
	if w.Status != fromStatus {
		return cloneWithdrawal(w), false, nil
	}
	w.Status = WithdrawalStatusPaying
	w.Attempts++
	w.FailReason = nil
	w.UpdatedAt = now
	return cloneWithdrawal(w), true, nil
}

func (r *fakeWithdrawalRepo) MarkPaid(_ context.Context, id uuid.UUID, transferID string, now time.Time) (*InstitutionWithdrawal, bool, error) {
	w, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionWithdrawalNotFound
	}
	if w.Status != WithdrawalStatusPaying {
		return cloneWithdrawal(w), false, nil
	}
	w.Status = WithdrawalStatusPaid
	at := now
	w.PaidAt = &at
	w.FailReason = nil
	w.LastError = nil
	if strings.TrimSpace(transferID) != "" {
		tid := transferID
		w.WxTransferID = &tid
	} else {
		w.WxTransferID = nil
	}
	w.UpdatedAt = now
	return cloneWithdrawal(w), true, nil
}

func (r *fakeWithdrawalRepo) MarkFailed(_ context.Context, id uuid.UUID, reason string, now time.Time) (*InstitutionWithdrawal, bool, error) {
	w, ok := r.items[id]
	if !ok {
		return nil, false, ErrInstitutionWithdrawalNotFound
	}
	if w.Status != WithdrawalStatusPaying {
		return cloneWithdrawal(w), false, nil
	}
	w.Status = WithdrawalStatusFailed
	at := now
	w.FailedAt = &at
	r2 := reason
	w.FailReason = &r2
	w.LastError = &r2
	w.UpdatedAt = now
	return cloneWithdrawal(w), true, nil
}

// fakeWithdrawalGateway 记录调用并可按顺序注入失败。
type fakeWithdrawalGateway struct {
	calls       []*TransferRequest
	failFirst   int
	transferErr error
}

func (g *fakeWithdrawalGateway) Transfer(_ context.Context, req *TransferRequest) (*TransferResult, error) {
	cp := *req
	g.calls = append(g.calls, &cp)
	if g.transferErr != nil {
		return nil, g.transferErr
	}
	if len(g.calls) <= g.failFirst {
		return &TransferResult{State: TransferStateFailed, FailReason: "mock transfer failed"}, nil
	}
	return &TransferResult{TransferID: "T-" + req.WxTransferNo, State: TransferStateSuccess}, nil
}

func (g *fakeWithdrawalGateway) QueryTransfer(_ context.Context, wxTransferNo string) (*TransferResult, error) {
	return &TransferResult{TransferID: "T-" + wxTransferNo, State: TransferStateSuccess}, nil
}

type withdrawalFixture struct {
	payout      *payoutFixture
	balanceRepo *fakeBalanceRepo
	balanceUC   *BalanceUsecase
	repo        *fakeWithdrawalRepo
	gateway     *fakeWithdrawalGateway
	settings    *fakeCommissionSettingRepo
	uc          *InstitutionWithdrawalUsecase
	inst        *Institution
	acct        *InstitutionAccount
	payoutAcct  *InstitutionPayoutAccount
}

func newWithdrawalFixture(t *testing.T) *withdrawalFixture {
	t.Helper()
	pf := newPayoutFixture()
	inst, acct := pf.activeInstitution("提现测试机构", "13800138060")
	payoutAcct := pf.payoutRepo.seed(&InstitutionPayoutAccount{
		InstitutionID: inst.ID,
		Channel:       ChannelWxTransfer,
		WxAppID:       strPtr("wx-app-1"),
		WxOpenID:      strPtr("oUpF8uMuAJO_M2pxb1Q9zNjWeS6o"),
		PayeeName:     "张三",
		Verified:      true,
		IsDefault:     true,
		Status:        PayoutStatusActive,
	})
	balanceRepo := newFakeBalanceRepo()
	balanceUC := NewBalanceUsecase(balanceRepo, nil)
	repo := newFakeWithdrawalRepo(balanceRepo)
	gateway := &fakeWithdrawalGateway{}
	settings := newFakeCommissionSettingRepo()
	uc := NewInstitutionWithdrawalUsecase(repo, pf.instUC, pf.uc, balanceUC, gateway, settings, pf.rec)
	return &withdrawalFixture{
		payout: pf, balanceRepo: balanceRepo, balanceUC: balanceUC, repo: repo,
		gateway: gateway, settings: settings, uc: uc, inst: inst, acct: acct, payoutAcct: payoutAcct,
	}
}

func (f *withdrawalFixture) setAvailableFor(instID uuid.UUID, available int64) {
	now := time.Now().UTC()
	if bal, ok := f.balanceRepo.balances[instID]; ok {
		bal.AvailableAmount = available
		bal.UpdatedAt = now
		return
	}
	f.balanceRepo.balances[instID] = &InstitutionBalance{
		InstitutionID: instID, AvailableAmount: available, CreatedAt: now, UpdatedAt: now,
	}
}

func (f *withdrawalFixture) setAvailable(available int64) {
	f.setAvailableFor(f.inst.ID, available)
}

func requireWithdrawalErr(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", kerrors.Reason(want))
	}
	if kerrors.Reason(err) != kerrors.Reason(want) {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", kerrors.Reason(want), kerrors.Reason(err), err)
	}
}

func TestWithdrawalSubmit_FreezeFeeIdempotencyAndValidation(t *testing.T) {
	ctx := context.Background()
	f := newWithdrawalFixture(t)
	f.setAvailable(10000)
	f.settings.set(systembiz.SettingWithdrawalFee, "200")
	reqID := "req-1"
	remark := "首次提现"

	w, created, err := f.uc.Submit(ctx, &CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 5000,
		RequestID: &reqID, Remark: &remark,
	})
	if err != nil || !created {
		t.Fatalf("提交提现失败: created=%v err=%v", created, err)
	}
	if w.Status != WithdrawalStatusPending || w.Fee != 200 || w.ActualAmount != 4800 || w.Amount != 5000 {
		t.Fatalf("提现单金额字段异常: %+v", w)
	}
	if !strings.HasPrefix(w.WithdrawalNo, "WD") || len(w.WithdrawalNo) != 22 ||
		!strings.HasPrefix(w.WxTransferNo, "WX") || len(w.WxTransferNo) != 22 {
		t.Fatalf("提现单号生成异常: no=%q wx=%q", w.WithdrawalNo, w.WxTransferNo)
	}
	if w.PayoutChannel != ChannelWxTransfer || w.PayoutName != "张三" || w.PayoutOpenID == nil ||
		*w.PayoutOpenID != "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o" || w.PayoutInfo == nil ||
		!strings.Contains(*w.PayoutInfo, "wx-app-1") {
		t.Fatalf("收款快照异常: %+v", w)
	}
	if w.RequestID == nil || *w.RequestID != reqID || w.Remark == nil || *w.Remark != remark {
		t.Fatalf("request_id/remark 落库异常: %+v", w)
	}
	bal, _ := f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 5000 || bal.WithdrawingAmount != 5000 {
		t.Fatalf("提现冻结余额异常: %+v", bal)
	}
	logs, _ := f.balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 1 {
		t.Fatalf("期望 1 条冻结流水，实际 %d", len(logs))
	}
	l := logs[0]
	if l.Type != BalanceLogTypeWithdrawFreeze || l.Amount != 5000 ||
		l.AvailableBefore != 10000 || l.AvailableAfter != 5000 ||
		l.WithdrawingBefore != 0 || l.WithdrawingAfter != 5000 ||
		l.RefType == nil || *l.RefType != BalanceRefTypeWithdrawal ||
		l.RefID == nil || *l.RefID != w.ID ||
		l.IdempotencyKey != "withdraw_freeze:"+w.ID.String() {
		t.Fatalf("withdraw_freeze 流水异常: %+v", l)
	}
	entry := f.payout.rec.lastAction()
	if entry == nil || entry.Action != audit.ActionInstitutionWithdrawalCreate ||
		entry.TargetType != withdrawalAuditTarget || entry.TargetID != w.ID.String() {
		t.Fatalf("提现提交审计异常: %+v", entry)
	}
	detailJSON, _ := json.Marshal(entry.Detail)
	if strings.Contains(string(detailJSON), "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o") {
		t.Fatalf("审计详情不应包含 openid 明文: %s", detailJSON)
	}

	// request_id 幂等重放：返回已有提现单，不重复冻结/写流水/审计
	replay, created, err := f.uc.Submit(ctx, &CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 5000, RequestID: &reqID,
	})
	if err != nil || created || replay.ID != w.ID {
		t.Fatalf("幂等重放异常: created=%v err=%v replay=%+v", created, err, replay)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.inst.ID)
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	if bal.AvailableAmount != 5000 || bal.WithdrawingAmount != 5000 || len(logs) != 1 {
		t.Fatalf("幂等重放不应重复冻结: bal=%+v logs=%d", bal, len(logs))
	}

	// 余额不足拒绝，提现单与流水均不残留
	f.setAvailable(100)
	beforeCount := len(f.repo.items)
	_, _, err = f.uc.Submit(ctx, &CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 1000,
	})
	requireWithdrawalErr(t, err, ErrInstitutionBalanceInsufficient)
	if len(f.repo.items) != beforeCount {
		t.Fatalf("余额不足失败后不应残留提现单: %d -> %d", beforeCount, len(f.repo.items))
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 100 || bal.WithdrawingAmount != 5000 {
		t.Fatalf("余额不足失败后余额不应变化: %+v", bal)
	}

	// 参数与收款账户校验
	f.setAvailable(10000)
	_, _, err = f.uc.Submit(ctx, &CreateWithdrawalInput{InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 200})
	requireWithdrawalErr(t, err, ErrInvalidInstitutionWithdrawalParameter) // 金额不大于手续费 200
	_, _, err = f.uc.Submit(ctx, &CreateWithdrawalInput{InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 0})
	requireWithdrawalErr(t, err, ErrInvalidInstitutionWithdrawalParameter)

	// 未核验收款账户拒绝
	payoutPO := f.payout.payoutRepo.items[f.payoutAcct.ID]
	payoutPO.Verified = false
	_, _, err = f.uc.Submit(ctx, &CreateWithdrawalInput{InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 1000})
	requireWithdrawalErr(t, err, ErrInstitutionPayoutAccountNotVerified)
	payoutPO.Verified = true

	// 无默认收款账户拒绝
	payoutPO.IsDefault = false
	_, _, err = f.uc.Submit(ctx, &CreateWithdrawalInput{InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 1000})
	requireWithdrawalErr(t, err, ErrInstitutionPayoutAccountNotFound)
	payoutPO.IsDefault = true

	// pending 机构不可提交
	pendingInst := f.payout.instRepo.seed(&Institution{Name: "待审核提现机构", Status: StatusPending, CommissionRate: 1000})
	pendingAcct := f.payout.acctRepo.seed(&InstitutionAccount{
		InstitutionID: pendingInst.ID, LoginPhone: "13800138061", PasswordHash: "$2a$10$x", Status: AccountStatusActive,
	})
	_, _, err = f.uc.Submit(ctx, &CreateWithdrawalInput{InstitutionID: pendingInst.ID, AccountID: pendingAcct.ID, Amount: 1000})
	requireWithdrawalErr(t, err, ErrInstitutionNotActive)
}

func TestWithdrawalApproveRejectPayAndRetryStateMachine(t *testing.T) {
	ctx := context.Background()
	f := newWithdrawalFixture(t)
	f.setAvailable(20000)
	f.settings.set(systembiz.SettingWithdrawalFee, "200")
	adminID := uuid.New()

	// 场景 1：pending → approved → paying → paid
	w1, _, err := f.uc.Submit(ctx, &CreateWithdrawalInput{InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 10000})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.uc.Pay(ctx, w1.ID, adminID)
	requireWithdrawalErr(t, err, ErrInvalidInstitutionWithdrawalStatus)
	approved, err := f.uc.Approve(ctx, w1.ID, adminID)
	if err != nil || approved.Status != WithdrawalStatusApproved ||
		approved.ApprovedByAdminID == nil || *approved.ApprovedByAdminID != adminID || approved.ApprovedAt == nil {
		t.Fatalf("同意提现结果异常: %+v err=%v", approved, err)
	}
	if got := f.payout.rec.lastAction(); got == nil || got.Action != audit.ActionInstitutionWithdrawalApprove ||
		got.AdminID == nil || *got.AdminID != adminID {
		t.Fatalf("同意提现审计异常: %+v", got)
	}
	paid, err := f.uc.Pay(ctx, w1.ID, adminID)
	if err != nil || paid.Status != WithdrawalStatusPaid || paid.WxTransferID == nil ||
		*paid.WxTransferID != "T-"+w1.WxTransferNo || paid.PaidAt == nil || paid.Attempts != 1 {
		t.Fatalf("打款成功结果异常: %+v err=%v", paid, err)
	}
	if len(f.gateway.calls) != 1 || f.gateway.calls[0].WxTransferNo != w1.WxTransferNo ||
		f.gateway.calls[0].Amount != 9800 || f.gateway.calls[0].OpenID != "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o" ||
		f.gateway.calls[0].WxAppID != "wx-app-1" {
		t.Fatalf("转账网关入参异常: %+v", f.gateway.calls)
	}
	bal, _ := f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 10000 || bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 9800 {
		t.Fatalf("打款成功后余额异常: %+v", bal)
	}
	logs, _ := f.balanceRepo.ListBalanceLogs(ctx)
	lastLog := logs[len(logs)-1]
	if lastLog.Type != BalanceLogTypeWithdrawSuccess || lastLog.Amount != 10000 ||
		lastLog.WithdrawingBefore != 10000 || lastLog.WithdrawingAfter != 0 ||
		lastLog.IdempotencyKey != "withdraw_success:"+w1.ID.String() {
		t.Fatalf("withdraw_success 流水异常: %+v", lastLog)
	}
	if got := f.payout.rec.lastAction(); got == nil || got.Action != audit.ActionInstitutionWithdrawalPay {
		t.Fatalf("打款审计异常: %+v", got)
	}
	_, err = f.uc.Pay(ctx, w1.ID, adminID)
	requireWithdrawalErr(t, err, ErrInvalidInstitutionWithdrawalStatus)

	// 场景 2：驳回 pending，解冻资金
	w2, _, err := f.uc.Submit(ctx, &CreateWithdrawalInput{InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 5000})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.uc.Reject(ctx, w2.ID, adminID, "  ")
	requireWithdrawalErr(t, err, ErrInvalidInstitutionWithdrawalParameter)
	rejected, err := f.uc.Reject(ctx, w2.ID, adminID, "收款账户信息有误")
	if err != nil || rejected.Status != WithdrawalStatusRejected ||
		rejected.RejectReason == nil || *rejected.RejectReason != "收款账户信息有误" {
		t.Fatalf("驳回提现结果异常: %+v err=%v", rejected, err)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 10000 || bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 9800 {
		t.Fatalf("驳回后余额未解冻: %+v", bal)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	lastLog = logs[len(logs)-1]
	if lastLog.Type != BalanceLogTypeWithdrawUnfreeze || lastLog.Amount != 5000 ||
		lastLog.AvailableBefore != 5000 || lastLog.AvailableAfter != 10000 ||
		lastLog.WithdrawingBefore != 5000 || lastLog.WithdrawingAfter != 0 ||
		lastLog.IdempotencyKey != "withdraw_unfreeze:"+w2.ID.String() {
		t.Fatalf("驳回解冻流水异常: %+v", lastLog)
	}
	if got := f.payout.rec.lastAction(); got == nil || got.Action != audit.ActionInstitutionWithdrawalReject {
		t.Fatalf("驳回审计异常: %+v", got)
	}
	_, err = f.uc.Reject(ctx, w2.ID, adminID, "重复驳回")
	requireWithdrawalErr(t, err, ErrInvalidInstitutionWithdrawalStatus)
	_, err = f.uc.Approve(ctx, w2.ID, adminID)
	requireWithdrawalErr(t, err, ErrInvalidInstitutionWithdrawalStatus)

	// 场景 3：打款失败解冻 -> 重试复用同一 wx_transfer_no 成功
	w3, _, err := f.uc.Submit(ctx, &CreateWithdrawalInput{InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 6000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.uc.Approve(ctx, w3.ID, adminID); err != nil {
		t.Fatal(err)
	}
	f.gateway.failFirst = len(f.gateway.calls) + 1
	failed, err := f.uc.Pay(ctx, w3.ID, adminID)
	if err != nil || failed.Status != WithdrawalStatusFailed || failed.Attempts != 1 ||
		failed.FailReason == nil || *failed.FailReason == "" || failed.LastError == nil || failed.FailedAt == nil {
		t.Fatalf("打款失败结果异常: %+v err=%v", failed, err)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 10000 || bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 9800 {
		t.Fatalf("打款失败后余额未解冻: %+v", bal)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	lastLog = logs[len(logs)-1]
	if lastLog.Type != BalanceLogTypeWithdrawUnfreeze || lastLog.Amount != 6000 ||
		lastLog.IdempotencyKey != "withdraw_unfreeze:"+w3.ID.String()+":fail:1" {
		t.Fatalf("打款失败解冻流水异常: %+v", lastLog)
	}
	_, err = f.uc.Pay(ctx, w3.ID, adminID)
	requireWithdrawalErr(t, err, ErrInvalidInstitutionWithdrawalStatus)

	retried, err := f.uc.Retry(ctx, w3.ID, adminID)
	if err != nil || retried.Status != WithdrawalStatusPaid || retried.Attempts != 2 ||
		retried.WxTransferID == nil || *retried.WxTransferID != "T-"+w3.WxTransferNo ||
		retried.FailReason != nil || retried.LastError != nil {
		t.Fatalf("重试打款成功结果异常: %+v err=%v", retried, err)
	}
	if len(f.gateway.calls) != 3 {
		t.Fatalf("重试应再次调用转账网关，实际调用 %d 次", len(f.gateway.calls))
	}
	if f.gateway.calls[1].WxTransferNo != w3.WxTransferNo || f.gateway.calls[2].WxTransferNo != w3.WxTransferNo {
		t.Fatalf("失败重试必须复用同一 wx_transfer_no: %q vs %q", f.gateway.calls[1].WxTransferNo, f.gateway.calls[2].WxTransferNo)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.inst.ID)
	// 初始 20000 - w1 10000 - w3 6000 = 4000；累计到账 9800 + (6000-200) = 15600
	if bal.AvailableAmount != 4000 || bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 15600 {
		t.Fatalf("重试成功后余额异常: %+v", bal)
	}
	logs, _ = f.balanceRepo.ListBalanceLogs(ctx)
	// 最后一条为 withdraw_success；其前一条为重试重新冻结
	successLog := logs[len(logs)-1]
	if successLog.Type != BalanceLogTypeWithdrawSuccess || successLog.Amount != 6000 ||
		successLog.IdempotencyKey != "withdraw_success:"+w3.ID.String() {
		t.Fatalf("重试成功流水异常: %+v", successLog)
	}
	refreezeLog := logs[len(logs)-2]
	if refreezeLog.Type != BalanceLogTypeWithdrawFreeze || refreezeLog.Amount != 6000 ||
		refreezeLog.IdempotencyKey != "withdraw_freeze:"+w3.ID.String()+":retry:2" {
		t.Fatalf("重试重新冻结流水异常: %+v", refreezeLog)
	}
	if got := f.payout.rec.lastAction(); got == nil || got.Action != audit.ActionInstitutionWithdrawalRetry {
		t.Fatalf("重试审计异常: %+v", got)
	}

	// 场景 4：失败后余额不足以重新冻结时拒绝重试且状态保持 failed
	w4, _, err := f.uc.Submit(ctx, &CreateWithdrawalInput{InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 3000})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.uc.Approve(ctx, w4.ID, adminID); err != nil {
		t.Fatal(err)
	}
	f.gateway.failFirst = len(f.gateway.calls) + 1
	if _, err := f.uc.Pay(ctx, w4.ID, adminID); err != nil {
		t.Fatalf("w4 打款失败流程异常: %v", err)
	}
	// 可用余额 4000 -> 冻结 3000 后失败解冻回 4000；清空可用余额模拟资金被占用
	f.setAvailable(0)
	_, err = f.uc.Retry(ctx, w4.ID, adminID)
	requireWithdrawalErr(t, err, ErrInstitutionBalanceInsufficient)
	stillFailed, _ := f.repo.FindByID(ctx, w4.ID)
	if stillFailed.Status != WithdrawalStatusFailed || stillFailed.Attempts != 1 {
		t.Fatalf("重试余额不足应保持 failed 且 attempts 不变: %+v", stillFailed)
	}
}

func TestWithdrawalBankChannelAndScopedRead(t *testing.T) {
	ctx := context.Background()
	f := newWithdrawalFixture(t)
	f.setAvailable(5000)
	f.settings.set(systembiz.SettingWithdrawalFee, "100")
	adminID := uuid.New()

	// 切换默认账户为对公账户
	f.payoutAcct.IsDefault = false
	if item, ok := f.payout.payoutRepo.items[f.payoutAcct.ID]; ok {
		item.IsDefault = false
	}
	f.payout.payoutRepo.seed(&InstitutionPayoutAccount{
		InstitutionID: f.inst.ID,
		Channel:       ChannelBankTransfer,
		PayeeName:     "李四",
		BankName:      strPtr("招商银行"),
		BankAccount:   strPtr("6222021234567890123"),
		BankHolder:    strPtr("李四"),
		Verified:      true,
		IsDefault:     true,
		Status:        PayoutStatusActive,
	})
	w, _, err := f.uc.Submit(ctx, &CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 2000,
	})
	if err != nil {
		t.Fatalf("对公提现提交失败: %v", err)
	}
	if w.PayoutChannel != ChannelBankTransfer || w.PayoutOpenID != nil || w.PayoutInfo == nil ||
		!strings.Contains(*w.PayoutInfo, "6222021234567890123") || w.ActualAmount != 1900 {
		t.Fatalf("对公提现快照异常: %+v", w)
	}
	if _, err := f.uc.Approve(ctx, w.ID, adminID); err != nil {
		t.Fatal(err)
	}
	paid, err := f.uc.Pay(ctx, w.ID, adminID)
	if err != nil || paid.Status != WithdrawalStatusPaid || paid.WxTransferID != nil {
		t.Fatalf("对公打款结果异常: %+v err=%v", paid, err)
	}
	if len(f.gateway.calls) != 0 {
		t.Fatalf("对公渠道不应调用微信转账网关，实际 %d 次", len(f.gateway.calls))
	}
	bal, _ := f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 3000 || bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 1900 {
		t.Fatalf("对公打款后余额异常: %+v", bal)
	}
	// 机构端读取隔离：本机构可读、跨机构 NotFound、pending 可读、停用拒绝
	otherInst, otherAcct := f.payout.activeInstitution("其他提现机构", "13800138062")
	otherPayout := f.payout.payoutRepo.seed(&InstitutionPayoutAccount{
		InstitutionID: otherInst.ID, Channel: ChannelWxTransfer, WxAppID: strPtr("wx-2"),
		WxOpenID: strPtr("oOtherOpenID12345678"), PayeeName: "王五", Verified: true, IsDefault: true, Status: PayoutStatusActive,
	})
	_ = otherPayout
	f.setAvailableFor(otherInst.ID, 5000)
	otherW, _, err := f.uc.Submit(ctx, &CreateWithdrawalInput{
		InstitutionID: otherInst.ID, AccountID: otherAcct.ID, Amount: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := f.uc.ListForInstitution(ctx, f.acct.ID, f.inst.ID, biz.ListLimit(10))
	if err != nil || len(mine) != 1 || mine[0].InstitutionID != f.inst.ID {
		t.Fatalf("机构端列表应只返回本机构提现单: %+v err=%v", mine, err)
	}
	if _, err := f.uc.GetForInstitution(ctx, f.acct.ID, f.inst.ID, otherW.ID); err == nil {
		t.Fatal("跨机构提现单详情应返回 NotFound")
	} else {
		requireWithdrawalErr(t, err, ErrInstitutionWithdrawalNotFound)
	}
	if got, err := f.uc.GetForInstitution(ctx, f.acct.ID, f.inst.ID, w.ID); err != nil || got.ID != w.ID {
		t.Fatalf("本机构提现单详情异常: %+v err=%v", got, err)
	}
	all, err := f.uc.ListWithdrawals(ctx, biz.ListLimit(10))
	if err != nil || len(all) != 2 {
		t.Fatalf("后台列表应返回全部提现单: %+v err=%v", all, err)
	}
	// 停用机构拒绝读
	disabledInst, disabledAcct := f.payout.activeInstitution("停用提现机构", "13800138063")
	f.payout.instRepo.items[disabledInst.ID].Status = StatusDisabled
	_, err = f.uc.ListForInstitution(ctx, disabledAcct.ID, disabledInst.ID)
	requireWithdrawalErr(t, err, ErrInstitutionDisabled)
}

func TestTransferPayeeNameByAmount(t *testing.T) {
	cases := []struct {
		name    string
		amount  int64
		payee   string
		want    string
		wantErr bool
	}{
		{"0.3元以下不传姓名", 29, "张三", "", false},
		{"0.3元边界允许传姓名", 30, "张三", "张三", false},
		{"常规区间传姓名", 900, " 张三 ", "张三", false},
		{"2000元边界必须传姓名", 200000, "张三", "张三", false},
		{"满2000元缺少姓名报错", 200000, "  ", "", true},
		{"2000元以上传姓名", 500000, "李四", "李四", false},
	}
	for _, tc := range cases {
		got, err := transferPayeeName(tc.amount, tc.payee)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("%s: 期望报错，实际 got=%q", tc.name, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("%s: 期望 %q，实际 %q err=%v", tc.name, tc.want, got, err)
		}
	}
}
