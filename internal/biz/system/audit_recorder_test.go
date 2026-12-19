package system

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

type failingAuditRepo struct {
	fakeSystemRepo
}

func (r *failingAuditRepo) CreateAdminLog(context.Context, *AdminLog) (*AdminLog, error) {
	return nil, errors.New("db down: 13812345678")
}

func TestAuditRecorder_WritesSanitizedEntryWithContextAdmin(t *testing.T) {
	repo := newFakeSystemRepo()
	rec := NewAuditRecorder(NewAuditUsecase(repo), nil)
	adminID := uuid.New()
	ctx := auth.NewContext(context.Background(), &auth.Auth{UserID: adminID, Access: auth.AccessAdmin})

	err := audit.Record(ctx, rec, audit.Entry{
		Action: audit.ActionSeasonCreate, TargetType: "season", TargetID: "s-1",
		Detail: audit.Change(nil, map[string]any{"name": "2027", "phone": "13812345678", "password": "secret"}),
	})
	if err != nil {
		t.Fatalf("记录审计失败: %v", err)
	}
	if len(repo.logs) != 1 {
		t.Fatalf("应写入 1 条日志，实际=%d", len(repo.logs))
	}
	log := repo.logs[0]
	if log.AdminID == nil || *log.AdminID != adminID {
		t.Fatalf("admin_id 应取上下文管理员: %+v", log)
	}
	if log.Action != audit.ActionSeasonCreate || log.TargetType == nil || *log.TargetType != "season" ||
		log.TargetID == nil || *log.TargetID != "s-1" || log.Detail == nil {
		t.Fatalf("日志字段异常: %+v", log)
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(*log.Detail), &detail); err != nil {
		t.Fatalf("detail 不是合法 JSON: %v", err)
	}
	if strings.Contains(*log.Detail, "13812345678") || strings.Contains(*log.Detail, "secret") {
		t.Fatalf("detail 含未脱敏敏感字段: %s", *log.Detail)
	}
	if strings.Contains(*log.Detail, "138****5678") == false {
		t.Fatalf("detail 应保留脱敏手机号: %s", *log.Detail)
	}
}

func TestAuditRecorder_SystemEntryAllowsNilAdminAndLogsFailure(t *testing.T) {
	repo := newFakeSystemRepo()
	rec := NewAuditRecorder(NewAuditUsecase(repo), nil)
	if err := audit.Record(context.Background(), rec, audit.Entry{
		Action: audit.ActionAdminLogin, TargetType: "admin",
		Detail: map[string]any{"username": "ghost", "success": false},
	}); err != nil {
		t.Fatalf("系统动作记录失败: %v", err)
	}
	if len(repo.logs) != 1 || repo.logs[0].AdminID != nil {
		t.Fatalf("系统动作 admin_id 应为空: %+v", repo.logs)
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	failing := &failingAuditRepo{fakeSystemRepo: fakeSystemRepo{logs: make([]*AdminLog, 0)}}
	rec = NewAuditRecorder(NewAuditUsecase(failing), logger)
	err := audit.Record(context.Background(), rec, audit.Entry{Action: audit.ActionSeasonCreate})
	if err == nil {
		t.Fatal("仓储失败时应返回错误")
	}
	out := buf.String()
	if !strings.Contains(out, "admin.log_failed") {
		t.Fatalf("应输出 admin.log_failed 告警: %s", out)
	}
	if strings.Contains(out, "13812345678") {
		t.Fatalf("告警日志未脱敏: %s", out)
	}
}
