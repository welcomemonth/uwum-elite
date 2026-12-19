package season

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// SeasonStatus 表示赛季状态，取值与数据库及接口层的 lowercase 字符串保持一致。
type SeasonStatus string

const (
	// SeasonStatusUpcoming 未开始
	SeasonStatusUpcoming SeasonStatus = "upcoming"
	// SeasonStatusActive 进行中，同一时间只允许一个
	SeasonStatusActive SeasonStatus = "active"
	// SeasonStatusArchived 已归档，只读
	SeasonStatusArchived SeasonStatus = "archived"
)

// Season 是赛季领域模型，不包含 proto 与存储标签。
type Season struct {
	ID        uuid.UUID
	Name      string
	StartDate *time.Time
	EndDate   *time.Time
	Status    SeasonStatus
	// GroupRules 是系统级组别年龄规则（JSON），只读，由服务端维护。
	GroupRules string
	// ArchivedAt 仅在归档后有值。
	ArchivedAt *time.Time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// SeasonRepo 是赛季的持久化接口，由 data 层实现。
type SeasonRepo interface {
	FindByID(context.Context, uuid.UUID) (*Season, error)
	ListSeasons(context.Context, ...biz.ListOption) ([]*Season, error)
	CreateSeason(context.Context, *Season) (*Season, error)
	UpdateSeason(context.Context, *Season) (*Season, error)
	DeleteSeason(context.Context, uuid.UUID) error
	// ActivateSeason 在一个事务内将当前 active 赛季归档，再把目标赛季置为 active。
	ActivateSeason(context.Context, uuid.UUID, time.Time) (*Season, error)
	// ArchiveSeason 将目标赛季置为 archived 并记录归档时间。
	ArchiveSeason(context.Context, uuid.UUID, time.Time) (*Season, error)
}

// SeasonUsecase 负责赛季的业务规则与状态流转。
type SeasonUsecase struct {
	repo     SeasonRepo
	recorder audit.Recorder
}

// NewSeasonUsecase 创建赛季用例。
func NewSeasonUsecase(repo SeasonRepo, recorder audit.Recorder) *SeasonUsecase {
	return &SeasonUsecase{repo: repo, recorder: recorder}
}

// seasonAuditView 提取写入审计日志的赛季摘要字段。
func seasonAuditView(s *Season) map[string]any {
	return map[string]any{
		"name": s.Name, "start_date": s.StartDate, "end_date": s.EndDate, "status": string(s.Status),
	}
}

// ListSeasons 按给定的过滤、排序、分页条件查询赛季列表。
func (uc *SeasonUsecase) ListSeasons(ctx context.Context, opts ...biz.ListOption) ([]*Season, error) {
	return uc.repo.ListSeasons(ctx, opts...)
}

// GetSeason 按 ID 查询赛季。
func (uc *SeasonUsecase) GetSeason(ctx context.Context, id uuid.UUID) (*Season, error) {
	return uc.repo.FindByID(ctx, id)
}

// CreateSeason 创建赛季。新建赛季固定为 upcoming，归档时间置空。
func (uc *SeasonUsecase) CreateSeason(ctx context.Context, s *Season) (*Season, error) {
	s.Status = SeasonStatusUpcoming
	s.ArchivedAt = nil
	if err := validateSeason(s); err != nil {
		return nil, err
	}
	created, err := uc.repo.CreateSeason(ctx, s)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionSeasonCreate, "season", created.ID.String(),
		audit.Change(nil, seasonAuditView(created))))
	return created, nil
}

// UpdateSeason 更新赛季基础信息。
// 已归档赛季不可编辑；状态、group_rules、归档时间不允许通过更新接口修改。
func (uc *SeasonUsecase) UpdateSeason(ctx context.Context, s *Season) (*Season, error) {
	current, err := uc.repo.FindByID(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	if current.Status == SeasonStatusArchived {
		return nil, invalidSeasonStatus("已归档的赛季不可编辑")
	}
	if err := validateSeason(s); err != nil {
		return nil, err
	}
	// 保护字段从当前记录继承，避免被更新请求覆盖。
	s.Status = current.Status
	s.GroupRules = current.GroupRules
	s.ArchivedAt = current.ArchivedAt
	s.CreatedAt = current.CreatedAt
	updated, err := uc.repo.UpdateSeason(ctx, s)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionSeasonUpdate, "season", updated.ID.String(),
		audit.Change(seasonAuditView(current), seasonAuditView(updated))))
	return updated, nil
}

// ActivateSeason 将 upcoming 赛季置为 active。
// 原先处于 active 的赛季会在 data 层的事务中一并归档，满足「唯一 active」约束。
func (uc *SeasonUsecase) ActivateSeason(ctx context.Context, id uuid.UUID) (*Season, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != SeasonStatusUpcoming {
		return nil, invalidSeasonStatus("只有未开始的赛季可以激活，当前状态：%s", current.Status)
	}
	updated, err := uc.repo.ActivateSeason(ctx, id, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionSeasonActivate, "season", id.String(),
		audit.Change(seasonAuditView(current), seasonAuditView(updated))))
	return updated, nil
}

// ArchiveSeason 将未归档赛季置为 archived。
func (uc *SeasonUsecase) ArchiveSeason(ctx context.Context, id uuid.UUID) (*Season, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status == SeasonStatusArchived {
		return nil, invalidSeasonStatus("赛季已归档")
	}
	updated, err := uc.repo.ArchiveSeason(ctx, id, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionSeasonArchive, "season", id.String(),
		audit.Change(seasonAuditView(current), seasonAuditView(updated))))
	return updated, nil
}

// DeleteSeason 删除赛季。仅允许删除尚未开始的赛季，历史数据（进行中/已归档）必须保留。
func (uc *SeasonUsecase) DeleteSeason(ctx context.Context, id uuid.UUID) error {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if current.Status != SeasonStatusUpcoming {
		return invalidSeasonStatus("只有未开始的赛季可以删除，当前状态：%s", current.Status)
	}
	if err := uc.repo.DeleteSeason(ctx, id); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionSeasonDelete, "season", id.String(),
		audit.Change(seasonAuditView(current), nil)))
	return nil
}

// validateSeason 校验赛季基础字段：名称必填，起止日期同时存在时开始日期不得晚于结束日期。
func validateSeason(s *Season) error {
	if strings.TrimSpace(s.Name) == "" {
		return invalidSeasonParam("赛季名称不能为空")
	}
	if s.StartDate != nil && s.EndDate != nil && s.EndDate.Before(*s.StartDate) {
		return invalidSeasonParam("赛季结束日期不能早于开始日期")
	}
	return nil
}
