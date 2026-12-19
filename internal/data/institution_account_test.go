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

func TestInstitutionAccountRepo_CRUDAndConstraints(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	institutionRepo := NewInstitutionRepo(d)
	repo := NewInstitutionAccountRepo(d)

	inst, err := institutionRepo.CreateInstitution(ctx, &institutionbiz.Institution{
		Name: "账号测试机构", CommissionRate: 1000, Status: institutionbiz.StatusActive,
	})
	if err != nil {
		t.Fatalf("创建机构失败: %v", err)
	}

	created, err := repo.CreateAccount(ctx, &institutionbiz.InstitutionAccount{
		InstitutionID: inst.ID,
		LoginPhone:    "13800138000",
		PasswordHash:  "$2a$10$abcdefghijklmnopqrstuv",
		DisplayName:   strPtr("操作员甲"),
		Status:        institutionbiz.AccountStatusActive,
	})
	if err != nil {
		t.Fatalf("创建机构账号失败: %v", err)
	}
	if created.ID == uuid.Nil || created.InstitutionID != inst.ID || created.LoginPhone != "13800138000" {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if created.Status != institutionbiz.AccountStatusActive || created.DisplayName == nil || *created.DisplayName != "操作员甲" {
		t.Fatalf("创建默认字段异常: %+v", created)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() || created.LastLoginAt != nil {
		t.Fatalf("时间戳异常: %+v", created)
	}

	// 重复手机号唯一约束映射
	_, err = repo.CreateAccount(ctx, &institutionbiz.InstitutionAccount{
		InstitutionID: inst.ID,
		LoginPhone:    "13800138000",
		PasswordHash:  "$2a$10$other",
		Status:        institutionbiz.AccountStatusActive,
	})
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionAccountPhoneExists)

	// 同一机构可创建不同手机号账号；不同机构也可使用其他手机号
	second, err := repo.CreateAccount(ctx, &institutionbiz.InstitutionAccount{
		InstitutionID: inst.ID,
		LoginPhone:    "13800138001",
		PasswordHash:  "$2a$10$second",
		Status:        institutionbiz.AccountStatusActive,
	})
	if err != nil {
		t.Fatalf("创建第二个账号失败: %v", err)
	}

	// 查询
	got, err := repo.FindByID(ctx, created.ID)
	if err != nil || got.LoginPhone != "13800138000" || got.DisplayName == nil || *got.DisplayName != "操作员甲" {
		t.Fatalf("按 ID 查询异常: got=%+v err=%v", got, err)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); err == nil {
		t.Fatal("不存在账号应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionAccountNotFound)
	}
	byPhone, err := repo.FindByLoginPhone(ctx, "13800138001")
	if err != nil || byPhone.ID != second.ID {
		t.Fatalf("按手机号查询异常: got=%+v err=%v", byPhone, err)
	}
	if _, err := repo.FindByLoginPhone(ctx, "13900139000"); err == nil {
		t.Fatal("不存在手机号应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionAccountNotFound)
	}

	// 更新：清空 display_name、修改手机号、状态与密码哈希
	updated, err := repo.UpdateAccount(ctx, &institutionbiz.InstitutionAccount{
		ID:           created.ID,
		LoginPhone:   "13800138009",
		PasswordHash: "$2a$10$newhash",
		DisplayName:  nil,
		Status:       institutionbiz.AccountStatusDisabled,
	})
	if err != nil {
		t.Fatalf("更新账号失败: %v", err)
	}
	if updated.LoginPhone != "13800138009" || updated.DisplayName != nil ||
		updated.Status != institutionbiz.AccountStatusDisabled || updated.PasswordHash != "$2a$10$newhash" {
		t.Fatalf("更新结果异常: %+v", updated)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("created_at 不应变化: %v -> %v", created.CreatedAt, updated.CreatedAt)
	}
	if updated.UpdatedAt.Before(created.UpdatedAt) {
		t.Fatalf("updated_at 未刷新: %v -> %v", created.UpdatedAt, updated.UpdatedAt)
	}
	// 旧手机号可再次使用；更新为重复手机号冲突
	if _, err := repo.UpdateAccount(ctx, &institutionbiz.InstitutionAccount{
		ID: created.ID, LoginPhone: second.LoginPhone, Status: institutionbiz.AccountStatusActive,
	}); err == nil {
		t.Fatal("更新为重复手机号应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionAccountPhoneExists)
	}
	if _, err := repo.UpdateAccount(ctx, &institutionbiz.InstitutionAccount{
		ID: uuid.New(), LoginPhone: "13800138008", Status: institutionbiz.AccountStatusActive,
	}); err == nil {
		t.Fatal("更新不存在账号应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionAccountNotFound)
	}

	// 最后登录时间
	loginAt := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	if err := repo.UpdateLastLogin(ctx, created.ID, loginAt); err != nil {
		t.Fatalf("更新最后登录时间失败: %v", err)
	}
	relogin, err := repo.FindByID(ctx, created.ID)
	if err != nil || relogin.LastLoginAt == nil {
		t.Fatalf("读取最后登录时间失败: %+v %v", relogin, err)
	}
	if !relogin.LastLoginAt.Equal(loginAt) {
		t.Fatalf("last_login_at 落库异常: got=%v want=%v", relogin.LastLoginAt, loginAt)
	}
	if err := repo.UpdateLastLogin(ctx, uuid.New(), loginAt); err == nil {
		t.Fatal("更新不存在账号最后登录时间应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionAccountNotFound)
	}

	// 字段校验：状态非法被 ent 校验拒绝
	if _, err := d.db.InstitutionAccount.UpdateOneID(created.ID).SetStatus("bogus").Save(ctx); err == nil {
		t.Fatal("非法状态应被字段校验拒绝")
	}

	// 数据库索引与表结构校验
	rows, err := d.db.QueryContext(ctx, `SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = 'institution_accounts'`)
	if err != nil {
		t.Fatalf("查询索引失败: %v", err)
	}
	defer rows.Close()
	indexes := make(map[string]string)
	for rows.Next() {
		var name string
		var sql *string
		if err := rows.Scan(&name, &sql); err != nil {
			t.Fatal(err)
		}
		if sql != nil {
			indexes[name] = *sql
		}
	}
	sql, ok := indexes["uq_institution_accounts_phone"]
	if !ok || !strings.Contains(strings.ToUpper(sql), "UNIQUE") {
		t.Fatalf("缺少唯一索引 uq_institution_accounts_phone: %v", indexes)
	}
	if _, ok := indexes["idx_institution_accounts_institution"]; !ok {
		t.Fatalf("缺少 institution_id 索引: %v", indexes)
	}
	// 数据库层唯一约束真实生效
	if _, err := d.db.ExecContext(ctx,
		`INSERT INTO institution_accounts (id, institution_id, login_phone, password_hash, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		uuid.NewString(), inst.ID.String(), "13800138001", "$2a$10$dup", "active", time.Now(), time.Now(),
	); err == nil {
		t.Fatal("重复手机号应被数据库唯一约束拒绝")
	}
	// 默认状态为 active
	po, err := d.db.InstitutionAccount.Create().
		SetInstitutionID(inst.ID).
		SetLoginPhone("13700137000").
		SetPasswordHash("$2a$10$default").
		Save(ctx)
	if err != nil {
		t.Fatalf("使用默认值创建账号失败: %v", err)
	}
	if po.Status != institutionbiz.AccountStatusActive {
		t.Fatalf("默认状态异常: %s", po.Status)
	}
}

func TestInstitutionAccountRepo_ListFilterOrderPaging(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewInstitutionAccountRepo(d)
	inst1 := uuid.New()
	inst2 := uuid.New()
	for _, acct := range []*institutionbiz.InstitutionAccount{
		{InstitutionID: inst1, LoginPhone: "13800138003", PasswordHash: "h", Status: institutionbiz.AccountStatusActive},
		{InstitutionID: inst1, LoginPhone: "13800138001", PasswordHash: "h", Status: institutionbiz.AccountStatusDisabled},
		{InstitutionID: inst2, LoginPhone: "13800138002", PasswordHash: "h", Status: institutionbiz.AccountStatusActive},
	} {
		if _, err := repo.CreateAccount(ctx, acct); err != nil {
			t.Fatalf("创建账号 %s 失败: %v", acct.LoginPhone, err)
		}
	}

	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
		filtering.DeclareIdent("login_phone", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
	)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := filtering.ParseFilterString(`institution_id = "`+inst1.String()+`"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListAccounts(ctx, biz.ListFilter(filter))
	if err != nil {
		t.Fatalf("按机构筛选失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("机构筛选数量异常: %+v", list)
	}
	for _, a := range list {
		if a.InstitutionID != inst1 {
			t.Fatalf("筛选结果含其他机构账号: %+v", a)
		}
	}

	filter, err = filtering.ParseFilterString(`status = "active"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListAccounts(ctx, biz.ListFilter(filter))
	if err != nil || len(list) != 2 {
		t.Fatalf("按状态筛选异常: len=%d err=%v", len(list), err)
	}

	var orderBy ordering.OrderBy
	if err := orderBy.UnmarshalString("login_phone asc"); err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListAccounts(ctx, biz.ListOrderBy(orderBy))
	if err != nil {
		t.Fatalf("排序查询失败: %v", err)
	}
	want := []string{"13800138001", "13800138002", "13800138003"}
	for i, phone := range want {
		if list[i].LoginPhone != phone {
			t.Fatalf("排序第 %d 位期望 %s，实际 %s", i, phone, list[i].LoginPhone)
		}
	}
	page1, err := repo.ListAccounts(ctx, biz.ListOrderBy(orderBy), biz.ListLimit(2), biz.ListOffset(0))
	if err != nil || len(page1) != 2 || page1[0].LoginPhone != want[0] || page1[1].LoginPhone != want[1] {
		t.Fatalf("分页第一页异常: %+v err=%v", page1, err)
	}
	page2, err := repo.ListAccounts(ctx, biz.ListOrderBy(orderBy), biz.ListLimit(2), biz.ListOffset(2))
	if err != nil || len(page2) != 1 || page2[0].LoginPhone != want[2] {
		t.Fatalf("分页第二页异常: %+v err=%v", page2, err)
	}
}
