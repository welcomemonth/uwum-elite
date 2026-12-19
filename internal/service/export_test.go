package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

type fakeAuditRepo struct {
	logs []*systembiz.AdminLog
	err  error
}

func (r *fakeAuditRepo) CreateAdminLog(_ context.Context, l *systembiz.AdminLog) (*systembiz.AdminLog, error) {
	if r.err != nil {
		return nil, r.err
	}
	cp := *l
	r.logs = append(r.logs, &cp)
	return &cp, nil
}

func (r *fakeAuditRepo) ListAdminLogs(context.Context, *systembiz.ListLogsQuery) ([]*systembiz.AdminLog, error) {
	return nil, nil
}

func TestRecordExportAudit_SuccessAndFailureTolerance(t *testing.T) {
	ctx := auth.NewContext(context.Background(), &auth.Auth{UserID: uuid.New(), Access: auth.AccessAdmin})
	repo := &fakeAuditRepo{}
	svc := &ExportService{audit: systembiz.NewAuditUsecase(repo)}

	svc.recordExportAudit(ctx, systembiz.ActionOrderExport, "order", nil, map[string]any{
		"filter": "status=\"paid\"", "rows": 2,
	})
	if len(repo.logs) != 1 {
		t.Fatalf("应写入 1 条审计日志，实际=%d", len(repo.logs))
	}
	log := repo.logs[0]
	if log.Action != systembiz.ActionOrderExport || log.AdminID == nil || log.Detail == nil {
		t.Fatalf("审计日志内容异常: %+v", log)
	}

	// 审计失败只告警，不应 panic 或阻断导出
	svc.audit = systembiz.NewAuditUsecase(&fakeAuditRepo{err: errors.New("db down")})
	svc.recordExportAudit(ctx, systembiz.ActionMaterialExport, "material", nil, map[string]any{"rows": 1})
}
