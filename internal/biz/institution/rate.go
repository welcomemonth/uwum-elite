package institution

import (
	"context"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// institutionRateTargetType 是写入 admin_logs 的返点比例目标类型。
const institutionRateTargetType = "institution_event_rate"

// InstitutionEventRate 是赛事专属返点比例领域模型（DO），不依赖 proto 与存储结构。
// 同一 (EventID, InstitutionID) 唯一；设置后覆盖机构的默认返点比例。
type InstitutionEventRate struct {
	ID               uuid.UUID
	EventID          uuid.UUID
	InstitutionID    uuid.UUID
	CommissionRate   int
	CreatedByAdminID *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// InstitutionRateRepo 是赛事专属返点比例的持久化接口，由 data 层实现。
type InstitutionRateRepo interface {
	// FindByEventInstitution 按赛事×机构查询专属比例，不存在返回 ErrInstitutionRateNotFound。
	FindByEventInstitution(ctx context.Context, eventID, institutionID uuid.UUID) (*InstitutionEventRate, error)
	// ListByEvent 查询某赛事下全部专属比例。
	ListByEvent(ctx context.Context, eventID uuid.UUID) ([]*InstitutionEventRate, error)
	// ListByInstitution 查询某机构下全部赛事专属比例。
	ListByInstitution(ctx context.Context, institutionID uuid.UUID) ([]*InstitutionEventRate, error)
	// Upsert 按 (event_id, institution_id) 新增或更新；更新时保留 id 与 created_at，
	// 当 CreatedByAdminID 非空时同步更新操作管理员。
	Upsert(ctx context.Context, rate *InstitutionEventRate) (*InstitutionEventRate, error)
	// DeleteByEventInstitution 删除指定赛事×机构的专属比例，不存在返回 ErrInstitutionRateNotFound。
	DeleteByEventInstitution(ctx context.Context, eventID, institutionID uuid.UUID) error
}

// InstitutionRateUsecase 负责赛事专属返点比例的校验、维护与优先级解析。
type InstitutionRateUsecase struct {
	rates        InstitutionRateRepo
	institutions InstitutionRepo
	events       eventbiz.EventRepo
	recorder     audit.Recorder
}

// NewInstitutionRateUsecase 创建赛事专属返点比例用例。
// events 为空时跳过赛事存在性校验（仅供无赛事依赖的测试场景）。
func NewInstitutionRateUsecase(
	rates InstitutionRateRepo,
	institutions InstitutionRepo,
	events eventbiz.EventRepo,
	recorder audit.Recorder,
) *InstitutionRateUsecase {
	return &InstitutionRateUsecase{
		rates:        rates,
		institutions: institutions,
		events:       events,
		recorder:     recorder,
	}
}

// SetRate 按 (event, institution) upsert 赛事专属返点比例。
// 比例范围 0-10000；赛事与机构必须存在；操作管理员取自上下文并写入审计日志。
func (uc *InstitutionRateUsecase) SetRate(ctx context.Context, eventID, institutionID uuid.UUID, commissionRate int) (*InstitutionEventRate, error) {
	if err := validateEventRateIDs(eventID, institutionID); err != nil {
		return nil, err
	}
	if err := validateEventRateValue(commissionRate); err != nil {
		return nil, err
	}
	if err := uc.ensureEventExists(ctx, eventID); err != nil {
		return nil, err
	}
	if _, err := uc.institutions.FindByID(ctx, institutionID); err != nil {
		return nil, err
	}

	var before *InstitutionEventRate
	current, err := uc.rates.FindByEventInstitution(ctx, eventID, institutionID)
	switch {
	case err == nil:
		before = current
	case errors.Is(err, ErrInstitutionRateNotFound):
	default:
		return nil, err
	}

	saved, err := uc.rates.Upsert(ctx, &InstitutionEventRate{
		EventID:          eventID,
		InstitutionID:    institutionID,
		CommissionRate:   commissionRate,
		CreatedByAdminID: audit.AdminID(ctx),
	})
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx,
		audit.ActionInstitutionRateSet, institutionRateTargetType, saved.ID.String(),
		audit.Change(institutionRateAuditView(before), institutionRateAuditView(saved)),
	))
	return saved, nil
}

// GetRate 查询单个赛事×机构专属比例。
func (uc *InstitutionRateUsecase) GetRate(ctx context.Context, eventID, institutionID uuid.UUID) (*InstitutionEventRate, error) {
	if err := validateEventRateIDs(eventID, institutionID); err != nil {
		return nil, err
	}
	return uc.rates.FindByEventInstitution(ctx, eventID, institutionID)
}

// ListRatesByEvent 查询某赛事下的全部机构专属比例。
func (uc *InstitutionRateUsecase) ListRatesByEvent(ctx context.Context, eventID uuid.UUID) ([]*InstitutionEventRate, error) {
	if eventID == uuid.Nil {
		return nil, invalidRateParam("赛事 ID 不合法")
	}
	if err := uc.ensureEventExists(ctx, eventID); err != nil {
		return nil, err
	}
	return uc.rates.ListByEvent(ctx, eventID)
}

// ListRatesByInstitution 查询某机构下的全部赛事专属比例。
func (uc *InstitutionRateUsecase) ListRatesByInstitution(ctx context.Context, institutionID uuid.UUID) ([]*InstitutionEventRate, error) {
	if institutionID == uuid.Nil {
		return nil, invalidRateParam("机构 ID 不合法")
	}
	if _, err := uc.institutions.FindByID(ctx, institutionID); err != nil {
		return nil, err
	}
	return uc.rates.ListByInstitution(ctx, institutionID)
}

// DeleteRate 删除指定赛事×机构的专属比例，并记录删除前后审计快照。
func (uc *InstitutionRateUsecase) DeleteRate(ctx context.Context, eventID, institutionID uuid.UUID) error {
	if err := validateEventRateIDs(eventID, institutionID); err != nil {
		return err
	}
	existing, err := uc.rates.FindByEventInstitution(ctx, eventID, institutionID)
	if err != nil {
		return err
	}
	if err := uc.rates.DeleteByEventInstitution(ctx, eventID, institutionID); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx,
		audit.ActionInstitutionRateDelete, institutionRateTargetType, existing.ID.String(),
		audit.Change(institutionRateAuditView(existing), nil),
	))
	return nil
}

// ResolveCommissionRate 解析赛事×机构的最终返点比例（万分比），供佣金计提使用。
//
// 优先级：institution_event_rates > institutions.commission_rate。
//   - 若存在赛事专属比例（包括 0），直接返回该比例；
//   - 否则回退返回机构默认 commission_rate；
//   - 机构不存在时返回 ErrInstitutionNotFound。
//
// 约定：解析本身不校验赛事存在性与机构状态（由调用方在归属/计提流程中保证）；
// eventID/institutionID 必须为非空 UUID，否则返回 ErrInvalidInstitutionRateParameter。
func (uc *InstitutionRateUsecase) ResolveCommissionRate(ctx context.Context, eventID, institutionID uuid.UUID) (int, error) {
	if eventID == uuid.Nil || institutionID == uuid.Nil {
		return 0, invalidRateParam("赛事 ID 与机构 ID 不能为空")
	}
	rate, err := uc.rates.FindByEventInstitution(ctx, eventID, institutionID)
	if err == nil {
		return rate.CommissionRate, nil
	}
	if !errors.Is(err, ErrInstitutionRateNotFound) {
		return 0, err
	}
	inst, err := uc.institutions.FindByID(ctx, institutionID)
	if err != nil {
		return 0, err
	}
	return inst.CommissionRate, nil
}

// ensureEventExists 在已注入赛事仓储时校验赛事存在。
func (uc *InstitutionRateUsecase) ensureEventExists(ctx context.Context, eventID uuid.UUID) error {
	if uc.events == nil {
		return nil
	}
	_, err := uc.events.FindByID(ctx, eventID)
	return err
}

// validateEventRateIDs 校验赛事与机构 ID 均为非空 UUID。
func validateEventRateIDs(eventID, institutionID uuid.UUID) error {
	if eventID == uuid.Nil {
		return invalidRateParam("赛事 ID 不合法")
	}
	if institutionID == uuid.Nil {
		return invalidRateParam("机构 ID 不合法")
	}
	return nil
}

// validateEventRateValue 校验返点比例在 0-10000 万分比范围内。
func validateEventRateValue(rate int) error {
	if rate < 0 || rate > MaxCommissionRate {
		return invalidRateParam("返点比例必须在 0-10000 之间")
	}
	return nil
}

// institutionRateAuditView 提取写入审计日志的赛事专属比例摘要字段。
// r 为空时返回 untyped nil，保证 JSON 序列化为 null 且测试可直接判空。
func institutionRateAuditView(r *InstitutionEventRate) any {
	if r == nil {
		return nil
	}
	var createdBy any
	if r.CreatedByAdminID != nil {
		createdBy = r.CreatedByAdminID.String()
	}
	return map[string]any{
		"id":                  r.ID.String(),
		"event_id":            r.EventID.String(),
		"institution_id":      r.InstitutionID.String(),
		"commission_rate":     r.CommissionRate,
		"created_by_admin_id": createdBy,
	}
}
