package data

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
)

func requireInstitutionDataReason(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", errors.Reason(want))
	}
	if got, expected := errors.Reason(err), errors.Reason(want); got != expected {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", expected, got, err)
	}
}

func TestInstitutionRepo_CRUDAndConstraints(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewInstitutionRepo(d)

	created, err := repo.CreateInstitution(ctx, &institutionbiz.Institution{
		Name:           "小天鹅舞蹈工作室",
		ShortName:      strPtr("小天鹅"),
		ContactName:    strPtr("王老师"),
		ContactPhone:   strPtr("13800138000"),
		ReferralCode:   strPtr("XTE-2026"),
		CommissionRate: 1000,
		Status:         institutionbiz.StatusPending,
	})
	if err != nil {
		t.Fatalf("创建机构失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Name != "小天鹅舞蹈工作室" || created.Status != institutionbiz.StatusPending {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if created.ReferralCode == nil || *created.ReferralCode != "XTE-2026" {
		t.Fatalf("推荐码落库异常: %+v", created)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未填充: %+v", created)
	}

	// 名称唯一冲突映射
	_, err = repo.CreateInstitution(ctx, &institutionbiz.Institution{
		Name: "小天鹅舞蹈工作室", CommissionRate: 1000, Status: institutionbiz.StatusPending,
	})
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionNameExists)

	// 推荐码唯一冲突映射
	_, err = repo.CreateInstitution(ctx, &institutionbiz.Institution{
		Name: "另一家机构", ReferralCode: strPtr("XTE-2026"), CommissionRate: 1000, Status: institutionbiz.StatusPending,
	})
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionReferralCodeExists)

	// 推荐码可空且允许重复为空
	second, err := repo.CreateInstitution(ctx, &institutionbiz.Institution{
		Name: "无推荐码机构一", CommissionRate: 0, Status: institutionbiz.StatusPending,
	})
	if err != nil {
		t.Fatalf("创建无推荐码机构失败: %v", err)
	}
	if second.ReferralCode != nil {
		t.Fatalf("空推荐码应为 nil: %v", *second.ReferralCode)
	}
	if _, err := repo.CreateInstitution(ctx, &institutionbiz.Institution{
		Name: "无推荐码机构二", CommissionRate: 500, Status: institutionbiz.StatusPending,
	}); err != nil {
		t.Fatalf("多个机构推荐码为 NULL 应允许: %v", err)
	}

	// 查询
	got, err := repo.FindByID(ctx, created.ID)
	if err != nil || got.Name != created.Name || got.CommissionRate != 1000 {
		t.Fatalf("按 ID 查询异常: got=%+v err=%v", got, err)
	}
	if _, err := repo.FindByID(ctx, uuid.New()); err == nil {
		t.Fatal("不存在机构应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionNotFound)
	}
	byCode, err := repo.FindByReferralCode(ctx, "XTE-2026")
	if err != nil || byCode.ID != created.ID {
		t.Fatalf("按推荐码查询异常: got=%+v err=%v", byCode, err)
	}
	if _, err := repo.FindByReferralCode(ctx, "NOPE-99"); err == nil {
		t.Fatal("不存在推荐码应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionNotFound)
	}

	// 更新：可空字段需要能清空；唯一冲突映射
	updated, err := repo.UpdateInstitution(ctx, &institutionbiz.Institution{
		ID:             created.ID,
		Name:           "小天鹅舞蹈艺术中心",
		ShortName:      nil,
		ContactName:    strPtr("李老师"),
		ContactPhone:   nil,
		ReferralCode:   nil,
		CommissionRate: 2000,
	})
	if err != nil {
		t.Fatalf("更新机构失败: %v", err)
	}
	if updated.Name != "小天鹅舞蹈艺术中心" || updated.ShortName != nil ||
		updated.ContactName == nil || *updated.ContactName != "李老师" ||
		updated.ContactPhone != nil || updated.ReferralCode != nil ||
		updated.CommissionRate != 2000 {
		t.Fatalf("更新结果异常: %+v", updated)
	}
	if updated.Status != institutionbiz.StatusPending {
		t.Fatalf("更新不应改变状态: %+v", updated)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("created_at 不应变化: %v -> %v", created.CreatedAt, updated.CreatedAt)
	}

	_, err = repo.UpdateInstitution(ctx, &institutionbiz.Institution{
		ID: created.ID, Name: "无推荐码机构一", CommissionRate: 1000,
	})
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionNameExists)
	third, err := repo.CreateInstitution(ctx, &institutionbiz.Institution{
		Name: "有推荐码机构", ReferralCode: strPtr("CODE-01"), CommissionRate: 1000, Status: institutionbiz.StatusPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.UpdateInstitution(ctx, &institutionbiz.Institution{
		ID: created.ID, Name: "小天鹅舞蹈艺术中心", ReferralCode: strPtr("CODE-01"), CommissionRate: 1000,
	})
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionReferralCodeExists)
	_, err = repo.UpdateInstitution(ctx, &institutionbiz.Institution{
		ID: uuid.New(), Name: "不存在", CommissionRate: 1000,
	})
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionNotFound)

	// 更新状态
	now := time.Now().UTC().Add(time.Minute)
	active, err := repo.UpdateInstitutionStatus(ctx, created.ID, institutionbiz.StatusActive, now)
	if err != nil || active.Status != institutionbiz.StatusActive {
		t.Fatalf("更新状态失败: got=%+v err=%v", active, err)
	}
	if _, err := repo.UpdateInstitutionStatus(ctx, uuid.New(), institutionbiz.StatusActive, now); err == nil {
		t.Fatal("更新不存在机构状态应报错")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionNotFound)
	}
	_ = third

	// 数据库层 CHECK 约束与唯一索引校验
	if _, err := d.db.ExecContext(ctx, `UPDATE institutions SET commission_rate = 10001 WHERE id = ?`, created.ID.String()); err == nil {
		t.Fatal("commission_rate=10001 应被数据库 CHECK 约束拒绝")
	}
	if _, err := d.db.ExecContext(ctx, `UPDATE institutions SET commission_rate = -1 WHERE id = ?`, created.ID.String()); err == nil {
		t.Fatal("commission_rate=-1 应被数据库 CHECK 约束拒绝")
	}
	if _, err := d.db.Institution.UpdateOneID(created.ID).SetStatus("bogus").Save(ctx); err == nil {
		t.Fatal("非法状态应被字段校验拒绝")
	}
	rows, err := d.db.QueryContext(ctx, `SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = 'institutions'`)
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
	for _, name := range []string{"uq_institutions_name", "uq_institutions_referral_code"} {
		sql, ok := indexes[name]
		if !ok || !strings.Contains(strings.ToUpper(sql), "UNIQUE") {
			t.Fatalf("缺少唯一索引 %s: %v", name, indexes)
		}
	}
	tableRows, err := d.db.QueryContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'institutions'`)
	if err != nil {
		t.Fatalf("查询表结构失败: %v", err)
	}
	var tableSQL string
	if !tableRows.Next() {
		tableRows.Close()
		t.Fatal("institutions 表不存在")
	}
	if err := tableRows.Scan(&tableSQL); err != nil {
		tableRows.Close()
		t.Fatalf("读取表结构失败: %v", err)
	}
	tableRows.Close()
	upper := strings.ToUpper(tableSQL)
	if !strings.Contains(upper, "CHECK") || !strings.Contains(tableSQL, "commission_rate") {
		t.Fatalf("institutions 表缺少 CHECK 约束: %s", tableSQL)
	}

	// 默认值校验：直接通过 ent 不传 status/commission_rate
	po, err := d.db.Institution.Create().SetName("默认值机构").Save(ctx)
	if err != nil {
		t.Fatalf("使用默认值创建机构失败: %v", err)
	}
	if po.Status != institutionbiz.StatusPending || po.CommissionRate != institutionbiz.DefaultCommissionRate {
		t.Fatalf("默认值异常: status=%s rate=%d", po.Status, po.CommissionRate)
	}
}

func TestInstitutionRepo_ListFilterOrderPaging(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewInstitutionRepo(d)

	for _, in := range []*institutionbiz.Institution{
		{Name: "Alpha", ReferralCode: strPtr("CODE-A"), CommissionRate: 1000, Status: institutionbiz.StatusActive},
		{Name: "Beta", ReferralCode: strPtr("CODE-B"), CommissionRate: 2500, Status: institutionbiz.StatusPending},
		{Name: "Gamma", CommissionRate: 500, Status: institutionbiz.StatusDisabled},
		{Name: "Delta", CommissionRate: 2500, Status: institutionbiz.StatusActive},
	} {
		if _, err := repo.CreateInstitution(ctx, in); err != nil {
			t.Fatalf("创建机构 %s 失败: %v", in.Name, err)
		}
	}

	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("name", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("referral_code", filtering.TypeString),
		filtering.DeclareIdent("commission_rate", filtering.TypeInt),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
	)
	if err != nil {
		t.Fatal(err)
	}

	// 过滤 status = active
	filter, err := filtering.ParseFilterString(`status = "active"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListInstitutions(ctx, biz.ListFilter(filter))
	if err != nil {
		t.Fatalf("按状态筛选失败: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("active 机构数量异常: %+v", list)
	}
	for _, in := range list {
		if in.Status != institutionbiz.StatusActive {
			t.Fatalf("筛选结果含非 active 机构: %+v", in)
		}
	}

	// 过滤比例范围
	filter, err = filtering.ParseFilterString(`commission_rate >= 2500`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListInstitutions(ctx, biz.ListFilter(filter))
	if err != nil || len(list) != 2 {
		t.Fatalf("按比例筛选异常: len=%d err=%v", len(list), err)
	}

	// 排序：佣金降序 + 名称升序
	var orderBy ordering.OrderBy
	if err := orderBy.UnmarshalString("commission_rate desc, name asc"); err != nil {
		t.Fatal(err)
	}
	list, err = repo.ListInstitutions(ctx, biz.ListOrderBy(orderBy))
	if err != nil {
		t.Fatalf("排序查询失败: %v", err)
	}
	wantOrder := []string{"Beta", "Delta", "Alpha", "Gamma"}
	if len(list) != len(wantOrder) {
		t.Fatalf("排序结果数量异常: %+v", list)
	}
	for i, want := range wantOrder {
		if list[i].Name != want {
			t.Fatalf("排序第 %d 位期望 %s，实际 %s", i, want, list[i].Name)
		}
	}

	// 分页
	page1, err := repo.ListInstitutions(ctx, biz.ListOrderBy(orderBy), biz.ListLimit(2), biz.ListOffset(0))
	if err != nil || len(page1) != 2 || page1[0].Name != "Beta" || page1[1].Name != "Delta" {
		t.Fatalf("第一页异常: %+v err=%v", page1, err)
	}
	page2, err := repo.ListInstitutions(ctx, biz.ListOrderBy(orderBy), biz.ListLimit(2), biz.ListOffset(2))
	if err != nil || len(page2) != 2 || page2[0].Name != "Alpha" || page2[1].Name != "Gamma" {
		t.Fatalf("第二页异常: %+v err=%v", page2, err)
	}
	empty, err := repo.ListInstitutions(ctx, biz.ListLimit(2), biz.ListOffset(10))
	if err != nil || len(empty) != 0 {
		t.Fatalf("越界分页应为空: %+v err=%v", empty, err)
	}
}

func TestInstitutionRepo_StatusFlowWithUsecase(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewInstitutionRepo(d)
	uc := institutionbiz.NewInstitutionUsecase(repo)

	created, err := uc.CreateInstitution(ctx, &institutionbiz.Institution{
		Name: "状态流转机构", ReferralCode: strPtr("FLOW-01"), CommissionRate: 1000,
	})
	if err != nil {
		t.Fatalf("创建机构失败: %v", err)
	}
	if created.Status != institutionbiz.StatusPending || !created.CreatedAt.Before(time.Now().Add(time.Second)) {
		t.Fatalf("初始状态异常: %+v", created)
	}

	// pending -> active -> disabled -> pending(重新启用待审核) -> active
	steps := []string{
		institutionbiz.StatusActive,
		institutionbiz.StatusDisabled,
		institutionbiz.StatusPending,
		institutionbiz.StatusActive,
	}
	for _, target := range steps {
		got, err := uc.UpdateInstitutionStatus(ctx, created.ID, target)
		if err != nil || got.Status != target {
			t.Fatalf("流转到 %s 失败: got=%+v err=%v", target, got, err)
		}
		persisted, err := repo.FindByID(ctx, created.ID)
		if err != nil || persisted.Status != target {
			t.Fatalf("状态未落库 %s: got=%+v err=%v", target, persisted, err)
		}
	}

	// active -> pending 非法
	_, err = uc.UpdateInstitutionStatus(ctx, created.ID, institutionbiz.StatusPending)
	requireInstitutionDataReason(t, err, institutionbiz.ErrInvalidInstitutionStatus)

	// 停用后不允许直接 active
	if _, err := uc.UpdateInstitutionStatus(ctx, created.ID, institutionbiz.StatusDisabled); err != nil {
		t.Fatal(err)
	}
	if _, err := uc.UpdateInstitutionStatus(ctx, created.ID, institutionbiz.StatusActive); err == nil {
		t.Fatal("disabled 直接 active 应被拒绝")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrInvalidInstitutionStatus)
	}
}
