package data

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

type withdrawalDataFixture struct {
	d           *Data
	uc          *institutionbiz.InstitutionWithdrawalUsecase
	repo        institutionbiz.InstitutionWithdrawalRepo
	balanceRepo institutionbiz.BalanceRepo
	balanceUC   *institutionbiz.BalanceUsecase
	inst        *institutionbiz.Institution
	acct        *institutionbiz.InstitutionAccount
	payoutRepo  institutionbiz.InstitutionPayoutAccountRepo
}

func newWithdrawalDataFixture(t *testing.T, openID string) *withdrawalDataFixture {
	t.Helper()
	d := newTestData(t)
	ctx := context.Background()
	inst := newActiveTestInstitution(t, d, "提现数据机构", 1000)
	instRepo := NewInstitutionRepo(d)
	accountRepo := NewInstitutionAccountRepo(d)
	instUC := institutionbiz.NewInstitutionAccountUsecase(accountRepo, instRepo, nil)
	acct, err := accountRepo.CreateAccount(ctx, &institutionbiz.InstitutionAccount{
		InstitutionID: inst.ID,
		LoginPhone:    "13800138070",
		PasswordHash:  "$2a$10$abcdefghijklmnopqrstuv",
		DisplayName:   strPtr("提现操作员"),
		Status:        institutionbiz.AccountStatusActive,
	})
	if err != nil {
		t.Fatalf("创建机构账号失败: %v", err)
	}
	payoutRepo := NewInstitutionPayoutAccountRepo(d)
	appID := "wx-app-data"
	if _, err := payoutRepo.Create(ctx, &institutionbiz.InstitutionPayoutAccount{
		InstitutionID: inst.ID,
		Channel:       institutionbiz.ChannelWxTransfer,
		WxAppID:       &appID,
		WxOpenID:      &openID,
		PayeeName:     "张三",
		Verified:      true,
		IsDefault:     true,
	}); err != nil {
		t.Fatalf("创建默认收款账户失败: %v", err)
	}
	payoutUC := institutionbiz.NewInstitutionPayoutAccountUsecase(payoutRepo, instUC, nil)
	balanceRepo := NewBalanceRepo(d)
	balanceUC := institutionbiz.NewBalanceUsecase(balanceRepo, nil)
	adminID := uuid.New()
	remark := "测试初始化余额"
	if _, _, _, err := balanceUC.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
		InstitutionID: inst.ID, Type: institutionbiz.BalanceLogTypeAdjust,
		AvailableDelta: 100000, OperatorAdminID: &adminID, Remark: &remark,
		IdempotencyKey: "seed-balance:" + inst.ID.String(),
	}); err != nil {
		t.Fatalf("初始化余额失败: %v", err)
	}
	settingsRepo := NewSettingRepo(d)
	if _, err := settingsRepo.SaveSetting(ctx, systembiz.SettingWithdrawalFee, "200", time.Now().UTC()); err != nil {
		t.Fatalf("设置提现手续费失败: %v", err)
	}
	repo := NewInstitutionWithdrawalRepo(d)
	uc := institutionbiz.NewInstitutionWithdrawalUsecase(
		repo, instUC, payoutUC, balanceUC, NewTransferGateway(wechatpay.NewMockGateway(&wechatpay.Config{Mock: true})), settingsRepo, nil,
	)
	return &withdrawalDataFixture{
		d: d, uc: uc, repo: repo, balanceRepo: balanceRepo, balanceUC: balanceUC,
		inst: inst, acct: acct, payoutRepo: payoutRepo,
	}
}

func findWithdrawalLog(t *testing.T, repo institutionbiz.BalanceRepo, key string) *institutionbiz.InstitutionBalanceLog {
	t.Helper()
	all, err := repo.ListBalanceLogs(context.Background(), biz.ListLimit(1000))
	if err != nil {
		t.Fatalf("查询余额流水失败: %v", err)
	}
	for _, l := range all {
		if l.IdempotencyKey == key {
			return l
		}
	}
	return nil
}

func TestWithdrawalRepo_SubmitFreezeIdempotentAndRollback(t *testing.T) {
	f := newWithdrawalDataFixture(t, "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o")
	ctx := context.Background()
	reqID := "db-req-1"
	remark := "数据层提现"

	w, created, err := f.uc.Submit(ctx, &institutionbiz.CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 5000,
		RequestID: &reqID, Remark: &remark,
	})
	if err != nil || !created {
		t.Fatalf("提交提现失败: created=%v err=%v", created, err)
	}
	if w.Status != institutionbiz.WithdrawalStatusPending || w.Fee != 200 || w.ActualAmount != 4800 {
		t.Fatalf("提现单字段异常: %+v", w)
	}
	if !strings.HasPrefix(w.WithdrawalNo, "WD") || !strings.HasPrefix(w.WxTransferNo, "WX") {
		t.Fatalf("单号前缀异常: %+v", w)
	}
	if w.PayoutOpenID == nil || *w.PayoutOpenID != "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o" || w.PayoutInfo == nil ||
		!strings.Contains(*w.PayoutInfo, "wx-app-data") {
		t.Fatalf("收款快照异常: %+v", w)
	}
	bal, err := f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if err != nil || bal.AvailableAmount != 95000 || bal.WithdrawingAmount != 5000 {
		t.Fatalf("冻结后余额异常: %+v err=%v", bal, err)
	}
	freezeLog := findWithdrawalLog(t, f.balanceRepo, "withdraw_freeze:"+w.ID.String())
	if freezeLog == nil || freezeLog.Type != institutionbiz.BalanceLogTypeWithdrawFreeze ||
		freezeLog.Amount != 5000 || freezeLog.AvailableBefore != 100000 || freezeLog.AvailableAfter != 95000 ||
		freezeLog.WithdrawingBefore != 0 || freezeLog.WithdrawingAfter != 5000 ||
		freezeLog.RefID == nil || *freezeLog.RefID != w.ID {
		t.Fatalf("withdraw_freeze 流水异常: %+v", freezeLog)
	}

	// request_id 幂等重放
	all, _ := f.balanceRepo.ListBalanceLogs(ctx, biz.ListLimit(1000))
	replay, created, err := f.uc.Submit(ctx, &institutionbiz.CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 5000, RequestID: &reqID,
	})
	if err != nil || created || replay.ID != w.ID {
		t.Fatalf("幂等重放异常: created=%v err=%v replay=%+v", created, err, replay)
	}
	list, _ := f.repo.ListWithdrawals(ctx, biz.ListLimit(10))
	if len(list) != 1 {
		t.Fatalf("幂等重放不应新增提现单: %d", len(list))
	}
	afterLogs, _ := f.balanceRepo.ListBalanceLogs(ctx, biz.ListLimit(1000))
	if len(afterLogs) != len(all) {
		t.Fatalf("幂等重放不应新增流水: %d -> %d", len(all), len(afterLogs))
	}

	// 余额不足：同事务回滚，提现单/流水/余额均不残留
	_, _, err = f.uc.Submit(ctx, &institutionbiz.CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 200000,
	})
	requireCommissionDataReason(t, err, institutionbiz.ErrInstitutionBalanceInsufficient)
	list, _ = f.repo.ListWithdrawals(ctx, biz.ListLimit(10))
	if len(list) != 1 {
		t.Fatalf("余额不足失败后不应残留提现单: %d", len(list))
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 95000 || bal.WithdrawingAmount != 5000 {
		t.Fatalf("余额不足失败后余额不应变化: %+v", bal)
	}
	afterLogs, _ = f.balanceRepo.ListBalanceLogs(ctx, biz.ListLimit(1000))
	if len(afterLogs) != len(all) {
		t.Fatalf("余额不足失败后不应新增流水: %d -> %d", len(all), len(afterLogs))
	}
}

func TestWithdrawalRepo_PayFailRetryRejectAndAlwaysFail(t *testing.T) {
	f := newWithdrawalDataFixture(t, "fail_once_openid_123456")
	ctx := context.Background()
	adminID := uuid.New()

	// 1. 提交 -> 同意 -> 首次打款失败 -> 重试复用同一 wx_transfer_no 成功
	w1, _, err := f.uc.Submit(ctx, &institutionbiz.CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 10000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.uc.Approve(ctx, w1.ID, adminID); err != nil {
		t.Fatalf("同意提现失败: %v", err)
	}
	failed, err := f.uc.Pay(ctx, w1.ID, adminID)
	if err != nil || failed.Status != institutionbiz.WithdrawalStatusFailed || failed.Attempts != 1 ||
		failed.FailReason == nil || failed.FailedAt == nil || failed.LastError == nil {
		t.Fatalf("首次打款失败结果异常: %+v err=%v", failed, err)
	}
	bal, _ := f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 100000 || bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 0 {
		t.Fatalf("失败后余额应解冻: %+v", bal)
	}
	if l := findWithdrawalLog(t, f.balanceRepo, "withdraw_unfreeze:"+w1.ID.String()+":fail:1"); l == nil ||
		l.Type != institutionbiz.BalanceLogTypeWithdrawUnfreeze || l.Amount != 10000 {
		t.Fatalf("失败解冻流水异常: %+v", l)
	}
	originalWxNo := failed.WxTransferNo
	paid, err := f.uc.Retry(ctx, w1.ID, adminID)
	if err != nil || paid.Status != institutionbiz.WithdrawalStatusPaid || paid.Attempts != 2 ||
		paid.WxTransferNo != originalWxNo || paid.WxTransferID == nil ||
		*paid.WxTransferID != wechatpay.MockTransferBillNo(originalWxNo) ||
		paid.FailReason != nil || paid.LastError != nil || paid.PaidAt == nil {
		t.Fatalf("重试成功结果异常: %+v err=%v", paid, err)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 90000 || bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 9800 {
		t.Fatalf("重试成功后余额异常: %+v", bal)
	}
	if l := findWithdrawalLog(t, f.balanceRepo, "withdraw_freeze:"+w1.ID.String()+":retry:2"); l == nil ||
		l.Type != institutionbiz.BalanceLogTypeWithdrawFreeze || l.Amount != 10000 ||
		l.AvailableBefore != 100000 || l.AvailableAfter != 90000 ||
		l.WithdrawingBefore != 0 || l.WithdrawingAfter != 10000 {
		t.Fatalf("重试重新冻结流水异常: %+v", l)
	}
	if l := findWithdrawalLog(t, f.balanceRepo, "withdraw_success:"+w1.ID.String()); l == nil ||
		l.Type != institutionbiz.BalanceLogTypeWithdrawSuccess || l.Amount != 10000 ||
		l.WithdrawingBefore != 10000 || l.WithdrawingAfter != 0 {
		t.Fatalf("withdraw_success 流水异常: %+v", l)
	}

	// 2. 驳回 pending：解冻并写 withdraw_unfreeze 流水
	w2, _, err := f.uc.Submit(ctx, &institutionbiz.CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 3000,
	})
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := f.uc.Reject(ctx, w2.ID, adminID, "资料不符")
	if err != nil || rejected.Status != institutionbiz.WithdrawalStatusRejected ||
		rejected.RejectReason == nil || *rejected.RejectReason != "资料不符" {
		t.Fatalf("驳回结果异常: %+v err=%v", rejected, err)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 90000 || bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 9800 {
		t.Fatalf("驳回后余额异常: %+v", bal)
	}
	if l := findWithdrawalLog(t, f.balanceRepo, "withdraw_unfreeze:"+w2.ID.String()); l == nil ||
		l.Amount != 3000 || l.AvailableBefore != 87000 || l.AvailableAfter != 90000 {
		t.Fatalf("驳回解冻流水异常: %+v", l)
	}

	// 3. 切换默认收款账户为始终失败 openid：打款与重试均失败且每次失败解冻
	appID := "wx-app-data"
	failOpenID := "fail_always_openid_123456"
	if _, err := f.payoutRepo.Create(ctx, &institutionbiz.InstitutionPayoutAccount{
		InstitutionID: f.inst.ID, Channel: institutionbiz.ChannelWxTransfer,
		WxAppID: &appID, WxOpenID: &failOpenID, PayeeName: "张三",
		Verified: true, IsDefault: true,
	}); err != nil {
		t.Fatalf("创建始终失败收款账户失败: %v", err)
	}
	w3, _, err := f.uc.Submit(ctx, &institutionbiz.CreateWithdrawalInput{
		InstitutionID: f.inst.ID, AccountID: f.acct.ID, Amount: 4000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.uc.Approve(ctx, w3.ID, adminID); err != nil {
		t.Fatal(err)
	}
	f3, err := f.uc.Pay(ctx, w3.ID, adminID)
	if err != nil || f3.Status != institutionbiz.WithdrawalStatusFailed || f3.Attempts != 1 {
		t.Fatalf("始终失败首次打款异常: %+v err=%v", f3, err)
	}
	r3, err := f.uc.Retry(ctx, w3.ID, adminID)
	if err != nil || r3.Status != institutionbiz.WithdrawalStatusFailed || r3.Attempts != 2 {
		t.Fatalf("始终失败重试异常: %+v err=%v", r3, err)
	}
	bal, _ = f.balanceRepo.FindBalance(ctx, f.inst.ID)
	if bal.AvailableAmount != 90000 || bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 9800 {
		t.Fatalf("始终失败后余额异常: %+v", bal)
	}
	if l := findWithdrawalLog(t, f.balanceRepo, "withdraw_unfreeze:"+w3.ID.String()+":fail:2"); l == nil ||
		l.Amount != 4000 || l.AvailableBefore != 86000 || l.AvailableAfter != 90000 {
		t.Fatalf("第二次失败解冻流水异常: %+v", l)
	}
	// 已支付佣金/提现单状态限制
	if _, err := f.uc.Pay(ctx, w1.ID, adminID); err == nil {
		t.Fatal("已支付提现单不可再次打款")
	} else {
		requireCommissionDataReason(t, err, institutionbiz.ErrInvalidInstitutionWithdrawalStatus)
	}
}

func TestWithdrawalSchema_ColumnsIndexesChecksAndUnique(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	tables := map[string]bool{}
	rows, err := d.db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type='table'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables[name] = true
	}
	rows.Close()
	if !tables["institution_withdrawals"] {
		t.Fatalf("缺少 institution_withdrawals 表: %v", tables)
	}

	cols := tableColumns(t, d, "institution_withdrawals")
	for _, c := range []string{
		"id", "withdrawal_no", "institution_id", "account_id", "request_id", "amount", "fee", "actual_amount",
		"payout_channel", "payout_openid", "payout_name", "payout_info", "status", "wx_transfer_no",
		"wx_transfer_id", "attempts", "last_error", "approved_by_admin_id", "approved_at", "paid_at",
		"failed_at", "reject_reason", "fail_reason", "remark", "created_at", "updated_at",
	} {
		if !cols[c] {
			t.Fatalf("institution_withdrawals 缺少列 %s: %v", c, cols)
		}
	}
	sql := tableSQL(t, d, "institution_withdrawals")
	upper := strings.ToUpper(sql)
	for _, want := range []string{
		"CHECK", "AMOUNT > 0", "FEE >= 0", "ACTUAL_AMOUNT >= 0", "ACTUAL_AMOUNT = AMOUNT - FEE",
		"ATTEMPTS >= 0", "WX_TRANSFER", "BANK_TRANSFER", "PAYING", "REJECTED",
		"PAYOUT_OPENID", "PAYOUT_INFO",
	} {
		if !strings.Contains(upper, want) {
			t.Fatalf("institution_withdrawals CHECK 约束缺少 %q: %s", want, sql)
		}
	}
	indexes := tableIndexes(t, d, "institution_withdrawals")
	for _, name := range []string{
		"uq_institution_withdrawals_withdrawal_no",
		"uq_institution_withdrawals_wx_transfer_no",
		"uq_institution_withdrawals_wx_transfer_id",
		"uq_institution_withdrawals_request",
		"idx_institution_withdrawals_institution_status",
		"idx_institution_withdrawals_status_created",
	} {
		if _, ok := indexes[name]; !ok {
			t.Fatalf("缺少索引 %s: %v", name, indexes)
		}
	}
	if !strings.Contains(strings.ToUpper(indexes["uq_institution_withdrawals_request"]), "UNIQUE") ||
		!strings.Contains(strings.ToLower(indexes["uq_institution_withdrawals_request"]), "where request_id is not null") {
		t.Fatalf("request_id 部分唯一索引定义异常: %s", indexes["uq_institution_withdrawals_request"])
	}
	if !strings.Contains(strings.ToUpper(indexes["uq_institution_withdrawals_wx_transfer_id"]), "UNIQUE") ||
		!strings.Contains(strings.ToLower(indexes["uq_institution_withdrawals_wx_transfer_id"]), "where wx_transfer_id is not null") {
		t.Fatalf("wx_transfer_id 部分唯一索引定义异常: %s", indexes["uq_institution_withdrawals_wx_transfer_id"])
	}

	insertSQL := `INSERT INTO institution_withdrawals
		(id, withdrawal_no, institution_id, account_id, request_id, amount, fee, actual_amount,
		 payout_channel, payout_openid, payout_name, payout_info, status, wx_transfer_no, wx_transfer_id,
		 attempts, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`
	instID := uuid.New().String()
	acctID := uuid.New().String()
	validArgs := func() []any {
		return []any{
			uuid.New().String(), "WD" + uuid.NewString()[:8], instID, acctID, nil,
			1000, 100, 900, "wx_transfer", "openid-1", "张三", `{"wx_app_id":"wx"}`,
			"pending", "WX" + uuid.NewString()[:8], nil, 0,
		}
	}
	insert := func(args []any) error {
		_, err := d.db.ExecContext(ctx, insertSQL, args...)
		return err
	}
	if err := insert(validArgs()); err != nil {
		t.Fatalf("插入合法提现单失败: %v", err)
	}
	expectFail := func(desc string, mutate func(args []any)) {
		t.Helper()
		args := validArgs()
		mutate(args)
		if err := insert(args); err == nil {
			t.Fatalf("%s：期望数据库约束拒绝", desc)
		}
	}
	// 唯一约束
	argsDupNo := validArgs()
	argsDupNo[1] = "WD-duplicate-1"
	if err := insert(argsDupNo); err != nil {
		t.Fatal(err)
	}
	expectFail("withdrawal_no 唯一", func(a []any) { a[1] = "WD-duplicate-1" })
	argsWxDup := validArgs()
	argsWxDup[13] = "WX-duplicate-1"
	if err := insert(argsWxDup); err != nil {
		t.Fatal(err)
	}
	expectFail("wx_transfer_no 唯一", func(a []any) { a[13] = "WX-duplicate-1" })
	argsTidDup := validArgs()
	argsTidDup[14] = "WXID-duplicate-1"
	if err := insert(argsTidDup); err != nil {
		t.Fatal(err)
	}
	expectFail("wx_transfer_id 唯一", func(a []any) { a[14] = "WXID-duplicate-1" })
	argsReqDup := validArgs()
	argsReqDup[4] = "req-dup"
	if err := insert(argsReqDup); err != nil {
		t.Fatal(err)
	}
	expectFail("同机构 request_id 部分唯一", func(a []any) { a[4] = "req-dup" })
	// 不同机构相同 request_id 允许
	otherArgs := validArgs()
	otherArgs[2] = uuid.New().String()
	otherArgs[4] = "req-dup"
	if err := insert(otherArgs); err != nil {
		t.Fatalf("不同机构相同 request_id 应允许: %v", err)
	}
	// CHECK 约束
	expectFail("amount 必须 > 0", func(a []any) { a[5] = 0; a[7] = -100 - 0 })
	expectFail("fee 必须 >= 0", func(a []any) { a[6] = -1; a[7] = 1001 })
	expectFail("actual_amount 必须 >= 0", func(a []any) { a[5] = 50; a[6] = 100; a[7] = -50 })
	expectFail("actual_amount 必须等于 amount-fee", func(a []any) { a[7] = 800 })
	expectFail("payout_channel 枚举", func(a []any) { a[8] = "alipay" })
	expectFail("status 枚举", func(a []any) { a[12] = "bogus" })
	expectFail("wx_transfer 必须有 payout_openid", func(a []any) { a[9] = "" })
	expectFail("payout_name 不能为空", func(a []any) { a[10] = "" })
	expectFail("bank_transfer 必须有 payout_info", func(a []any) {
		a[8] = "bank_transfer"
		a[9] = nil
		a[11] = nil
	})
	expectFail("attempts 必须 >= 0", func(a []any) { a[15] = -1 })
	// 合法 bank_transfer 插入
	bankArgs := validArgs()
	bankArgs[8] = "bank_transfer"
	bankArgs[9] = nil
	bankArgs[11] = `{"bank_name":"招商银行"}`
	if err := insert(bankArgs); err != nil {
		t.Fatalf("插入合法对公提现单失败: %v", err)
	}
	// 多个 wx_transfer_id 为 NULL 允许（部分唯一）
	nullTid1 := validArgs()
	nullTid2 := validArgs()
	if err := insert(nullTid1); err != nil {
		t.Fatalf("wx_transfer_id 为 NULL 第一条插入失败: %v", err)
	}
	if err := insert(nullTid2); err != nil {
		t.Fatalf("wx_transfer_id 为 NULL 多条应允许: %v", err)
	}
}
