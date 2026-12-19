package addon

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// 字段长度上限（按字符数计算）。
const (
	maxNameLength    = 40
	maxSummaryLength = 100
	maxDetailLength  = 1000
)

// AddOnService 是增值服务目录项的领域模型。
type AddOnService struct {
	ID        uuid.UUID
	Name      string
	Price     int64
	Summary   string
	Detail    string
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// AddOnServiceRepo 是增值服务目录的持久化接口，由 data 层实现。
type AddOnServiceRepo interface {
	FindByID(context.Context, uuid.UUID) (*AddOnService, error)
	ListAddOnServices(context.Context, ...biz.ListOption) ([]*AddOnService, error)
	CreateAddOnService(context.Context, *AddOnService) (*AddOnService, error)
	UpdateAddOnService(context.Context, *AddOnService) (*AddOnService, error)
	DeleteAddOnService(context.Context, uuid.UUID) error
}

// AddOnServiceUsecase 负责增值服务目录的业务规则。
type AddOnServiceUsecase struct {
	repo     AddOnServiceRepo
	recorder audit.Recorder
}

// NewAddOnServiceUsecase 创建增值服务用例。
func NewAddOnServiceUsecase(repo AddOnServiceRepo, recorder audit.Recorder) *AddOnServiceUsecase {
	return &AddOnServiceUsecase{repo: repo, recorder: recorder}
}

// addonAuditView 提取增值服务审计摘要。
func addonAuditView(s *AddOnService) map[string]any {
	return map[string]any{"name": s.Name, "price": s.Price, "enabled": s.Enabled, "summary": s.Summary}
}

// ListAddOnServices 按给定的过滤、排序、分页条件查询增值服务列表。
func (uc *AddOnServiceUsecase) ListAddOnServices(ctx context.Context, opts ...biz.ListOption) ([]*AddOnService, error) {
	return uc.repo.ListAddOnServices(ctx, opts...)
}

// GetAddOnService 按 ID 查询增值服务。
func (uc *AddOnServiceUsecase) GetAddOnService(ctx context.Context, id uuid.UUID) (*AddOnService, error) {
	return uc.repo.FindByID(ctx, id)
}

// CreateAddOnService 创建增值服务目录项。
func (uc *AddOnServiceUsecase) CreateAddOnService(ctx context.Context, s *AddOnService) (*AddOnService, error) {
	if err := validateAddOnService(s); err != nil {
		return nil, err
	}
	created, err := uc.repo.CreateAddOnService(ctx, s)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAddOnCreate, "addon", created.ID.String(),
		audit.Change(nil, addonAuditView(created))))
	return created, nil
}

// UpdateAddOnService 更新增值服务目录项；创建时间保持不变。
func (uc *AddOnServiceUsecase) UpdateAddOnService(ctx context.Context, s *AddOnService) (*AddOnService, error) {
	current, err := uc.repo.FindByID(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	if err := validateAddOnService(s); err != nil {
		return nil, err
	}
	s.CreatedAt = current.CreatedAt
	updated, err := uc.repo.UpdateAddOnService(ctx, s)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAddOnUpdate, "addon", updated.ID.String(),
		audit.Change(addonAuditView(current), addonAuditView(updated))))
	return updated, nil
}

// DeleteAddOnService 删除增值服务目录项（历史订单明细保存名称/单价快照，不受影响）。
func (uc *AddOnServiceUsecase) DeleteAddOnService(ctx context.Context, id uuid.UUID) error {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if err := uc.repo.DeleteAddOnService(ctx, id); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionAddOnDelete, "addon", id.String(),
		audit.Change(addonAuditView(current), nil)))
	return nil
}

// validateAddOnService 校验并归一化增值服务字段。
func validateAddOnService(s *AddOnService) error {
	if s == nil {
		return invalidAddOnParam("增值服务信息不能为空")
	}
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		return invalidAddOnParam("增值服务名称不能为空")
	}
	if utf8.RuneCountInString(s.Name) > maxNameLength {
		return invalidAddOnParam("增值服务名称不能超过 %d 个字符", maxNameLength)
	}
	if s.Price < 0 {
		return invalidAddOnParam("单价不能为负数")
	}
	if utf8.RuneCountInString(s.Summary) > maxSummaryLength {
		return invalidAddOnParam("摘要不能超过 %d 个字符", maxSummaryLength)
	}
	if utf8.RuneCountInString(s.Detail) > maxDetailLength {
		return invalidAddOnParam("详情不能超过 %d 个字符", maxDetailLength)
	}
	return nil
}
