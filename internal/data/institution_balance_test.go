package data

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
)

func TestBalanceRepo_AtomicChangeIdempotencyAndOverdraft(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewBalanceRepo(d)
	uc := institutionbiz.NewBalanceUsecase(repo, nil)
	instID := uuid.New()
	refID := uuid.New()
	adminID := uuid.New()
	remark := "调账测试"

	// 1. 首次动账自动初始化余额行并写 commission 流水
	logEntry, bal, created, err := uc.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
		InstitutionID: instID, Type: institutionbiz.BalanceLogTypeCommission,
		Amount: 10000, RefID: &refID, IdempotencyKey: "commission:" + refID.String(),
	})
	if err != nil || !created {
		t.Fatalf("佣金入账失败: created=%v err=%v", created, err)
	}
	if bal.PendingAmount != 10000 || bal.AvailableAmount != 0 || bal.WithdrawingAmount != 0 ||
		bal.TotalEarned != 0 || bal.TotalWithdrawn != 0 {
		t.Fatalf("首次入账余额异常: %+v", bal)
	}
	if logEntry.Type != institutionbiz.BalanceLogTypeCommission || logEntry.Amount != 10000 ||
		logEntry.PendingBefore != 0 || logEntry.PendingAfter != 10000 ||
		logEntry.AvailableBefore != 0 || logEntry.AvailableAfter != 0 ||
		logEntry.WithdrawingBefore != 0 || logEntry.WithdrawingAfter != 0 ||
		logEntry.RefType == nil || *logEntry.RefType != institutionbiz.BalanceRefTypeCommission ||
		logEntry.RefID == nil || *logEntry.RefID != refID ||
		logEntry.IdempotencyKey != "commission:"+refID.String() ||
		logEntry.CreatedAt.IsZero() {
		t.Fatalf("commission 流水异常: %+v", logEntry)
	}

	// 2. 幂等键重放：返回已有流水且不重复入账
	replayLog, replayBal, created, err := uc.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
		InstitutionID: instID, Type: institutionbiz.BalanceLogTypeCommission,
		Amount: 10000, RefID: &refID, IdempotencyKey: "commission:" + refID.String(),
	})
	if err != nil || created {
		t.Fatalf("幂等重放异常: created=%v err=%v", created, err)
	}
	if replayLog.ID != logEntry.ID || replayBal.PendingAmount != 10000 {
		t.Fatalf("幂等重放结果异常: log=%+v bal=%+v", replayLog, replayBal)
	}

	// 3. 条件 UPDATE 防透支：可提现为 0 时冻结失败，且不写流水
	_, _, created, err = uc.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
		InstitutionID: instID, Type: institutionbiz.BalanceLogTypeWithdrawFreeze,
		Amount: 1, RefID: &refID, IdempotencyKey: "withdraw_freeze:over",
	})
	if created {
		t.Fatal("可提现余额不足时冻结不应成功")
	}
	requireCommissionDataReason(t, err, institutionbiz.ErrInstitutionBalanceInsufficient)

	// 4. 调账补充可提现余额后冻结、成功、解冻
	if _, _, _, err := uc.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
		InstitutionID: instID, Type: institutionbiz.BalanceLogTypeAdjust,
		AvailableDelta: 5000, OperatorAdminID: &adminID, Remark: &remark,
		IdempotencyKey: "adjust:seed",
	}); err != nil {
		t.Fatalf("调账失败: %v", err)
	}
	freezeLog, bal, _, err := uc.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
		InstitutionID: instID, Type: institutionbiz.BalanceLogTypeWithdrawFreeze,
		Amount: 2000, RefID: &refID, IdempotencyKey: "withdraw_freeze:w1",
	})
	if err != nil {
		t.Fatalf("提现冻结失败: %v", err)
	}
	if freezeLog.AvailableBefore != 5000 || freezeLog.AvailableAfter != 3000 ||
		freezeLog.WithdrawingBefore != 0 || freezeLog.WithdrawingAfter != 2000 ||
		bal.AvailableAmount != 3000 || bal.WithdrawingAmount != 2000 {
		t.Fatalf("提现冻结结果异常: log=%+v bal=%+v", freezeLog, bal)
	}
	successLog, bal, _, err := uc.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
		InstitutionID: instID, Type: institutionbiz.BalanceLogTypeWithdrawSuccess,
		Amount: 2000, ActualAmount: 1900, RefID: &refID, IdempotencyKey: "withdraw_success:w1",
	})
	if err != nil {
		t.Fatalf("提现成功失败: %v", err)
	}
	if successLog.WithdrawingBefore != 2000 || successLog.WithdrawingAfter != 0 ||
		bal.WithdrawingAmount != 0 || bal.TotalWithdrawn != 1900 {
		t.Fatalf("提现成功结果异常: log=%+v bal=%+v", successLog, bal)
	}

	// 5. 佣金冲正允许可提现余额为负（已结算后退款场景）
	reverseRef := uuid.New()
	revLog, bal, _, err := uc.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
		InstitutionID: instID, Type: institutionbiz.BalanceLogTypeCommissionReverse,
		Amount: 5000, RefID: &reverseRef, IdempotencyKey: "commission_reverse:" + reverseRef.String(),
	})
	if err != nil {
		t.Fatalf("佣金冲正失败: %v", err)
	}
	if revLog.AvailableBefore != 3000 || revLog.AvailableAfter != -2000 || bal.AvailableAmount != -2000 {
		t.Fatalf("佣金冲正应允许 available 为负: log=%+v bal=%+v", revLog, bal)
	}

	logs, err := repo.ListBalanceLogs(ctx, biz.ListOrderBy(ordering.OrderBy{}))
	if err != nil {
		t.Fatalf("查询流水失败: %v", err)
	}
	if len(logs) != 5 {
		t.Fatalf("期望 5 条流水，实际 %d", len(logs))
	}
}

func TestBalanceRepo_ListFilterAndExternalTransaction(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewBalanceRepo(d)
	uc := institutionbiz.NewBalanceUsecase(repo, nil)
	instA := uuid.New()
	instB := uuid.New()
	ref := uuid.New()
	for _, id := range []uuid.UUID{instA, instB} {
		if _, _, _, err := uc.ApplyBalanceChange(ctx, &institutionbiz.BalanceRequest{
			InstitutionID: id, Type: institutionbiz.BalanceLogTypeCommission,
			Amount: 1000, RefID: &ref, IdempotencyKey: "commission:" + id.String(),
		}); err != nil {
			t.Fatalf("入账失败: %v", err)
		}
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("type", filtering.TypeString),
	)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := filtering.ParseFilterString(`institution_id = "`+instA.String()+`" AND type = "commission"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	logs, err := repo.ListBalanceLogs(ctx, biz.ListFilter(filter), biz.ListLimit(10))
	if err != nil {
		t.Fatalf("筛选流水失败: %v", err)
	}
	if len(logs) != 1 || logs[0].InstitutionID != instA {
		t.Fatalf("筛选流水结果异常: %+v", logs)
	}
	bals, err := repo.ListBalances(ctx, biz.ListLimit(10))
	if err != nil || len(bals) != 2 {
		t.Fatalf("余额列表异常: %+v err=%v", bals, err)
	}

	// 外部事务回滚：余额与流水一起回滚
	tx, err := d.db.Tx(ctx)
	if err != nil {
		t.Fatal(err)
	}
	txCtx := withTx(ctx, tx)
	ref2 := uuid.New()
	if _, _, _, err := uc.ApplyBalanceChange(txCtx, &institutionbiz.BalanceRequest{
		InstitutionID: instA, Type: institutionbiz.BalanceLogTypeCommission,
		Amount: 9000, RefID: &ref2, IdempotencyKey: "commission:rollback",
	}); err != nil {
		t.Fatalf("事务内入账失败: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	bal, err := repo.FindBalance(ctx, instA)
	if err != nil || bal.PendingAmount != 1000 {
		t.Fatalf("回滚后余额应保持 1000: %+v err=%v", bal, err)
	}
	count, err := d.db.InstitutionBalanceLog.Query().Count(ctx)
	if err != nil || count != 2 {
		t.Fatalf("回滚后流水应保持 2 条，实际 %d err=%v", count, err)
	}
}

func TestPaymentRepo_AccruesCommissionIntoBalanceAndCancelRefundsPending(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	inst := newActiveTestInstitution(t, d, "余额联动机构", 1000)
	orderID, _, playerID := seedRegistrationOrderForAccrual(t, d, eventID, "no88010", "张小雨", "20270101093000008810", 98000)
	if _, err := NewAttributionRepo(d).CreateAttribution(ctx, &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: playerID, InstitutionID: inst.ID,
		Source: institutionbiz.SourceAdmin, Status: institutionbiz.StatusAttributionActive,
	}); err != nil {
		t.Fatal(err)
	}
	uc := newTestCommissionUsecase(d)
	payRepo := NewPaymentRepo(d, uc)
	now := time.Now().UTC()
	txID := "42000008810"
	if _, created, err := payRepo.RecordPayment(ctx, &paybiz.Payment{
		OrderID: orderID, Type: paybiz.TypePay, TransactionID: &txID,
		Amount: 98000, Status: paybiz.StatusSuccess, NotifiedAt: &now,
	}, now); err != nil || !created {
		t.Fatalf("支付入账失败: created=%v err=%v", created, err)
	}

	balanceRepo := NewBalanceRepo(d)
	bal, err := balanceRepo.FindBalance(ctx, inst.ID)
	if err != nil {
		t.Fatalf("支付后应生成余额记录: %v", err)
	}
	if bal.PendingAmount != 9800 || bal.AvailableAmount != 0 {
		t.Fatalf("支付计佣后余额异常: %+v", bal)
	}
	commission, err := NewCommissionRepo(d).FindByOrderItemID(ctx, mustPaidOrderItemID(t, d, orderID))
	if err != nil {
		t.Fatalf("查询佣金失败: %v", err)
	}
	logs, err := balanceRepo.ListBalanceLogs(ctx)
	if err != nil || len(logs) != 1 {
		t.Fatalf("期望 1 条 commission 流水: %+v err=%v", logs, err)
	}
	if logs[0].Type != institutionbiz.BalanceLogTypeCommission || logs[0].Amount != 9800 ||
		logs[0].IdempotencyKey != "commission:"+commission.ID.String() {
		t.Fatalf("commission 流水异常: %+v", logs[0])
	}

	// 取消 pending 佣金：pending 扣减并写 commission_cancel 流水
	canceled, err := uc.CancelCommission(ctx, commission.ID, "full_refund")
	if err != nil {
		t.Fatalf("取消佣金失败: %v", err)
	}
	if canceled.Status != institutionbiz.CommissionStatusCanceled ||
		canceled.CancelReason == nil || *canceled.CancelReason != "full_refund" {
		t.Fatalf("取消佣金结果异常: %+v", canceled)
	}
	bal, _ = balanceRepo.FindBalance(ctx, inst.ID)
	if bal.PendingAmount != 0 {
		t.Fatalf("取消佣金后 pending 应为 0: %+v", bal)
	}
	logs, _ = balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 || logs[1].Type != institutionbiz.BalanceLogTypeCommissionCancel ||
		logs[1].Amount != 9800 || logs[1].PendingBefore != 9800 || logs[1].PendingAfter != 0 ||
		logs[1].IdempotencyKey != "commission_cancel:"+commission.ID.String() {
		t.Fatalf("commission_cancel 流水异常: %+v", logs)
	}

	// 重复取消幂等：不新增流水
	if _, err := uc.CancelCommission(ctx, commission.ID, "full_refund"); err != nil {
		t.Fatalf("重复取消失败: %v", err)
	}
	logs, _ = balanceRepo.ListBalanceLogs(ctx)
	if len(logs) != 2 {
		t.Fatalf("重复取消不应新增流水，实际 %d 条", len(logs))
	}
}

func mustPaidOrderItemID(t *testing.T, d *Data, orderID uuid.UUID) uuid.UUID {
	t.Helper()
	order, err := NewOrderRepo(d).FindByID(context.Background(), orderID)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range order.Items {
		if it.ItemType == "registration_fee" {
			return it.ID
		}
	}
	t.Fatalf("订单缺少报名费明细: %+v", order)
	return uuid.Nil
}

func TestBalanceSchema_ColumnsIndexesChecksAndUnique(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	rows, err := d.db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables[name] = true
	}
	rows.Close()
	if !tables["institution_balances"] || !tables["institution_balance_logs"] {
		t.Fatalf("缺少余额表或流水表: %v", tables)
	}

	// 余额表：主键列为 institution_id，无额外 id 列
	balCols := tableColumns(t, d, "institution_balances")
	for _, c := range []string{"institution_id", "pending_amount", "available_amount", "withdrawing_amount",
		"total_earned", "total_withdrawn", "created_at", "updated_at"} {
		if !balCols[c] {
			t.Fatalf("institution_balances 缺少列 %s: %v", c, balCols)
		}
	}
	if balCols["id"] {
		t.Fatalf("institution_balances 不应有额外 id 列: %v", balCols)
	}
	balSQL := tableSQL(t, d, "institution_balances")
	if !strings.Contains(balSQL, "institution_id") || !strings.Contains(strings.ToUpper(balSQL), "PRIMARY KEY") {
		t.Fatalf("institution_balances 主键异常: %s", balSQL)
	}
	upperBal := strings.ToUpper(balSQL)
	if !strings.Contains(upperBal, "PENDING_AMOUNT >= 0") || !strings.Contains(upperBal, "WITHDRAWING_AMOUNT >= 0") {
		t.Fatalf("institution_balances CHECK 约束缺失: %s", balSQL)
	}

	// 流水表：仅 created_at，无 updated_at
	logCols := tableColumns(t, d, "institution_balance_logs")
	for _, c := range []string{"id", "institution_id", "type", "amount", "pending_before", "pending_after",
		"available_before", "available_after", "withdrawing_before", "withdrawing_after",
		"ref_type", "ref_id", "idempotency_key", "operator_admin_id", "remark", "created_at"} {
		if !logCols[c] {
			t.Fatalf("institution_balance_logs 缺少列 %s: %v", c, logCols)
		}
	}
	if logCols["updated_at"] {
		t.Fatalf("institution_balance_logs 不应包含 updated_at: %v", logCols)
	}
	logSQL := tableSQL(t, d, "institution_balance_logs")
	upperLog := strings.ToUpper(logSQL)
	if !strings.Contains(upperLog, "CHECK") || !strings.Contains(upperLog, "COMMISSION_REVERSE") ||
		!strings.Contains(upperLog, "AMOUNT > 0") {
		t.Fatalf("institution_balance_logs CHECK 约束缺失: %s", logSQL)
	}
	indexes := tableIndexes(t, d, "institution_balance_logs")
	uq, ok := indexes["idx_institution_balance_logs_idempotency_key"]
	if !ok {
		// 唯一键索引名由 ent 生成，按 column 查找兜底
		for name, sql := range indexes {
			if strings.Contains(strings.ToUpper(sql), "UNIQUE") && strings.Contains(strings.ToLower(sql), "idempotency_key") {
				uq = sql
				ok = true
				_ = name
				break
			}
		}
	}
	if !ok || !strings.Contains(strings.ToUpper(uq), "UNIQUE") || !strings.Contains(strings.ToLower(uq), "idempotency_key") {
		t.Fatalf("缺少 idempotency_key 唯一索引: %v", indexes)
	}
	if _, ok := indexes["idx_institution_balance_logs_institution_created"]; !ok {
		t.Fatalf("缺少 (institution_id, created_at) 索引: %v", indexes)
	}
	if _, ok := indexes["idx_institution_balance_logs_ref"]; !ok {
		t.Fatalf("缺少 (ref_type, ref_id) 索引: %v", indexes)
	}

	// CHECK 约束拒绝非法数据
	expectIntegrity := func(sql string, args ...any) {
		t.Helper()
		if _, err := d.db.ExecContext(ctx, sql, args...); err == nil {
			t.Fatalf("期望约束拒绝: %s", sql)
		}
	}
	expectIntegrity(`INSERT INTO institution_balances (institution_id, pending_amount, available_amount, withdrawing_amount, total_earned, total_withdrawn, created_at, updated_at) VALUES (?, -1, 0, 0, 0, 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, uuid.New().String())
	expectIntegrity(`INSERT INTO institution_balances (institution_id, pending_amount, available_amount, withdrawing_amount, total_earned, total_withdrawn, created_at, updated_at) VALUES (?, 0, 0, -1, 0, 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, uuid.New().String())
	instID := uuid.New().String()
	if _, err := d.db.ExecContext(ctx, `INSERT INTO institution_balances (institution_id, pending_amount, available_amount, withdrawing_amount, total_earned, total_withdrawn, created_at, updated_at) VALUES (?, 0, -50, 0, 0, 0, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, instID); err != nil {
		t.Fatalf("available_amount 允许为负，插入失败: %v", err)
	}
	insertLog := `INSERT INTO institution_balance_logs (id, institution_id, type, amount, pending_before, pending_after, available_before, available_after, withdrawing_before, withdrawing_after, idempotency_key, created_at) VALUES (?, ?, ?, ?, 0, 0, 0, 0, 0, 0, ?, CURRENT_TIMESTAMP)`
	if _, err := d.db.ExecContext(ctx, insertLog, uuid.New().String(), instID, "commission", 100, "k1"); err != nil {
		t.Fatalf("插入合法流水失败: %v", err)
	}
	expectIntegrity(insertLog, uuid.New().String(), instID, "commission", 100, "k1")
	expectIntegrity(insertLog, uuid.New().String(), instID, "commission", 0, "k2")
	expectIntegrity(insertLog, uuid.New().String(), instID, "bogus", 100, "k3")
	_ = tableColumns
}

func tableColumns(t *testing.T, d *Data, table string) map[string]bool {
	t.Helper()
	rows, err := d.db.QueryContext(context.Background(), "PRAGMA table_info("+table+")")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt any
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	return cols
}

func tableSQL(t *testing.T, d *Data, table string) string {
	t.Helper()
	rows, err := d.db.QueryContext(context.Background(),
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?`, table)
	if err != nil {
		t.Fatalf("查询表定义失败: %v", err)
	}
	defer rows.Close()
	var s string
	if rows.Next() {
		if err := rows.Scan(&s); err != nil {
			t.Fatalf("扫描表定义失败: %v", err)
		}
	}
	return s
}

func tableIndexes(t *testing.T, d *Data, table string) map[string]string {
	t.Helper()
	rows, err := d.db.QueryContext(context.Background(),
		`SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = ?`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name string
		var sql *string
		if err := rows.Scan(&name, &sql); err != nil {
			t.Fatal(err)
		}
		if sql != nil {
			out[name] = *sql
		}
	}
	return out
}
