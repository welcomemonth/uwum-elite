package data

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
)

func newPayoutInstitution(t *testing.T, d *Data, name string) uuid.UUID {
	t.Helper()
	inst, err := NewInstitutionRepo(d).CreateInstitution(context.Background(), &institutionbiz.Institution{
		Name: name, CommissionRate: 1000, Status: institutionbiz.StatusActive,
	})
	if err != nil {
		t.Fatalf("创建机构失败: %v", err)
	}
	return inst.ID
}

func TestInstitutionPayoutAccountRepo_CRUDAndConstraints(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewInstitutionPayoutAccountRepo(d)
	instID := newPayoutInstitution(t, d, "收款账户测试机构")

	openID := "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o"
	appID := "wxapp-123"
	created, err := repo.Create(ctx, &institutionbiz.InstitutionPayoutAccount{
		InstitutionID: instID,
		Channel:       institutionbiz.ChannelWxTransfer,
		WxAppID:       &appID,
		WxOpenID:      &openID,
		PayeeName:     "张三丰",
		IsDefault:     true,
	})
	if err != nil {
		t.Fatalf("创建 wx_transfer 账户失败: %v", err)
	}
	if created.ID == uuid.Nil || created.InstitutionID != instID || created.Status != institutionbiz.PayoutStatusActive {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if created.Verified || !created.IsDefault || created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("默认字段/时间戳异常: %+v", created)
	}
	if created.WxAppID == nil || *created.WxAppID != appID || created.WxOpenID == nil || *created.WxOpenID != openID ||
		created.PayeeName != "张三丰" {
		t.Fatalf("wx 字段落库异常: %+v", created)
	}
	if created.BankName != nil || created.BankAccount != nil || created.BankHolder != nil {
		t.Fatalf("wx 账户不应有对公字段: %+v", created)
	}

	// 银行账户
	bankName, bankAccount, bankHolder := "招商银行北京分行", "6222021234567890123", "李四"
	bank, err := repo.Create(ctx, &institutionbiz.InstitutionPayoutAccount{
		InstitutionID: instID,
		Channel:       institutionbiz.ChannelBankTransfer,
		PayeeName:     "李四",
		BankName:      &bankName,
		BankAccount:   &bankAccount,
		BankHolder:    &bankHolder,
	})
	if err != nil {
		t.Fatalf("创建 bank_transfer 账户失败: %v", err)
	}
	if bank.IsDefault || bank.Verified || bank.BankAccount == nil || *bank.BankAccount != bankAccount {
		t.Fatalf("对公账户创建结果异常: %+v", bank)
	}

	// 按 ID 查询与不存在映射
	got, err := repo.FindByID(ctx, created.ID)
	if err != nil || got.ID != created.ID || got.WxOpenID == nil || *got.WxOpenID != openID {
		t.Fatalf("按 ID 查询异常: %+v err=%v", got, err)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); err == nil {
		t.Fatal("不存在账户应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountNotFound)
	}

	// 默认账户查询
	def, err := repo.FindDefaultByInstitution(ctx, instID)
	if err != nil || def.ID != created.ID {
		t.Fatalf("默认账户查询异常: %+v err=%v", def, err)
	}
	if _, err := repo.FindDefaultByInstitution(ctx, uuid.New()); err == nil {
		t.Fatal("无默认账户应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountNotFound)
	}

	// 更新：渠道切换清空旧渠道字段并写 verified
	bankAccount2 := "6222021234567890999"
	updated, err := repo.Update(ctx, &institutionbiz.InstitutionPayoutAccount{
		ID:            bank.ID,
		InstitutionID: instID,
		Channel:       institutionbiz.ChannelBankTransfer,
		PayeeName:     "李四四",
		BankName:      &bankName,
		BankAccount:   &bankAccount2,
		BankHolder:    &bankHolder,
		Verified:      true,
		IsDefault:     false,
		Status:        institutionbiz.PayoutStatusActive,
	})
	if err != nil {
		t.Fatalf("更新账户失败: %v", err)
	}
	if updated.PayeeName != "李四四" || updated.BankAccount == nil || *updated.BankAccount != bankAccount2 ||
		!updated.Verified || updated.WxAppID != nil {
		t.Fatalf("更新结果异常: %+v", updated)
	}
	if !updated.CreatedAt.Equal(bank.CreatedAt) || updated.UpdatedAt.Before(bank.UpdatedAt) {
		t.Fatalf("更新时间戳异常: %+v", updated)
	}
	// 直接更新为默认触发部分唯一冲突映射
	conflictIn := *updated
	conflictIn.IsDefault = true
	if _, err := repo.Update(ctx, &conflictIn); err == nil {
		t.Fatal("存在其他 active 默认时直接更新为默认应冲突")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountDefaultConflict)
	}
	if _, err := repo.Update(ctx, &institutionbiz.InstitutionPayoutAccount{
		ID: uuid.New(), InstitutionID: instID, Channel: institutionbiz.ChannelWxTransfer,
		WxAppID: &appID, WxOpenID: &openID, PayeeName: "张三", Status: institutionbiz.PayoutStatusActive,
	}); err == nil {
		t.Fatal("更新不存在账户应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountNotFound)
	}

	// 核验 true/false
	verifyAt := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	verified, err := repo.SetVerified(ctx, created.ID, true, verifyAt)
	if err != nil || !verified.Verified || !verified.UpdatedAt.Equal(verifyAt) {
		t.Fatalf("核验 true 异常: %+v err=%v", verified, err)
	}
	unverified, err := repo.SetVerified(ctx, created.ID, false, verifyAt.Add(time.Second))
	if err != nil || unverified.Verified {
		t.Fatalf("核验 false 异常: %+v err=%v", unverified, err)
	}
	if _, err := repo.SetVerified(ctx, uuid.New(), true, verifyAt); err == nil {
		t.Fatal("核验不存在账户应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountNotFound)
	}

	// 默认切换：事务内取消旧默认并设新默认
	switchAt := time.Now().UTC().Add(2 * time.Minute).Truncate(time.Microsecond)
	switched, err := repo.SetDefault(ctx, instID, bank.ID, switchAt)
	if err != nil {
		t.Fatalf("切换默认失败: %v", err)
	}
	if !switched.IsDefault || !switched.UpdatedAt.Equal(switchAt) {
		t.Fatalf("切换默认结果异常: %+v", switched)
	}
	oldDefault, err := repo.FindByID(ctx, created.ID)
	if err != nil || oldDefault.IsDefault {
		t.Fatalf("旧默认应被取消: %+v err=%v", oldDefault, err)
	}
	def, err = repo.FindDefaultByInstitution(ctx, instID)
	if err != nil || def.ID != bank.ID {
		t.Fatalf("新默认查询异常: %+v err=%v", def, err)
	}
	// 跨机构/不存在目标：报 NotFound 且原默认不变
	if _, err := repo.SetDefault(ctx, uuid.New(), bank.ID, switchAt); err == nil {
		t.Fatal("跨机构设默认应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountNotFound)
	}
	if _, err := repo.SetDefault(ctx, instID, uuid.New(), switchAt); err == nil {
		t.Fatal("不存在账户设默认应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountNotFound)
	}
	if def, err = repo.FindDefaultByInstitution(ctx, instID); err != nil || def.ID != bank.ID {
		t.Fatalf("失败的设定不应影响原默认: %+v err=%v", def, err)
	}

	// 停用：置 disabled 且取消默认，幂等
	disableAt := time.Now().UTC().Add(3 * time.Minute).Truncate(time.Microsecond)
	disabled, err := repo.Disable(ctx, instID, bank.ID, disableAt)
	if err != nil {
		t.Fatalf("停用账户失败: %v", err)
	}
	if disabled.Status != institutionbiz.PayoutStatusDisabled || disabled.IsDefault || !disabled.UpdatedAt.Equal(disableAt) {
		t.Fatalf("停用结果异常: %+v", disabled)
	}
	if _, err := repo.SetDefault(ctx, instID, bank.ID, disableAt); err == nil {
		t.Fatal("停用账户设默认应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountDisabled)
	}
	if _, err := repo.FindDefaultByInstitution(ctx, instID); err == nil {
		t.Fatal("停用后不应有默认账户")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountNotFound)
	}
	if _, err := repo.Disable(ctx, instID, uuid.New(), disableAt); err == nil {
		t.Fatal("停用不存在账户应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountNotFound)
	}
	if _, err := repo.Disable(ctx, uuid.New(), created.ID, disableAt); err == nil {
		t.Fatal("跨机构停用应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionPayoutAccountNotFound)
	}
	again, err := repo.Disable(ctx, instID, bank.ID, disableAt)
	if err != nil || again.Status != institutionbiz.PayoutStatusDisabled {
		t.Fatalf("重复停用应幂等: %+v err=%v", again, err)
	}

	// 数据库表结构、索引与 CHECK 约束
	cols := map[string]bool{}
	rows, err := d.db.QueryContext(ctx, `PRAGMA table_info("institution_payout_accounts")`)
	if err != nil {
		t.Fatalf("查询表结构失败: %v", err)
	}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt *string
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	rows.Close()
	for _, want := range []string{
		"id", "institution_id", "channel", "wx_app_id", "wx_openid", "payee_name",
		"bank_name", "bank_account", "bank_holder", "verified", "is_default", "status",
		"created_at", "updated_at",
	} {
		if !cols[want] {
			t.Fatalf("缺少列 %s: %v", want, cols)
		}
	}

	indexes := map[string]string{}
	irows, err := d.db.QueryContext(ctx, `SELECT name, COALESCE(sql, '') FROM sqlite_master WHERE type = 'index' AND tbl_name = 'institution_payout_accounts'`)
	if err != nil {
		t.Fatalf("查询索引失败: %v", err)
	}
	for irows.Next() {
		var name, sqlText string
		if err := irows.Scan(&name, &sqlText); err != nil {
			t.Fatal(err)
		}
		indexes[name] = sqlText
	}
	irows.Close()
	uqSQL, ok := indexes["uq_payout_account_default"]
	if !ok || !strings.Contains(strings.ToUpper(uqSQL), "UNIQUE") ||
		!strings.Contains(strings.ToUpper(uqSQL), "WHERE") ||
		!strings.Contains(strings.ToUpper(uqSQL), "IS_DEFAULT = 1") ||
		!strings.Contains(strings.ToUpper(uqSQL), "STATUS = 'ACTIVE'") {
		t.Fatalf("默认账户部分唯一索引异常: %v", indexes)
	}
	if _, ok := indexes["idx_institution_payout_accounts_institution"]; !ok {
		t.Fatalf("缺少 institution_id 索引: %v", indexes)
	}

	now := time.Now().UTC()
	// 数据库层 CHECK：wx_transfer 必填字段
	expectPayoutIntegrityError := func(desc, sqlText string, args ...any) {
		t.Helper()
		if _, err := d.db.ExecContext(ctx, sqlText, args...); err == nil {
			t.Fatalf("%s 应被数据库约束拒绝", desc)
		}
	}
	insertSQL := `INSERT INTO institution_payout_accounts
		(id, institution_id, channel, wx_app_id, wx_openid, payee_name, bank_name, bank_account, bank_holder, verified, is_default, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	expectPayoutIntegrityError("wx_transfer 缺 wx_app_id", insertSQL,
		uuid.NewString(), uuid.NewString(), "wx_transfer", nil, "openid", "张三", nil, nil, nil, 0, 0, "active", now, now)
	expectPayoutIntegrityError("wx_transfer 空 wx_app_id", insertSQL,
		uuid.NewString(), uuid.NewString(), "wx_transfer", "", "openid", "张三", nil, nil, nil, 0, 0, "active", now, now)
	expectPayoutIntegrityError("wx_transfer 缺 wx_openid", insertSQL,
		uuid.NewString(), uuid.NewString(), "wx_transfer", "wx-app", nil, "张三", nil, nil, nil, 0, 0, "active", now, now)
	expectPayoutIntegrityError("wx_transfer 缺 payee_name", insertSQL,
		uuid.NewString(), uuid.NewString(), "wx_transfer", "wx-app", "openid", "", nil, nil, nil, 0, 0, "active", now, now)
	expectPayoutIntegrityError("bank_transfer 缺 bank_name", insertSQL,
		uuid.NewString(), uuid.NewString(), "bank_transfer", nil, nil, "张三", nil, "6222", "张三", 0, 0, "active", now, now)
	expectPayoutIntegrityError("bank_transfer 空 bank_account", insertSQL,
		uuid.NewString(), uuid.NewString(), "bank_transfer", nil, nil, "张三", "招商银行", "", "张三", 0, 0, "active", now, now)
	expectPayoutIntegrityError("bank_transfer 缺 bank_holder", insertSQL,
		uuid.NewString(), uuid.NewString(), "bank_transfer", nil, nil, "张三", "招商银行", "6222", nil, 0, 0, "active", now, now)
	expectPayoutIntegrityError("非法 channel", insertSQL,
		uuid.NewString(), uuid.NewString(), "alipay", nil, nil, "张三", nil, nil, nil, 0, 0, "active", now, now)
	expectPayoutIntegrityError("非法 status", insertSQL,
		uuid.NewString(), uuid.NewString(), "wx_transfer", "wx-app", "openid", "张三", nil, nil, nil, 0, 0, "bogus", now, now)

	// 部分唯一索引：同机构第二条 active 默认被拒绝；disabled 默认与不同机构默认允许
	newInst := newPayoutInstitution(t, d, "另一机构")
	probeID := uuid.NewString()
	if _, err := d.db.ExecContext(ctx, insertSQL,
		probeID, instID, "wx_transfer", "wx-app", "openid", "张三", nil, nil, nil, 0, 1, "active", now, now); err != nil {
		t.Fatalf("插入首条 active 默认探针失败: %v", err)
	}
	expectPayoutIntegrityError("同机构第二条 active 默认", insertSQL,
		uuid.NewString(), instID, "wx_transfer", "wx-app", "openid", "张三", nil, nil, nil, 0, 1, "active", now, now)
	// disabled 默认不参与部分唯一约束
	disabledProbeID := uuid.NewString()
	if _, err := d.db.ExecContext(ctx, insertSQL,
		disabledProbeID, instID, "wx_transfer", "wx-app", "openid", "张三", nil, nil, nil, 0, 1, "disabled", now, now); err != nil {
		t.Fatalf("disabled 记录不应受部分唯一约束限制: %v", err)
	}
	if _, err := d.db.ExecContext(ctx, `DELETE FROM institution_payout_accounts WHERE id = ?`, disabledProbeID); err != nil {
		t.Fatal(err)
	}
	// 不同机构可以有各自的 active 默认
	if _, err := d.db.ExecContext(ctx, insertSQL,
		uuid.NewString(), newInst, "wx_transfer", "wx-app", "openid", "张三", nil, nil, nil, 0, 1, "active", now, now); err != nil {
		t.Fatalf("不同机构应允许各自默认: %v", err)
	}
	if _, err := d.db.ExecContext(ctx, `DELETE FROM institution_payout_accounts WHERE id = ?`, probeID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.ExecContext(ctx, `DELETE FROM institution_payout_accounts WHERE institution_id = ?`, newInst); err != nil {
		t.Fatal(err)
	}
}

func TestInstitutionPayoutAccountRepo_CreateDefaultTransactional(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewInstitutionPayoutAccountRepo(d)
	instID := newPayoutInstitution(t, d, "默认切换测试机构")

	appID, openID := "wx-app", "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o"
	first, err := repo.Create(ctx, &institutionbiz.InstitutionPayoutAccount{
		InstitutionID: instID, Channel: institutionbiz.ChannelWxTransfer,
		WxAppID: &appID, WxOpenID: &openID, PayeeName: "张三", IsDefault: true,
	})
	if err != nil {
		t.Fatalf("创建首个默认账户失败: %v", err)
	}
	// 直接创建第二个默认：应事务内取消旧默认后成功，而非冲突
	second, err := repo.Create(ctx, &institutionbiz.InstitutionPayoutAccount{
		InstitutionID: instID, Channel: institutionbiz.ChannelWxTransfer,
		WxAppID: &appID, WxOpenID: &openID, PayeeName: "李四", IsDefault: true,
	})
	if err != nil {
		t.Fatalf("创建第二个默认账户失败: %v", err)
	}
	old, err := repo.FindByID(ctx, first.ID)
	if err != nil || old.IsDefault {
		t.Fatalf("旧默认应在同事务内被取消: %+v err=%v", old, err)
	}
	def, err := repo.FindDefaultByInstitution(ctx, instID)
	if err != nil || def.ID != second.ID {
		t.Fatalf("新默认查询异常: %+v err=%v", def, err)
	}
	// 数据库层仅一条 active 默认
	rows, err := d.db.QueryContext(ctx,
		`SELECT COUNT(*) FROM institution_payout_accounts WHERE institution_id = ? AND is_default = 1 AND status = 'active'`,
		instID.String())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var count int
	if !rows.Next() {
		t.Fatal("未返回默认账户计数")
	}
	if err := rows.Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("active 默认账户数量应为 1，实际=%d", count)
	}
}

func TestInstitutionPayoutAccountRepo_ListFilterOrderPaging(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewInstitutionPayoutAccountRepo(d)
	inst1 := newPayoutInstitution(t, d, "列表机构一")
	inst2 := newPayoutInstitution(t, d, "列表机构二")
	appID, openID := "wx-app", "oUpF8uMuAJO_M2pxb1Q9zNjWeS6o"
	bankName, bankAccount, bankHolder := "招商银行", "6222021234567890123", "李四"

	items := []*institutionbiz.InstitutionPayoutAccount{
		{InstitutionID: inst1, Channel: institutionbiz.ChannelWxTransfer, WxAppID: &appID, WxOpenID: &openID, PayeeName: "张三"},
		{InstitutionID: inst1, Channel: institutionbiz.ChannelBankTransfer, PayeeName: "李四", BankName: &bankName, BankAccount: &bankAccount, BankHolder: &bankHolder},
		{InstitutionID: inst2, Channel: institutionbiz.ChannelWxTransfer, WxAppID: &appID, WxOpenID: &openID, PayeeName: "王五"},
	}
	ids := make([]uuid.UUID, 0, len(items))
	for _, item := range items {
		created, err := repo.Create(ctx, item)
		if err != nil {
			t.Fatalf("创建列表账户失败: %v", err)
		}
		ids = append(ids, created.ID)
	}

	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("channel", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("verified", filtering.TypeBool),
	)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := filtering.ParseFilterString(`institution_id = "`+inst1.String()+`"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListAll(ctx, biz.ListFilter(filter))
	if err != nil || len(list) != 2 {
		t.Fatalf("后台按机构筛选异常: len=%d err=%v", len(list), err)
	}
	// ListByInstitution 只能看到本机构，即使 filter 指定其他机构也不越权
	otherFilter, err := filtering.ParseFilterString(`institution_id = "`+inst2.String()+`"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	scoped, err := repo.ListByInstitution(ctx, inst1, biz.ListFilter(otherFilter))
	if err != nil || len(scoped) != 0 {
		t.Fatalf("机构维度列表不应返回其他机构数据: %+v err=%v", scoped, err)
	}
	scoped, err = repo.ListByInstitution(ctx, inst1)
	if err != nil || len(scoped) != 2 {
		t.Fatalf("机构维度列表异常: len=%d err=%v", len(scoped), err)
	}
	for _, a := range scoped {
		if a.InstitutionID != inst1 {
			t.Fatalf("机构维度列表含其他机构记录: %+v", a)
		}
	}

	filter, err = filtering.ParseFilterString(`channel = "bank_transfer"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListAll(ctx, biz.ListFilter(filter))
	if err != nil || len(list) != 1 || list[0].Channel != institutionbiz.ChannelBankTransfer {
		t.Fatalf("按渠道筛选异常: %+v err=%v", list, err)
	}

	var orderBy ordering.OrderBy
	if err := orderBy.UnmarshalString("created_at asc"); err != nil {
		t.Fatal(err)
	}
	all, err := repo.ListAll(ctx, biz.ListOrderBy(orderBy))
	if err != nil || len(all) != 3 {
		t.Fatalf("排序查询异常: len=%d err=%v", len(all), err)
	}
	for i, want := range ids {
		if all[i].ID != want {
			t.Fatalf("排序第 %d 位期望 %s，实际 %s", i, want, all[i].ID)
		}
	}
	page1, err := repo.ListAll(ctx, biz.ListOrderBy(orderBy), biz.ListLimit(2), biz.ListOffset(0))
	if err != nil || len(page1) != 2 || page1[0].ID != ids[0] || page1[1].ID != ids[1] {
		t.Fatalf("分页第一页异常: %+v err=%v", page1, err)
	}
	page2, err := repo.ListAll(ctx, biz.ListOrderBy(orderBy), biz.ListLimit(2), biz.ListOffset(2))
	if err != nil || len(page2) != 1 || page2[0].ID != ids[2] {
		t.Fatalf("分页第二页异常: %+v err=%v", page2, err)
	}
}
