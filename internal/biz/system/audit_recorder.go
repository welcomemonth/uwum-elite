package system

import (
	"context"
	"log/slog"
	"strings"

	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

// auditRecorder 将 pkg/audit.Recorder 适配到 AuditUsecase 与 admin_logs 存储。
type auditRecorder struct {
	uc     *AuditUsecase
	logger *slog.Logger
}

// NewAuditRecorder 创建审计记录适配器，供各领域 biz 用例注入。
func NewAuditRecorder(uc *AuditUsecase, logger *slog.Logger) audit.Recorder {
	return &auditRecorder{uc: uc, logger: logger}
}

// Record 序列化 detail（含脱敏）并写入操作日志；失败时按日志规范输出 admin.log_failed 告警。
func (r *auditRecorder) Record(ctx context.Context, entry audit.Entry) error {
	detail, err := audit.EncodeDetail(entry.Detail)
	if err != nil {
		r.warn(ctx, entry, err)
		return err
	}
	adminID := entry.AdminID
	if adminID == nil {
		adminID = auth.AdminID(ctx)
	}
	log := &AdminLog{
		AdminID:   adminID,
		Action:    strings.TrimSpace(entry.Action),
		CreatedAt: entry.CreatedAt,
	}
	if tt := strings.TrimSpace(entry.TargetType); tt != "" {
		log.TargetType = &tt
	}
	if tid := strings.TrimSpace(entry.TargetID); tid != "" {
		log.TargetID = &tid
	}
	if detail != "" {
		log.Detail = &detail
	}
	if _, err := r.uc.Record(ctx, log); err != nil {
		r.warn(ctx, entry, err)
		return err
	}
	return nil
}

// warn 记录脱敏后的审计写入失败告警，不返回错误详情给业务调用方。
func (r *auditRecorder) warn(ctx context.Context, entry audit.Entry, err error) {
	logger := r.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx, "admin.log_failed",
		slog.String("event", "admin.log_failed"),
		slog.String("action", entry.Action),
		slog.String("target_type", entry.TargetType),
		slog.String("target_id", audit.MaskText(entry.TargetID)),
		slog.String("error", audit.MaskText(err.Error())),
	)
}
