package data

import (
	"context"
	stderrors "errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
)

func TestInstitutionClaimRepo_PartialUniqueIndexesAndConstraints(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewInstitutionStudentClaimRepo(d)

	eventID := newTestEvent(t, d, "registering")
	otherEventID := newTestEvent(t, d, "registering")
	inst1, inst2 := uuid.New(), uuid.New()
	player1, player2 := uuid.New(), uuid.New()
	acct1 := uuid.New()

	created, err := repo.CreateClaim(ctx, &institutionbiz.InstitutionStudentClaim{
		InstitutionID:      inst1,
		EventID:            eventID,
		PlayerID:           player1,
		NameSnapshot:       "张小雨",
		Status:             institutionbiz.ClaimStatusPending,
		AppliedByAccountID: acct1,
	})
	if err != nil {
		t.Fatalf("创建认领申请失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Status != institutionbiz.ClaimStatusPending ||
		created.NameSnapshot != "张小雨" || created.AppliedByAccountID != acct1 ||
		created.ReviewedByAdminID != nil || created.ReviewedAt != nil || created.RejectReason != nil {
		t.Fatalf("创建结果异常: %+v", created)
	}
	if created.CreatedAt.IsZero() || created.UpdatedAt.IsZero() {
		t.Fatalf("时间戳未填充: %+v", created)
	}

	// pending 唯一约束：(institution_id, event_id, player_id) 且仅 status='pending'
	_, err = repo.CreateClaim(ctx, &institutionbiz.InstitutionStudentClaim{
		InstitutionID: inst1, EventID: eventID, PlayerID: player1,
		NameSnapshot: "张小雨", Status: institutionbiz.ClaimStatusPending, AppliedByAccountID: acct1,
	})
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionClaimAlreadyPending)

	// 其他机构同赛事同选手 pending 允许
	otherInst, err := repo.CreateClaim(ctx, &institutionbiz.InstitutionStudentClaim{
		InstitutionID: inst2, EventID: eventID, PlayerID: player1,
		NameSnapshot: "张小雨", Status: institutionbiz.ClaimStatusPending, AppliedByAccountID: uuid.New(),
	})
	if err != nil {
		t.Fatalf("其他机构 pending 申请应允许: %v", err)
	}
	// 同机构同赛事不同选手允许
	otherPlayer, err := repo.CreateClaim(ctx, &institutionbiz.InstitutionStudentClaim{
		InstitutionID: inst1, EventID: eventID, PlayerID: player2,
		NameSnapshot: "李明", Status: institutionbiz.ClaimStatusPending, AppliedByAccountID: acct1,
	})
	if err != nil {
		t.Fatalf("同机构其他选手申请应允许: %v", err)
	}
	// 同机构不同赛事允许
	if _, err := repo.CreateClaim(ctx, &institutionbiz.InstitutionStudentClaim{
		InstitutionID: inst1, EventID: otherEventID, PlayerID: player1,
		NameSnapshot: "张小雨", Status: institutionbiz.ClaimStatusPending, AppliedByAccountID: acct1,
	}); err != nil {
		t.Fatalf("同机构不同赛事申请应允许: %v", err)
	}

	// 数据库层部分唯一索引真实生效
	now := time.Now().UTC()
	insertSQL := `INSERT INTO institution_student_claims (id, institution_id, event_id, player_id, name_snapshot, status, applied_by_account_id, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	if _, err := d.db.ExecContext(ctx, insertSQL,
		uuid.NewString(), inst1.String(), eventID.String(), player1.String(), "张小雨", "pending", acct1.String(), now, now); err == nil {
		t.Fatal("数据库应拒绝同一 institution+event+player 的第二个 pending 申请")
	}
	// 非 pending 记录不参与部分唯一，允许与 pending 共存
	nonPendingID := uuid.NewString()
	if _, err := d.db.ExecContext(ctx, insertSQL,
		nonPendingID, inst1.String(), eventID.String(), player1.String(), "张小雨", "canceled", acct1.String(), now, now); err != nil {
		t.Fatalf("非 pending 记录应允许与 pending 共存: %v", err)
	}
	if _, err := d.db.ExecContext(ctx, `DELETE FROM institution_student_claims WHERE id = ?`, nonPendingID); err != nil {
		t.Fatalf("清理探针记录失败: %v", err)
	}
	// CHECK 状态枚举
	if _, err := d.db.ExecContext(ctx, insertSQL,
		uuid.NewString(), inst2.String(), otherEventID.String(), player2.String(), "李明", "bogus", acct1.String(), now, now); err == nil {
		t.Fatal("CHECK 约束应拒绝非法状态")
	}

	// 取消后可再次提交 pending
	cancelAt := now.Add(time.Minute).Truncate(time.Microsecond)
	canceled, err := repo.CancelClaim(ctx, created.ID, inst1, cancelAt)
	if err != nil {
		t.Fatalf("取消申请失败: %v", err)
	}
	if canceled.Status != institutionbiz.ClaimStatusCanceled || !canceled.UpdatedAt.Equal(cancelAt) {
		t.Fatalf("取消结果异常: %+v", canceled)
	}
	if _, err := repo.CreateClaim(ctx, &institutionbiz.InstitutionStudentClaim{
		InstitutionID: inst1, EventID: eventID, PlayerID: player1,
		NameSnapshot: "张小雨", Status: institutionbiz.ClaimStatusPending, AppliedByAccountID: acct1,
	}); err != nil {
		t.Fatalf("取消后重新提交 pending 应允许: %v", err)
	}

	// 列表：按机构/状态/赛事过滤与分页
	byInst, err := repo.ListByInstitution(ctx, inst1, institutionbiz.ClaimStatusPending, &eventID, 10, 0)
	if err != nil {
		t.Fatalf("ListByInstitution 失败: %v", err)
	}
	if len(byInst) != 2 { // 张小雨重新提交 + 李明
		t.Fatalf("ListByInstitution 期望 2 条，实际=%d: %+v", len(byInst), byInst)
	}
	for _, it := range byInst {
		if it.InstitutionID != inst1 || it.EventID != eventID || it.Status != institutionbiz.ClaimStatusPending {
			t.Fatalf("ListByInstitution 过滤异常: %+v", it)
		}
	}
	page1, err := repo.ListByInstitution(ctx, inst1, "", nil, 1, 0)
	if err != nil || len(page1) != 1 {
		t.Fatalf("ListByInstitution 分页异常: len=%d err=%v", len(page1), err)
	}
	page2, err := repo.ListByInstitution(ctx, inst1, "", nil, 1, 1)
	if err != nil || len(page2) != 1 || page2[0].ID == page1[0].ID {
		t.Fatalf("ListByInstitution 第二页异常: %+v err=%v", page2, err)
	}

	// 后台列表 AIP 过滤/排序
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("institution_id", filtering.TypeString),
	)
	if err != nil {
		t.Fatal(err)
	}
	filter, err := filtering.ParseFilterString(`status = "pending" AND institution_id = "`+inst2.String()+`"`, declarations)
	if err != nil {
		t.Fatal(err)
	}
	var orderBy ordering.OrderBy
	if err := orderBy.UnmarshalString("created_at asc"); err != nil {
		t.Fatal(err)
	}
	list, err := repo.ListClaims(ctx, biz.ListFilter(filter), biz.ListOrderBy(orderBy), biz.ListLimit(10), biz.ListOffset(0))
	if err != nil {
		t.Fatalf("ListClaims 失败: %v", err)
	}
	if len(list) != 1 || list[0].ID != otherInst.ID {
		t.Fatalf("ListClaims 过滤结果异常: %+v", list)
	}

	// 表结构、列、部分唯一索引与三个普通索引
	rows, err := d.db.QueryContext(ctx, `SELECT name, sql FROM sqlite_master WHERE type = 'index' AND tbl_name = 'institution_student_claims'`)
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
	uniqueSQL, ok := indexes["uq_claims_pending"]
	if !ok {
		t.Fatalf("缺少部分唯一索引 uq_claims_pending: %v", indexes)
	}
	upper := strings.ToUpper(uniqueSQL)
	if !strings.Contains(upper, "UNIQUE") || !strings.Contains(upper, "INSTITUTION_ID") ||
		!strings.Contains(upper, "EVENT_ID") || !strings.Contains(upper, "PLAYER_ID") ||
		!strings.Contains(upper, "STATUS = 'PENDING'") {
		t.Fatalf("部分唯一索引定义异常: %s", uniqueSQL)
	}
	eventIdx, ok := indexes["idx_institution_student_claims_event_status"]
	if !ok || !strings.Contains(strings.ToLower(eventIdx), "event_id") || !strings.Contains(strings.ToLower(eventIdx), "status") {
		t.Fatalf("缺少 (event_id, status) 索引: %v", indexes)
	}
	instIdx, ok := indexes["idx_institution_student_claims_institution_status"]
	if !ok || !strings.Contains(strings.ToLower(instIdx), "institution_id") || !strings.Contains(strings.ToLower(instIdx), "status") {
		t.Fatalf("缺少 (institution_id, status) 索引: %v", indexes)
	}
	if _, ok := indexes["idx_institution_student_claims_player"]; !ok {
		t.Fatalf("缺少 (player_id) 索引: %v", indexes)
	}

	colRows, err := d.db.QueryContext(ctx, `PRAGMA table_info("institution_student_claims")`)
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
		"id", "institution_id", "event_id", "player_id", "name_snapshot", "status",
		"applied_by_account_id", "reviewed_by_admin_id", "reviewed_at", "reject_reason",
		"created_at", "updated_at",
	} {
		if !cols[col] {
			t.Fatalf("institution_student_claims 缺少列 %s: %v", col, cols)
		}
	}
	_ = otherPlayer
}

func TestInstitutionClaimRepo_ReviewTransitionsAndTxRollback(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	repo := NewInstitutionStudentClaimRepo(d)
	attrRepo := NewAttributionRepo(d)

	eventID := newTestEvent(t, d, "registering")
	instID := uuid.New()
	playerID := uuid.New()
	acctID := uuid.New()
	adminID := uuid.New()

	newPending := func() *institutionbiz.InstitutionStudentClaim {
		t.Helper()
		c, err := repo.CreateClaim(ctx, &institutionbiz.InstitutionStudentClaim{
			InstitutionID: instID, EventID: eventID, PlayerID: playerID,
			NameSnapshot: "张小雨", Status: institutionbiz.ClaimStatusPending, AppliedByAccountID: acctID,
		})
		if err != nil {
			t.Fatalf("创建申请失败: %v", err)
		}
		return c
	}

	// 审批通过
	c1 := newPending()
	reviewAt := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	approved, err := repo.ApproveClaim(ctx, c1.ID, &adminID, reviewAt)
	if err != nil {
		t.Fatalf("审批通过失败: %v", err)
	}
	if approved.Status != institutionbiz.ClaimStatusApproved || approved.ReviewedByAdminID == nil ||
		*approved.ReviewedByAdminID != adminID || approved.ReviewedAt == nil ||
		!approved.ReviewedAt.Equal(reviewAt) || approved.RejectReason != nil {
		t.Fatalf("审批结果异常: %+v", approved)
	}
	// 非 pending 不可再次审核/取消/驳回
	_, err = repo.ApproveClaim(ctx, c1.ID, &adminID, reviewAt)
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionClaimNotPending)
	_, err = repo.CancelClaim(ctx, c1.ID, instID, reviewAt)
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionClaimNotPending)
	_, err = repo.RejectClaim(ctx, c1.ID, &adminID, reviewAt, "x")
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionClaimNotPending)
	// 不存在的申请
	_, err = repo.ApproveClaim(ctx, uuid.New(), &adminID, reviewAt)
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionClaimNotFound)
	_, err = repo.RejectClaim(ctx, uuid.New(), &adminID, reviewAt, "x")
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionClaimNotFound)
	_, err = repo.CancelClaim(ctx, uuid.New(), instID, reviewAt)
	requireInstitutionDataReason(t, err, institutionbiz.ErrInstitutionClaimNotFound)

	// 驳回
	c2 := newPending()
	rejected, err := repo.RejectClaim(ctx, c2.ID, &adminID, reviewAt, "资料不符")
	if err != nil {
		t.Fatalf("驳回失败: %v", err)
	}
	if rejected.Status != institutionbiz.ClaimStatusRejected || rejected.ReviewedByAdminID == nil ||
		*rejected.ReviewedByAdminID != adminID || rejected.ReviewedAt == nil ||
		rejected.RejectReason == nil || *rejected.RejectReason != "资料不符" {
		t.Fatalf("驳回结果异常: %+v", rejected)
	}

	// 事务回滚：回调内更新 claim 并写归属后返回错误，两者都应回滚
	c3 := newPending()
	sentinel := stderrors.New("backfill failed")
	err = repo.RunInTx(ctx, func(txCtx context.Context) error {
		if _, err := repo.ApproveClaim(txCtx, c3.ID, &adminID, reviewAt); err != nil {
			return err
		}
		if _, err := attrRepo.CreateAttribution(txCtx, &institutionbiz.EventStudentInstitution{
			EventID: eventID, PlayerID: playerID, InstitutionID: instID,
			Source: institutionbiz.SourceClaimApproved, ClaimID: &c3.ID,
			Status: institutionbiz.StatusAttributionActive, CreatedByAdminID: &adminID,
		}); err != nil {
			return err
		}
		return sentinel
	})
	if !stderrors.Is(err, sentinel) {
		t.Fatalf("期望事务返回哨兵错误，实际=%v", err)
	}
	rolledBack, err := repo.FindByID(ctx, c3.ID)
	if err != nil || rolledBack.Status != institutionbiz.ClaimStatusPending ||
		rolledBack.ReviewedByAdminID != nil || rolledBack.ReviewedAt != nil {
		t.Fatalf("事务回滚后 claim 应保持 pending: %+v err=%v", rolledBack, err)
	}
	if _, err := attrRepo.FindActive(ctx, eventID, playerID); err == nil {
		t.Fatal("事务回滚后归属不应存在")
	} else {
		requireInstitutionDataReason(t, err, institutionbiz.ErrAttributionNotFound)
	}

	// 事务提交：claim 审批与归属写入同时持久化
	var committedAttr *institutionbiz.EventStudentInstitution
	err = repo.RunInTx(ctx, func(txCtx context.Context) error {
		if _, err := repo.ApproveClaim(txCtx, c3.ID, &adminID, reviewAt); err != nil {
			return err
		}
		attr, err := attrRepo.CreateAttribution(txCtx, &institutionbiz.EventStudentInstitution{
			EventID: eventID, PlayerID: playerID, InstitutionID: instID,
			Source: institutionbiz.SourceClaimApproved, ClaimID: &c3.ID,
			Status: institutionbiz.StatusAttributionActive, CreatedByAdminID: &adminID,
		})
		if err != nil {
			return err
		}
		committedAttr = attr
		return nil
	})
	if err != nil {
		t.Fatalf("事务提交失败: %v", err)
	}
	afterCommit, err := repo.FindByID(ctx, c3.ID)
	if err != nil || afterCommit.Status != institutionbiz.ClaimStatusApproved {
		t.Fatalf("事务提交后 claim 状态异常: %+v err=%v", afterCommit, err)
	}
	active, err := attrRepo.FindActive(ctx, eventID, playerID)
	if err != nil || active.ID != committedAttr.ID || active.Source != institutionbiz.SourceClaimApproved ||
		active.ClaimID == nil || *active.ClaimID != c3.ID {
		t.Fatalf("事务提交后归属异常: %+v err=%v", active, err)
	}
}
