package material

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

const (
	defaultMaterialCleanupDelayHours = 72
	defaultMaterialCleanupBatchSize  = 100
)

// MaterialCleanupResult 是一轮赛后媒体清理任务的统计结果。
type MaterialCleanupResult struct {
	Checked   int
	Cleaned   int
	Materials int
	Failed    int
}

// MaterialCleanupRepo 是赛后媒体清理的持久化接口，由 data 层实现。
type MaterialCleanupRepo interface {
	// ListDueMaterialCleanupEvents 查询 finished 且超过延迟时间、尚未清理媒体的赛事。
	ListDueMaterialCleanupEvents(ctx context.Context, finishedBefore time.Time, limit int) ([]*eventbiz.Event, error)
	// MarkMaterialsCleaned 在同一事务内将赛事关联报名单的 registration_materials 非 cleaned 行
	// 置为 cleaned/cleaned_at，并写入 events.materials_cleaned_at；返回清理行数与是否实际更新。
	MarkMaterialsCleaned(ctx context.Context, eventID uuid.UUID, now time.Time) (int, bool, error)
}

// MaterialCleanupUsecase 负责赛事结束后的报名照片/音频清理（保留文本资料与头像）。
type MaterialCleanupUsecase struct {
	repo      MaterialCleanupRepo
	uploadDir string
	recorder  audit.Recorder
}

// NewMaterialCleanupUsecase 创建赛后媒体清理用例；上传根目录读取 UWUM_UPLOAD_DIR（默认 uploads）。
func NewMaterialCleanupUsecase(repo MaterialCleanupRepo, recorder audit.Recorder) *MaterialCleanupUsecase {
	return &MaterialCleanupUsecase{repo: repo, uploadDir: UploadDir(), recorder: recorder}
}

// cleanupDirs 返回需要删除的赛事媒体目录：
//   - {uploadDir}/materials/{event_id}：当前报名资料实际存储路径；
//   - {uploadDir}/{event_id}：兼容旧文档约定的历史路径。
//
// 头像目录 {uploadDir}/avatars/ 与文本资料（registration_forms）不在清理范围内。
func (uc *MaterialCleanupUsecase) cleanupDirs(eventID uuid.UUID) []string {
	id := eventID.String()
	return []string{
		filepath.Join(uc.uploadDir, "materials", id),
		filepath.Join(uc.uploadDir, id),
	}
}

// RunMaterialCleanup 扫描已结束且超过延迟的赛事并清理媒体文件：
//   - 先删除赛事媒体目录（幂等，目录不存在忽略），删除失败则跳过该赛事等待下轮重试；
//   - 再在同一事务内将关联报名单的 registration_materials 非 cleaned 行置 cleaned/cleaned_at，
//     并写 events.materials_cleaned_at 保证幂等；
//   - 写 admin.event.materials_cleaned 审计日志（系统动作，admin_id 为空）。
func (uc *MaterialCleanupUsecase) RunMaterialCleanup(
	ctx context.Context,
	now time.Time,
	delay time.Duration,
	limit int,
) (*MaterialCleanupResult, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if delay <= 0 {
		delay = defaultMaterialCleanupDelayHours * time.Hour
	}
	if limit <= 0 {
		limit = defaultMaterialCleanupBatchSize
	}
	finishedBefore := now.Add(-delay)
	events, err := uc.repo.ListDueMaterialCleanupEvents(ctx, finishedBefore, limit)
	if err != nil {
		return nil, err
	}
	result := &MaterialCleanupResult{}
	logger := slog.Default()
	for _, event := range events {
		if event == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		result.Checked++
		deleteFailed := false
		for _, dir := range uc.cleanupDirs(event.ID) {
			info, statErr := os.Stat(dir)
			if statErr != nil {
				if os.IsNotExist(statErr) {
					continue
				}
				deleteFailed = true
				logger.ErrorContext(ctx, "赛后媒体文件清理失败",
					slog.String("event", "material.cleanup_failed"),
					slog.String("event_id", event.ID.String()),
					slog.String("path", dir),
					slog.String("error", statErr.Error()),
				)
				continue
			}
			if !info.IsDir() {
				continue
			}
			if err := os.RemoveAll(dir); err != nil {
				deleteFailed = true
				logger.ErrorContext(ctx, "赛后媒体文件清理失败",
					slog.String("event", "material.cleanup_failed"),
					slog.String("event_id", event.ID.String()),
					slog.String("path", dir),
					slog.String("error", err.Error()),
				)
			}
		}
		if deleteFailed {
			result.Failed++
			continue
		}
		cleanedMaterials, updated, err := uc.repo.MarkMaterialsCleaned(ctx, event.ID, now)
		if err != nil {
			if errors.Is(err, eventbiz.ErrEventNotFound) {
				continue
			}
			result.Failed++
			logger.ErrorContext(ctx, "赛后媒体清理落库失败",
				slog.String("event", "material.cleanup_failed"),
				slog.String("event_id", event.ID.String()),
				slog.String("error", err.Error()),
			)
			continue
		}
		if !updated {
			continue
		}
		result.Cleaned++
		result.Materials += cleanedMaterials
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventMaterialsCleaned, "event", event.ID.String(),
			audit.Change(nil, map[string]any{
				"event_id":             event.ID.String(),
				"event_name":           event.Name,
				"cleaned_materials":    cleanedMaterials,
				"materials_cleaned_at": now.UTC(),
			})))
	}
	return result, nil
}
