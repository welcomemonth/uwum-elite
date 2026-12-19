package data

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminbiz "github.com/welcomemonth/uwum-elite/internal/biz/admin"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
)

func requireSystemDataReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func TestAdminRepo_V6Fields(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewAdminRepo(d)

	created, err := repo.CreateAdmin(ctx, &adminbiz.Admin{
		Username: "cs01", Name: "客服小李", PasswordHash: "hash-1", Role: adminbiz.RoleCS, Status: adminbiz.StatusActive,
	})
	if err != nil || created.ID == uuid.Nil || created.Username != "cs01" || created.Name != "客服小李" || created.Role != adminbiz.RoleCS {
		t.Fatalf("创建管理员失败: %+v err=%v", created, err)
	}
	// 用户名唯一
	_, err = repo.CreateAdmin(ctx, &adminbiz.Admin{Username: "cs01", PasswordHash: "h", Role: adminbiz.RoleCS, Status: adminbiz.StatusActive})
	requireSystemDataReason(t, err, errors.Reason(adminbiz.ErrAdminUsernameExists))

	got, err := repo.FindByUsername(ctx, "cs01")
	if err != nil || got.ID != created.ID || got.PasswordHash != "hash-1" {
		t.Fatalf("按用户名查询异常: %+v err=%v", got, err)
	}
	if _, err := repo.FindByUsername(ctx, "missing"); errors.Reason(err) != errors.Reason(adminbiz.ErrAdminNotFound) {
		t.Fatalf("不存在应返回 ErrAdminNotFound: %v", err)
	}
	// 更新最近登录
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := repo.UpdateLastLogin(ctx, created.ID, now); err != nil {
		t.Fatalf("更新最近登录失败: %v", err)
	}
	got, _ = repo.FindByID(ctx, created.ID)
	if got.LastLoginAt == nil || !got.LastLoginAt.Equal(now) {
		t.Fatalf("last_login_at 未更新: %v", got.LastLoginAt)
	}
	// 更新角色/状态/密码/姓名
	updated, err := repo.UpdateAdmin(ctx, &adminbiz.Admin{
		ID: created.ID, Username: "cs01", Name: "客服主管", Role: adminbiz.RoleAdmin, Status: adminbiz.StatusDisabled, PasswordHash: "hash-2",
	})
	if err != nil || updated.Role != adminbiz.RoleAdmin || updated.Status != adminbiz.StatusDisabled || updated.PasswordHash != "hash-2" || updated.Name != "客服主管" {
		t.Fatalf("更新管理员异常: %+v err=%v", updated, err)
	}
	// 删除 = 停用
	if err := repo.DeleteAdmin(ctx, created.ID); err != nil {
		t.Fatalf("停用管理员失败: %v", err)
	}
	got, _ = repo.FindByID(ctx, created.ID)
	if got.Status != adminbiz.StatusDisabled {
		t.Fatalf("删除后应 disabled: %+v", got)
	}
	if err := repo.DeleteAdmin(ctx, uuid.New()); errors.Reason(err) != errors.Reason(adminbiz.ErrAdminNotFound) {
		t.Fatalf("停用不存在管理员应返回 ErrAdminNotFound: %v", err)
	}
	list, err := repo.ListAdmins(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("管理员列表异常: %+v err=%v", list, err)
	}
}

func TestSystemRepo_SettingsAndAdminLogs(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	adminRepo := NewAdminRepo(d)
	auditRepo := NewAuditRepo(d)
	settingRepo := NewSettingRepo(d)

	admin1, err := adminRepo.CreateAdmin(ctx, &adminbiz.Admin{
		Username: "admin", Name: "管理员甲", PasswordHash: "h1", Role: adminbiz.RoleSuperAdmin, Status: adminbiz.StatusActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	admin2, err := adminRepo.CreateAdmin(ctx, &adminbiz.Admin{
		Username: "cs02", PasswordHash: "h2", Role: adminbiz.RoleCS, Status: adminbiz.StatusActive,
	})
	if err != nil {
		t.Fatal(err)
	}

	// settings：主键列名为 key，upsert 保留 created_at
	got, err := settingRepo.FindSetting(ctx, "announcement")
	if err != nil || got != nil {
		t.Fatalf("不存在的配置应返回 nil: %+v err=%v", got, err)
	}
	t1 := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	first, err := settingRepo.SaveSetting(ctx, "announcement", `{"text":"第一版"}`, t1)
	if err != nil || first.Key != "announcement" || first.Value != `{"text":"第一版"}` || first.CreatedAt == nil || first.UpdatedAt == nil {
		t.Fatalf("保存配置失败: %+v err=%v", first, err)
	}
	t2 := t1.Add(time.Minute)
	second, err := settingRepo.SaveSetting(ctx, "announcement", `{"text":"第二版"}`, t2)
	if err != nil || second.Value != `{"text":"第二版"}` || !second.CreatedAt.Equal(*first.CreatedAt) || !second.UpdatedAt.After(*first.UpdatedAt) {
		t.Fatalf("更新配置异常: %+v err=%v", second, err)
	}
	got, err = settingRepo.FindSetting(ctx, "announcement")
	if err != nil || got.Value != `{"text":"第二版"}` {
		t.Fatalf("读取配置异常: %+v err=%v", got, err)
	}
	// settings 主键列必须是 key
	rows, err := d.db.QueryContext(ctx, `PRAGMA table_info("settings")`)
	if err != nil {
		t.Fatal(err)
	}
	var pkCols []string
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		if pk == 1 {
			pkCols = append(pkCols, name)
		}
	}
	rows.Close()
	if len(pkCols) != 1 || pkCols[0] != "key" {
		t.Fatalf("settings 主键列应为 key，实际=%v", pkCols)
	}

	// 操作日志：admin_name 回填（name 空时回退 username），并支持筛选
	log1, err := auditRepo.CreateAdminLog(ctx, &systembiz.AdminLog{
		AdminID: &admin1.ID, Action: "admin.content.update", TargetType: strPtr("settings"), TargetID: strPtr("announcement"), Detail: strPtr(`{"key":"announcement"}`),
	})
	if err != nil || log1.ID == uuid.Nil || log1.CreatedAt.IsZero() {
		t.Fatalf("创建日志失败: %+v err=%v", log1, err)
	}
	log2, err := auditRepo.CreateAdminLog(ctx, &systembiz.AdminLog{
		AdminID: &admin2.ID, Action: "admin.cs_ticket.create", TargetType: strPtr("cs_ticket"), TargetID: strPtr("t-1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	// 系统动作 admin_id 为空
	log3, err := auditRepo.CreateAdminLog(ctx, &systembiz.AdminLog{Action: "system.job", TargetType: strPtr("job"), TargetID: strPtr("j-1")})
	if err != nil {
		t.Fatal(err)
	}
	all, err := auditRepo.ListAdminLogs(ctx, &systembiz.ListLogsQuery{Limit: 10})
	if err != nil || len(all) != 3 {
		t.Fatalf("日志列表异常: %+v err=%v", all, err)
	}
	byID := make(map[uuid.UUID]*systembiz.AdminLog)
	for _, l := range all {
		byID[l.ID] = l
	}
	if byID[log1.ID].AdminName != "管理员甲" {
		t.Fatalf("admin_name 应取真实姓名: %+v", byID[log1.ID])
	}
	if byID[log2.ID].AdminName != "cs02" {
		t.Fatalf("admin_name 空时应回退 username: %+v", byID[log2.ID])
	}
	if byID[log3.ID].AdminID != nil || byID[log3.ID].AdminName != "" {
		t.Fatalf("系统动作 admin 字段异常: %+v", byID[log3.ID])
	}
	filtered, err := auditRepo.ListAdminLogs(ctx, &systembiz.ListLogsQuery{AdminID: &admin1.ID, Action: "admin.content.update", TargetType: "settings", TargetID: "announcement", Limit: 10})
	if err != nil || len(filtered) != 1 || filtered[0].ID != log1.ID {
		t.Fatalf("日志筛选异常: %+v err=%v", filtered, err)
	}
	page, err := auditRepo.ListAdminLogs(ctx, &systembiz.ListLogsQuery{Limit: 1, Offset: 1})
	if err != nil || len(page) != 1 {
		t.Fatalf("日志分页异常: %+v err=%v", page, err)
	}
}

func TestSystemRepo_CSTickets(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	adminRepo := NewAdminRepo(d)
	ticketRepo := NewCSTicketRepo(d)
	admin, err := adminRepo.CreateAdmin(ctx, &adminbiz.Admin{
		Username: "cs03", Name: "客服小王", PasswordHash: "h", Role: adminbiz.RoleCS, Status: adminbiz.StatusActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	orderID := uuid.New()
	regID := uuid.New()
	created, err := ticketRepo.CreateCSTicket(ctx, &systembiz.CSTicket{
		Type: "refund", UserName: strPtr("张小雨"), Phone: "13812345678",
		Content: "要求退款", RelatedOrderID: &orderID, RelatedRegistrationID: &regID,
		Status: systembiz.StatusPending, CreatedByAdminID: &admin.ID,
	})
	if err != nil || created.ID == uuid.Nil || created.CreatedByName != "客服小王" {
		t.Fatalf("创建工单失败: %+v err=%v", created, err)
	}
	got, err := ticketRepo.FindCSTicketByID(ctx, created.ID)
	if err != nil || got.Phone != "13812345678" || got.RelatedOrderID == nil || *got.RelatedOrderID != orderID ||
		got.RelatedRegistrationID == nil || *got.RelatedRegistrationID != regID || got.CreatedByName != "客服小王" {
		t.Fatalf("工单详情异常: %+v err=%v", got, err)
	}
	if _, err := ticketRepo.FindCSTicketByID(ctx, uuid.New()); errors.Reason(err) != errors.Reason(systembiz.ErrCSTicketNotFound) {
		t.Fatalf("不存在工单应返回 ErrCSTicketNotFound: %v", err)
	}
	updated, err := ticketRepo.UpdateCSTicket(ctx, &systembiz.CSTicket{
		ID: created.ID, Status: systembiz.StatusProcessing, Remark: strPtr("已联系"),
	})
	if err != nil || updated.Status != systembiz.StatusProcessing || updated.Remark == nil || *updated.Remark != "已联系" || updated.CreatedByName != "客服小王" {
		t.Fatalf("更新工单异常: %+v err=%v", updated, err)
	}
	list, err := ticketRepo.ListCSTickets(ctx, &systembiz.ListCSTicketsQuery{Status: "processing", Type: "refund", CreatedByAdminID: &admin.ID, Limit: 10})
	if err != nil || len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("工单筛选异常: %+v err=%v", list, err)
	}
	none, err := ticketRepo.ListCSTickets(ctx, &systembiz.ListCSTicketsQuery{Status: "done", Limit: 10})
	if err != nil || len(none) != 0 {
		t.Fatalf("状态筛选异常: %+v err=%v", none, err)
	}
	if _, err := ticketRepo.UpdateCSTicket(ctx, &systembiz.CSTicket{ID: uuid.New(), Status: "done"}); errors.Reason(err) != errors.Reason(systembiz.ErrCSTicketNotFound) {
		t.Fatalf("更新不存在工单应返回 ErrCSTicketNotFound: %v", err)
	}
}
