package institution

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
)

// 机构状态枚举。
const (
	StatusPending  = "pending"
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

// 返点比例常量（万分比）。
const (
	DefaultCommissionRate = 1000
	MaxCommissionRate     = 10000
)

const (
	maxInstitutionNameRunes = 100
	maxShortNameRunes       = 50
	maxContactNameRunes     = 50
	maxContactPhoneRunes    = 32
)

// 推荐码格式：2-32 位大写字母、数字、下划线或连字符，首字符为字母或数字。
var referralCodePattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_-]{1,31}$`)

// Institution 是机构实体领域模型（DO），不依赖 proto 与存储结构。
type Institution struct {
	ID             uuid.UUID
	Name           string
	ShortName      *string
	ContactName    *string
	ContactPhone   *string
	ReferralCode   *string
	CommissionRate int
	Status         string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// IsActive 判断机构是否为 active 状态；仅 active 可参与归属与提现。
func (i *Institution) IsActive() bool {
	return i != nil && i.Status == StatusActive
}

// CanParticipateAttribution 判断机构是否可参与赛事×选手归属。
func (i *Institution) CanParticipateAttribution() bool {
	return i.IsActive()
}

// CanWithdraw 判断机构是否可发起提现。
func (i *Institution) CanWithdraw() bool {
	return i.IsActive()
}

// EnsureActive 在机构非 active 时返回 ErrInstitutionNotActive。
func (i *Institution) EnsureActive() error {
	if !i.IsActive() {
		return ErrInstitutionNotActive
	}
	return nil
}

// InstitutionRepo 是机构实体的持久化接口，由 data 层实现。
type InstitutionRepo interface {
	FindByID(context.Context, uuid.UUID) (*Institution, error)
	FindByReferralCode(context.Context, string) (*Institution, error)
	ListInstitutions(context.Context, ...biz.ListOption) ([]*Institution, error)
	CreateInstitution(context.Context, *Institution) (*Institution, error)
	UpdateInstitution(context.Context, *Institution) (*Institution, error)
	UpdateInstitutionStatus(context.Context, uuid.UUID, string, time.Time) (*Institution, error)
}

// InstitutionUsecase 负责机构实体校验、状态流转与推荐码解析。
type InstitutionUsecase struct {
	repo InstitutionRepo
}

// NewInstitutionUsecase 创建机构用例。
func NewInstitutionUsecase(repo InstitutionRepo) *InstitutionUsecase {
	return &InstitutionUsecase{repo: repo}
}

// CreateInstitution 创建机构实体：校验字段、归一化推荐码，初始状态固定为 pending。
func (uc *InstitutionUsecase) CreateInstitution(ctx context.Context, in *Institution) (*Institution, error) {
	if err := validateInstitution(in); err != nil {
		return nil, err
	}
	in.ID = uuid.Nil
	in.Status = StatusPending
	in.CreatedAt = time.Time{}
	in.UpdatedAt = time.Time{}
	return uc.repo.CreateInstitution(ctx, in)
}

// UpdateInstitution 编辑机构基础信息与返点比例；不允许通过该接口修改状态。
func (uc *InstitutionUsecase) UpdateInstitution(ctx context.Context, in *Institution) (*Institution, error) {
	if in == nil {
		return nil, ErrInvalidInstitutionParameter
	}
	if in.ID == uuid.Nil {
		return nil, ErrInvalidInstitutionID
	}
	if err := validateInstitution(in); err != nil {
		return nil, err
	}
	return uc.repo.UpdateInstitution(ctx, in)
}

// UpdateInstitutionStatus 执行机构状态流转。
// pending -> active/disabled；active -> disabled；disabled -> pending（重新启用需再次审核）。
func (uc *InstitutionUsecase) UpdateInstitutionStatus(ctx context.Context, id uuid.UUID, status string) (*Institution, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionID
	}
	target := strings.TrimSpace(status)
	if !ValidStatus(target) {
		return nil, ErrInvalidInstitutionStatus
	}
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !CanTransitionStatus(current.Status, target) {
		return nil, ErrInvalidInstitutionStatus
	}
	// 目标状态与当前一致时幂等返回
	if current.Status == target {
		return current, nil
	}
	return uc.repo.UpdateInstitutionStatus(ctx, id, target, time.Now().UTC())
}

// GetInstitution 按 ID 查询机构详情。
func (uc *InstitutionUsecase) GetInstitution(ctx context.Context, id uuid.UUID) (*Institution, error) {
	if id == uuid.Nil {
		return nil, ErrInvalidInstitutionID
	}
	return uc.repo.FindByID(ctx, id)
}

// GetByReferralCode 按推荐码查询机构（不限制状态，供后台查看）。
func (uc *InstitutionUsecase) GetByReferralCode(ctx context.Context, rawCode string) (*Institution, error) {
	code, err := normalizeRequiredReferralCode(rawCode)
	if err != nil {
		return nil, err
	}
	return uc.repo.FindByReferralCode(ctx, code)
}

// ResolveReferralCode 解析推荐码用于报名归属：仅 active 机构可被解析返回。
func (uc *InstitutionUsecase) ResolveReferralCode(ctx context.Context, rawCode string) (*Institution, error) {
	in, err := uc.GetByReferralCode(ctx, rawCode)
	if err != nil {
		return nil, err
	}
	if err := in.EnsureActive(); err != nil {
		return nil, err
	}
	return in, nil
}

// ListInstitutions 按 ListOption 查询机构列表。
func (uc *InstitutionUsecase) ListInstitutions(ctx context.Context, opts ...biz.ListOption) ([]*Institution, error) {
	return uc.repo.ListInstitutions(ctx, opts...)
}

// EnsureInstitutionActive 校验机构处于 active 状态，用于机构业务接口前的状态拦截。
func (uc *InstitutionUsecase) EnsureInstitutionActive(ctx context.Context, id uuid.UUID) (*Institution, error) {
	return ensureInstitutionActive(ctx, uc.repo, id)
}

// ValidStatus 判断状态值是否属于合法枚举。
func ValidStatus(status string) bool {
	switch status {
	case StatusPending, StatusActive, StatusDisabled:
		return true
	default:
		return false
	}
}

// CanTransitionStatus 判断机构状态流转是否允许；同状态视为幂等允许。
func CanTransitionStatus(from, to string) bool {
	if !ValidStatus(from) || !ValidStatus(to) {
		return false
	}
	if from == to {
		return true
	}
	switch from {
	case StatusPending:
		return to == StatusActive || to == StatusDisabled
	case StatusActive:
		return to == StatusDisabled
	case StatusDisabled:
		// 停用后重新启用必须回到 pending 重新审核
		return to == StatusPending
	default:
		return false
	}
}

// validateInstitution 校验并归一化机构字段。
func validateInstitution(in *Institution) error {
	if in == nil {
		return invalidInstitutionParam("机构信息不能为空")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return invalidInstitutionParam("机构名称不能为空")
	}
	if utf8.RuneCountInString(in.Name) > maxInstitutionNameRunes {
		return invalidInstitutionParam("机构名称不能超过 100 字")
	}
	in.ShortName = conv.TrimStringPtr(in.ShortName)
	if in.ShortName != nil && utf8.RuneCountInString(*in.ShortName) > maxShortNameRunes {
		return invalidInstitutionParam("机构简称不能超过 50 字")
	}
	in.ContactName = conv.TrimStringPtr(in.ContactName)
	if in.ContactName != nil && utf8.RuneCountInString(*in.ContactName) > maxContactNameRunes {
		return invalidInstitutionParam("联系人不能超过 50 字")
	}
	in.ContactPhone = conv.TrimStringPtr(in.ContactPhone)
	if in.ContactPhone != nil && utf8.RuneCountInString(*in.ContactPhone) > maxContactPhoneRunes {
		return invalidInstitutionParam("联系电话不能超过 32 字")
	}
	code, err := normalizeReferralCode(in.ReferralCode)
	if err != nil {
		return err
	}
	in.ReferralCode = code
	if in.CommissionRate < 0 || in.CommissionRate > MaxCommissionRate {
		return invalidInstitutionParam("返点比例必须在 0-10000 之间")
	}
	return nil
}

// normalizeReferralCode 归一化可选推荐码：去空白转大写；空值返回 nil。
func normalizeReferralCode(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	code := strings.ToUpper(strings.TrimSpace(*raw))
	if code == "" {
		return nil, nil
	}
	if !referralCodePattern.MatchString(code) {
		return nil, invalidInstitutionParam("推荐码格式不合法（2-32 位字母、数字、下划线或连字符）")
	}
	return &code, nil
}

// normalizeRequiredReferralCode 归一化必填推荐码。
func normalizeRequiredReferralCode(raw string) (string, error) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if code == "" {
		return "", invalidInstitutionParam("推荐码不能为空")
	}
	if !referralCodePattern.MatchString(code) {
		return "", invalidInstitutionParam("推荐码格式不合法（2-32 位字母、数字、下划线或连字符）")
	}
	return code, nil
}
