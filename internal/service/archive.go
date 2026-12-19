package service

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	httpk "github.com/go-kratos/kratos/v3/transport/http"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/filestore"
)

// MaterialArchiveService 提供赛事媒体归档 zip 下载的传输层适配器。
// 仅 admin / super_admin 可调用，流式打包不落整包，并写 admin_logs。
type MaterialArchiveService struct {
	uc    *materialbiz.MaterialArchiveUsecase
	audit *systembiz.AuditUsecase
}

// NewMaterialArchiveService 构造赛事媒体归档服务。
func NewMaterialArchiveService(uc *materialbiz.MaterialArchiveUsecase, audit *systembiz.AuditUsecase) *MaterialArchiveService {
	return &MaterialArchiveService{uc: uc, audit: audit}
}

// ArchiveEventMaterialsHTTP 处理 GET /v1/events/{event_id}/materials/archive。
// Query 参数：player_nos（逗号分隔选手编号）、include_canceled（bool，默认 false）。
func (s *MaterialArchiveService) ArchiveEventMaterialsHTTP(ctx httpk.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	eventID, err := parseEventID(ctx.Vars().Get("event_id"))
	if err != nil {
		return err
	}
	q := ctx.Query()
	includeCanceled := false
	if raw := strings.TrimSpace(q.Get("include_canceled")); raw != "" {
		v, err := parseBool(raw)
		if err != nil {
			return registrationServiceParamError("include_canceled 必须是布尔值")
		}
		includeCanceled = v
	}
	playerNos := make([]string, 0)
	seen := make(map[string]struct{})
	for _, part := range strings.Split(q.Get("player_nos"), ",") {
		no := strings.TrimSpace(part)
		if no == "" {
			continue
		}
		if _, dup := seen[no]; dup {
			continue
		}
		seen[no] = struct{}{}
		playerNos = append(playerNos, no)
	}

	reqCtx := ctx.Request().Context()
	plan, err := s.uc.BuildArchive(reqCtx, &materialbiz.ArchiveQuery{
		EventID:         eventID,
		PlayerNos:       playerNos,
		IncludeCanceled: includeCanceled,
	})
	if err != nil {
		return err
	}

	w := ctx.Response()
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="materials_%s_%s.zip"`,
		eventID.String(), time.Now().Format("20060102_150405")))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)

	zw := zip.NewWriter(w)
	root := materialbiz.UploadDir()
	addedFiles := 0
	addedPlayers := make(map[string]struct{})
	for _, entry := range plan.Entries {
		full, err := filestore.SafeJoin(root, entry.RelativePath)
		if err != nil {
			slog.WarnContext(reqCtx, "归档文件路径不合法，已跳过", "path", entry.RelativePath)
			continue
		}
		f, err := os.Open(full)
		if err != nil {
			// 已清理或缺失的文件跳过，不影响其余归档
			continue
		}
		info, statErr := f.Stat()
		if statErr != nil || info.IsDir() {
			_ = f.Close()
			continue
		}
		header := &zip.FileHeader{
			Name:     entry.ZipPath,
			Method:   zip.Deflate,
			Modified: info.ModTime(),
		}
		// 强制设置 UTF-8 文件名标志（0x800），中文目录/文件名在解压端不乱码
		header.Flags |= 0x800
		header.SetMode(0o644)
		writer, createErr := zw.CreateHeader(header)
		if createErr != nil {
			_ = f.Close()
			slog.WarnContext(reqCtx, "写入 zip 条目标头失败", "error", createErr)
			break
		}
		if _, copyErr := io.Copy(writer, f); copyErr != nil {
			_ = f.Close()
			slog.WarnContext(reqCtx, "写入 zip 条目内容失败", "error", copyErr)
			break
		}
		_ = f.Close()
		addedFiles++
		if dir := path.Dir(entry.ZipPath); dir != "" && dir != "." {
			addedPlayers[dir] = struct{}{}
		}
	}
	if closeErr := zw.Close(); closeErr != nil {
		slog.WarnContext(reqCtx, "关闭 zip 输出失败", "error", closeErr)
	}

	s.recordArchiveAudit(reqCtx, eventID.String(), map[string]any{
		"event_id":         eventID.String(),
		"players":          len(addedPlayers),
		"files":            addedFiles,
		"planned_files":    plan.FileCount,
		"include_canceled": includeCanceled,
		"player_nos":       playerNos,
	})
	return nil
}

// parseBool 解析布尔查询参数。
func parseBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "t", "yes":
		return true, nil
	case "0", "false", "f", "no":
		return false, nil
	default:
		return false, fmt.Errorf("invalid bool: %q", raw)
	}
}

// recordArchiveAudit 记录归档导出操作日志；审计失败仅告警，不影响下载结果。
func (s *MaterialArchiveService) recordArchiveAudit(ctx context.Context, eventID string, detail map[string]any) {
	if s == nil || s.audit == nil {
		return
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		slog.WarnContext(ctx, "归档审计日志序列化失败", "error", err)
		return
	}
	detailStr := string(raw)
	tt := "event"
	tid := eventID
	if _, err := s.audit.Record(ctx, &systembiz.AdminLog{
		AdminID:    auth.AdminID(ctx),
		Action:     systembiz.ActionMaterialsArchive,
		TargetType: &tt,
		TargetID:   &tid,
		Detail:     &detailStr,
	}); err != nil {
		slog.WarnContext(ctx, "记录归档操作日志失败", "error", err)
	}
}
