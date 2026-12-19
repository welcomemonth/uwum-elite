package data

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
)

func requireRateDataReason(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", errors.Reason(want))
	}
	if got, expected := errors.Reason(err), errors.Reason(want); got != expected {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", expected, got, err)
	}
}

func TestInstitutionRateRepo_UpsertQueryDelete(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	rateRepo := NewInstitutionRateRepo(d)
	instRepo := NewInstitutionRepo(d)

	eventID := newTestEvent(t, d, "draft")
	otherEventID := newTestEvent(t, d, "draft")
	inst, err := instRepo.CreateInstitution(ctx, &institutionbiz.Institution{
		Name: "比例测试机构", CommissionRate: 1000, Status: institutionbiz.StatusActive,
	})
	if err != nil {
		t.Fatalf("创建机构失败: %v", err)
	}
	otherInst, err := instRepo.CreateInstitution(ctx, &institutionbiz.Institution{
		Name: "比例测试机构二", CommissionRate: 1000, Status: institutionbiz.StatusActive,
	})
	if err != nil {
		t.Fatalf("创建机构二失败: %v", err)
	}
	adminID := uuid.New()

	// 新增
	created, err := rateRepo.Upsert(ctx, &institutionbiz.InstitutionEventRate{
		EventID:          eventID,
		InstitutionID:    inst.ID,
		CommissionRate:   2000,
		CreatedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("创建赛事专属比例失败: %v", err)
	}
	if created.ID == uuid.Nil || created.EventID != eventID || created.InstitutionID != inst.ID || created.CommissionRate != 2000 {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if created.CreatedByAdminID == nil || *created.CreatedByAdminID != adminID {
		t.Fatalf("created_by_admin_id 落库异常: %+v", created.CreatedByAdminID)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未填充: %+v", created)
	}

	// 查询单个
	got, err := rateRepo.FindByEventInstitution(ctx, eventID, inst.ID)
	if err != nil || got.ID != created.ID || got.CommissionRate != 2000 {
		t.Fatalf("按赛事+机构查询异常: got=%+v err=%v", got, err)
	}
	if _, err := rateRepo.FindByEventInstitution(ctx, otherEventID, inst.ID); err == nil {
		t.Fatal("不存在的组合应报错")
	} else {
		requireRateDataReason(t, err, institutionbiz.ErrInstitutionRateNotFound)
	}

	// upsert：同组合更新比例、保留 id/created_at，并更新操作管理员与 updated_at
	time.Sleep(5 * time.Millisecond)
	adminB := uuid.New()
	updated, err := rateRepo.Upsert(ctx, &institutionbiz.InstitutionEventRate{
		EventID:          eventID,
		InstitutionID:    inst.ID,
		CommissionRate:   3500,
		CreatedByAdminID: &adminB,
	})
	if err != nil {
		t.Fatalf("upsert 更新失败: %v", err)
	}
	if updated.ID != created.ID || updated.CommissionRate != 3500 {
		t.Fatalf("upsert 结果异常: %+v", updated)
	}
	if !updated.CreatedAt.Equal(created.CreatedAt) {
		t.Fatalf("upsert 不应改变 created_at: %v -> %v", created.CreatedAt, updated.CreatedAt)
	}
	if updated.CreatedByAdminID == nil || *updated.CreatedByAdminID != adminB {
		t.Fatalf("upsert 应更新操作管理员: %+v", updated.CreatedByAdminID)
	}
	if updated.UpdatedAt.Before(created.UpdatedAt) {
		t.Fatalf("updated_at 不应回退: %v -> %v", created.UpdatedAt, updated.UpdatedAt)
	}

	// upsert 不传管理员时保留原操作管理员，不置空
	kept, err := rateRepo.Upsert(ctx, &institutionbiz.InstitutionEventRate{
		EventID: eventID, InstitutionID: inst.ID, CommissionRate: 4000,
	})
	if err != nil {
		t.Fatalf("upsert 保留管理员失败: %v", err)
	}
	if kept.CreatedByAdminID == nil || *kept.CreatedByAdminID != adminB {
		t.Fatalf("未传管理员时不应清空 created_by_admin_id: %+v", kept.CreatedByAdminID)
	}

	// 插入另一组数据用于列表查询
	if _, err := rateRepo.Upsert(ctx, &institutionbiz.InstitutionEventRate{
		EventID: eventID, InstitutionID: otherInst.ID, CommissionRate: 0,
	}); err != nil {
		t.Fatalf("创建同赛事另一机构比例失败: %v", err)
	}
	if _, err := rateRepo.Upsert(ctx, &institutionbiz.InstitutionEventRate{
		EventID: otherEventID, InstitutionID: inst.ID, CommissionRate: 10000,
	}); err != nil {
		t.Fatalf("创建同机构另一赛事比例失败: %v", err)
	}

	byEvent, err := rateRepo.ListByEvent(ctx, eventID)
	if err != nil || len(byEvent) != 2 {
		t.Fatalf("按赛事查询异常: len=%d err=%v", len(byEvent), err)
	}
	for _, item := range byEvent {
		if item.EventID != eventID {
			t.Fatalf("按赛事列表混入其他赛事: %+v", item)
		}
	}
	byInst, err := rateRepo.ListByInstitution(ctx, inst.ID)
	if err != nil || len(byInst) != 2 {
		t.Fatalf("按机构查询异常: len=%d err=%v", len(byInst), err)
	}
	for _, item := range byInst {
		if item.InstitutionID != inst.ID {
			t.Fatalf("按机构列表混入其他机构: %+v", item)
		}
	}

	// 数据库层唯一约束与 CHECK 约束校验
	if _, err := d.db.ExecContext(ctx,
		`INSERT INTO institution_event_rates (id, event_id, institution_id, commission_rate, created_at, updated_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
		uuid.New().String(), eventID.String(), inst.ID.String(), 500,
	); err == nil {
		t.Fatal("重复 (event_id, institution_id) 应被唯一索引拒绝")
	}
	for _, bad := range []int{-1, 10001} {
		if _, err := d.db.ExecContext(ctx,
			`INSERT INTO institution_event_rates (id, event_id, institution_id, commission_rate, created_at, updated_at) VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
			uuid.New().String(), uuid.New().String(), uuid.New().String(), bad,
		); err == nil {
			t.Fatalf("commission_rate=%d 应被 CHECK 约束拒绝", bad)
		}
	}
	if _, err := d.db.ExecContext(ctx,
		`UPDATE institution_event_rates SET commission_rate = 10001 WHERE id = ?`, created.ID.String(),
	); err == nil {
		t.Fatal("update commission_rate=10001 应被 CHECK 约束拒绝")
	}
	if _, err := d.db.ExecContext(ctx,
		`UPDATE institution_event_rates SET commission_rate = -1 WHERE id = ?`, created.ID.String(),
	); err == nil {
		t.Fatal("update commission_rate=-1 应被 CHECK 约束拒绝")
	}
	// ent 字段校验同样拒绝越界比例
	if _, err := d.db.InstitutionEventRate.Create().
		SetEventID(uuid.New()).SetInstitutionID(uuid.New()).SetCommissionRate(10001).Save(ctx); err == nil {
		t.Fatal("ent 字段校验应拒绝 10001")
	}
	if _, err := d.db.InstitutionEventRate.Create().
		SetEventID(uuid.New()).SetInstitutionID(uuid.New()).SetCommissionRate(-1).Save(ctx); err == nil {
		t.Fatal("ent 字段校验应拒绝 -1")
	}

	// 索引与表结构校验
	indexRows, err := d.db.QueryContext(ctx, `SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = 'institution_event_rates'`)
	if err != nil {
		t.Fatalf("查询索引失败: %v", err)
	}
	defer indexRows.Close()
	indexes := make(map[string]string)
	for indexRows.Next() {
		var name string
		var sqlText *string
		if err := indexRows.Scan(&name, &sqlText); err != nil {
			t.Fatal(err)
		}
		if sqlText != nil {
			indexes[name] = *sqlText
		}
	}
	uqSQL, ok := indexes["uq_institution_event_rates_event_institution"]
	if !ok || !strings.Contains(strings.ToUpper(uqSQL), "UNIQUE") ||
		!strings.Contains(uqSQL, "event_id") || !strings.Contains(uqSQL, "institution_id") {
		t.Fatalf("缺少唯一索引 uq_institution_event_rates_event_institution: %v", indexes)
	}
	if _, ok := indexes["idx_institution_event_rates_institution"]; !ok {
		t.Fatalf("缺少机构索引 idx_institution_event_rates_institution: %v", indexes)
	}
	tableRows, err := d.db.QueryContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'institution_event_rates'`)
	if err != nil {
		t.Fatalf("查询表结构失败: %v", err)
	}
	var tableSQL string
	if !tableRows.Next() {
		tableRows.Close()
		t.Fatal("institution_event_rates 表不存在")
	}
	if err := tableRows.Scan(&tableSQL); err != nil {
		tableRows.Close()
		t.Fatalf("读取表结构失败: %v", err)
	}
	tableRows.Close()
	if !strings.Contains(strings.ToUpper(tableSQL), "CHECK") || !strings.Contains(tableSQL, "10000") {
		t.Fatalf("institution_event_rates 表缺少 CHECK 约束: %s", tableSQL)
	}
	colsRows, err := d.db.QueryContext(ctx, `PRAGMA table_info("institution_event_rates")`)
	if err != nil {
		t.Fatal(err)
	}
	cols := make(map[string]bool)
	for colsRows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt *string
		var pk int
		if err := colsRows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			colsRows.Close()
			t.Fatal(err)
		}
		cols[name] = true
	}
	colsRows.Close()
	for _, col := range []string{"id", "event_id", "institution_id", "commission_rate", "created_by_admin_id", "created_at", "updated_at"} {
		if !cols[col] {
			t.Fatalf("缺少字段 %s: %v", col, cols)
		}
	}

	// 删除
	if err := rateRepo.DeleteByEventInstitution(ctx, eventID, inst.ID); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := rateRepo.FindByEventInstitution(ctx, eventID, inst.ID); err == nil {
		t.Fatal("删除后不应再查到")
	} else {
		requireRateDataReason(t, err, institutionbiz.ErrInstitutionRateNotFound)
	}
	if err := rateRepo.DeleteByEventInstitution(ctx, eventID, inst.ID); err == nil {
		t.Fatal("重复删除应返回不存在")
	} else {
		requireRateDataReason(t, err, institutionbiz.ErrInstitutionRateNotFound)
	}
	// 其他数据不受影响
	if list, err := rateRepo.ListByEvent(ctx, eventID); err != nil || len(list) != 1 {
		t.Fatalf("删除后赛事列表异常: len=%d err=%v", len(list), err)
	}
}
