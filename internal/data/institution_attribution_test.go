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

func requireAttributionDataReason(t *testing.T, err error, want error) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 reason=%s，实际为 nil", errors.Reason(want))
	}
	if got, expected := errors.Reason(err), errors.Reason(want); got != expected {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", expected, got, err)
	}
}

func TestAttributionRepo_PartialUniqueRevokeAndChange(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewAttributionRepo(d)

	eventID := newTestEvent(t, d, "registering")
	otherEventID := newTestEvent(t, d, "draft")
	playerID := uuid.New()
	otherPlayerID := uuid.New()
	inst1, inst2 := uuid.New(), uuid.New()
	adminID := uuid.New()

	// 创建 active 归属
	a1, err := repo.CreateAttribution(ctx, &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: playerID, InstitutionID: inst1,
		Source: institutionbiz.SourceAdmin, Status: institutionbiz.StatusAttributionActive,
		CreatedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("创建归属失败: %v", err)
	}
	if a1.ID == uuid.Nil || a1.Status != institutionbiz.StatusAttributionActive ||
		a1.CreatedByAdminID == nil || *a1.CreatedByAdminID != adminID {
		t.Fatalf("创建结果异常: %+v", a1)
	}
	if a1.CreatedAt.IsZero() || a1.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未填充: %+v", a1)
	}

	// 同一赛事×选手再创建 active -> 领域冲突
	_, err = repo.CreateAttribution(ctx, &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: playerID, InstitutionID: inst2,
		Source: institutionbiz.SourceAdmin, Status: institutionbiz.StatusAttributionActive,
	})
	requireAttributionDataReason(t, err, institutionbiz.ErrAttributionAlreadyActive)

	// 不同赛事同一选手允许 active
	aOtherEvent, err := repo.CreateAttribution(ctx, &institutionbiz.EventStudentInstitution{
		EventID: otherEventID, PlayerID: playerID, InstitutionID: inst2,
		Source: institutionbiz.SourceSelfSelected, Status: institutionbiz.StatusAttributionActive,
	})
	if err != nil {
		t.Fatalf("跨赛事归属应允许: %v", err)
	}

	// 数据库层部分唯一索引真实生效
	now := time.Now().UTC()
	if _, err := d.db.ExecContext(ctx,
		`INSERT INTO event_student_institutions (id, event_id, player_id, institution_id, source, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		uuid.NewString(), eventID.String(), playerID.String(), inst2.String(), "admin", "active", now, now); err == nil {
		t.Fatal("数据库应拒绝同一 event+player 的第二个 active 归属")
	}
	// 确认失败原因是部分唯一约束而非其它约束：同 event+player 的 revoked 记录允许共存
	revokedProbeID := uuid.NewString()
	if _, err := d.db.ExecContext(ctx,
		`INSERT INTO event_student_institutions (id, event_id, player_id, institution_id, source, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		revokedProbeID, eventID.String(), playerID.String(), inst2.String(), "admin", "revoked", now, now); err != nil {
		t.Fatalf("同一 event+player 的 revoked 记录应允许共存: %v", err)
	}
	if _, err := d.db.ExecContext(ctx, `DELETE FROM event_student_institutions WHERE id = ?`, revokedProbeID); err != nil {
		t.Fatalf("清理探针记录失败: %v", err)
	}

	// 查找当前 active 归属
	active, err := repo.FindActive(ctx, eventID, playerID)
	if err != nil || active.ID != a1.ID {
		t.Fatalf("FindActive 异常: %+v err=%v", active, err)
	}
	if _, err := repo.FindActive(ctx, eventID, uuid.New()); err == nil {
		t.Fatal("无 active 归属应返回 ErrAttributionNotFound")
	} else {
		requireAttributionDataReason(t, err, institutionbiz.ErrAttributionNotFound)
	}

	// 撤销：留痕 revoked_at/revoke_reason，原归属字段保持不变
	revokedAt := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	revoked, err := repo.RevokeAttribution(ctx, a1.ID, revokedAt, "重复录入")
	if err != nil {
		t.Fatalf("撤销归属失败: %v", err)
	}
	if revoked.Status != institutionbiz.StatusAttributionRevoked || revoked.RevokedAt == nil ||
		!revoked.RevokedAt.Equal(revokedAt) || revoked.RevokeReason == nil || *revoked.RevokeReason != "重复录入" {
		t.Fatalf("撤销留痕异常: %+v", revoked)
	}
	if revoked.InstitutionID != inst1 || revoked.Source != institutionbiz.SourceAdmin ||
		!revoked.CreatedAt.Equal(a1.CreatedAt) {
		t.Fatalf("撤销改写了历史归属字段: %+v", revoked)
	}
	_, err = repo.RevokeAttribution(ctx, a1.ID, revokedAt, "再次撤销")
	requireAttributionDataReason(t, err, institutionbiz.ErrAttributionAlreadyRevoked)
	_, err = repo.RevokeAttribution(ctx, uuid.New(), revokedAt, "不存在")
	requireAttributionDataReason(t, err, institutionbiz.ErrAttributionNotFound)

	// 撤销后可重新创建 active
	a2, err := repo.CreateAttribution(ctx, &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: playerID, InstitutionID: inst2,
		Source: institutionbiz.SourceAdmin, Status: institutionbiz.StatusAttributionActive,
		CreatedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("撤销后重新创建 active 失败: %v", err)
	}

	// 多条 revoked 记录允许共存（部分唯一只约束 active）
	if _, err := repo.CreateAttribution(ctx, &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: otherPlayerID, InstitutionID: inst1,
		Source: institutionbiz.SourceAdmin, Status: institutionbiz.StatusAttributionActive,
	}); err != nil {
		t.Fatalf("创建另一选手归属失败: %v", err)
	}
	if _, err := repo.RevokeAttribution(ctx, uuid.New(), revokedAt, "x"); err == nil {
		t.Fatal("撤销不存在归属应失败")
	}

	// 换机构：事务内撤销旧归属 + 新建归属
	changeAt := time.Now().UTC().Add(2 * time.Minute).Truncate(time.Microsecond)
	a3, err := repo.ChangeAttribution(ctx, a2.ID, changeAt, "家长申请换机构", &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: playerID, InstitutionID: inst1,
		Source: institutionbiz.SourceAdmin, Status: institutionbiz.StatusAttributionActive,
		CreatedByAdminID: &adminID,
	})
	if err != nil {
		t.Fatalf("换机构失败: %v", err)
	}
	if a3.ID == a2.ID || a3.InstitutionID != inst1 || a3.Status != institutionbiz.StatusAttributionActive {
		t.Fatalf("换机构新归属异常: %+v", a3)
	}
	old, err := repo.FindByID(ctx, a2.ID)
	if err != nil {
		t.Fatalf("查询旧归属失败: %v", err)
	}
	if old.Status != institutionbiz.StatusAttributionRevoked || old.RevokedAt == nil ||
		!old.RevokedAt.Equal(changeAt) || old.RevokeReason == nil || *old.RevokeReason != "家长申请换机构" {
		t.Fatalf("换机构旧归属撤销留痕异常: %+v", old)
	}
	if old.InstitutionID != inst2 || old.Source != institutionbiz.SourceAdmin {
		t.Fatalf("换机构改写了旧归属历史字段: %+v", old)
	}
	active, err = repo.FindActive(ctx, eventID, playerID)
	if err != nil || active.ID != a3.ID {
		t.Fatalf("换机构后 active 异常: %+v err=%v", active, err)
	}

	// 换机构事务回滚：新记录字段非法时旧归属保持 active
	_, err = repo.ChangeAttribution(ctx, a3.ID, changeAt.Add(time.Minute), "回滚测试", &institutionbiz.EventStudentInstitution{
		EventID: eventID, PlayerID: playerID, InstitutionID: inst2,
		Source: "bogus", Status: institutionbiz.StatusAttributionActive,
	})
	if err == nil {
		t.Fatal("非法 source 应被字段校验拒绝")
	}
	stillActive, err := repo.FindByID(ctx, a3.ID)
	if err != nil || stillActive.Status != institutionbiz.StatusAttributionActive || stillActive.RevokedAt != nil {
		t.Fatalf("换机构失败应回滚旧归属状态: %+v err=%v", stillActive, err)
	}

	// 历史列表与按赛事/机构列表
	history, err := repo.ListHistory(ctx, eventID, playerID)
	if err != nil {
		t.Fatalf("ListHistory 失败: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("历史记录应为 3 条，实际=%d: %+v", len(history), history)
	}
	byEvent, err := repo.ListByEvent(ctx, eventID)
	if err != nil || len(byEvent) != 4 {
		t.Fatalf("ListByEvent 异常: len=%d err=%v", len(byEvent), err)
	}
	otherEventPtr := otherEventID
	byInst, err := repo.ListByInstitution(ctx, inst2, &otherEventPtr)
	if err != nil || len(byInst) != 1 || byInst[0].ID != aOtherEvent.ID {
		t.Fatalf("ListByInstitution 异常: %+v err=%v", byInst, err)
	}

	// 数据库表结构、列与索引（含部分唯一 WHERE 条件）校验
	rows, err := d.db.QueryContext(ctx, `SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = 'event_student_institutions'`)
	if err != nil {
		t.Fatalf("查询索引失败: %v", err)
	}
	defer rows.Close()
	indexes := map[string]string{}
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
	uniqueSQL, ok := indexes["uq_event_student_institution_active"]
	if !ok {
		t.Fatalf("缺少部分唯一索引 uq_event_student_institution_active: %v", indexes)
	}
	upperUnique := strings.ToUpper(uniqueSQL)
	if !strings.Contains(upperUnique, "UNIQUE") || !strings.Contains(upperUnique, "EVENT_ID") ||
		!strings.Contains(upperUnique, "PLAYER_ID") || !strings.Contains(upperUnique, "STATUS = 'ACTIVE'") {
		t.Fatalf("部分唯一索引定义异常: %s", uniqueSQL)
	}
	instIdx, ok := indexes["idx_event_student_institutions_institution_event"]
	if !ok || !strings.Contains(strings.ToLower(instIdx), "institution_id") || !strings.Contains(strings.ToLower(instIdx), "event_id") {
		t.Fatalf("缺少 (institution_id, event_id) 索引: %v", indexes)
	}
	if _, ok := indexes["idx_event_student_institutions_player"]; !ok {
		t.Fatalf("缺少 (player_id) 索引: %v", indexes)
	}

	colRows, err := d.db.QueryContext(ctx, `PRAGMA table_info("event_student_institutions")`)
	if err != nil {
		t.Fatalf("查询表列失败: %v", err)
	}
	defer colRows.Close()
	cols := map[string]bool{}
	for colRows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt *string
		if err := colRows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			t.Fatal(err)
		}
		cols[name] = true
	}
	for _, col := range []string{
		"id", "event_id", "player_id", "institution_id", "source", "claim_id", "status",
		"created_by_user_id", "created_by_admin_id", "revoked_at", "revoke_reason", "created_at", "updated_at",
	} {
		if !cols[col] {
			t.Fatalf("event_student_institutions 缺少列 %s: %v", col, cols)
		}
	}
}
