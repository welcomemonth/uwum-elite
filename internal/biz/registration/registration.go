package registration

import (
	"context"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
)

// 报名状态枚举，与数据库及接口层的 lowercase 字符串保持一致。
const (
	StatusPendingPayment RegistrationStatus = "pending_payment"
	StatusActive         RegistrationStatus = "active"
	StatusCanceled       RegistrationStatus = "canceled"
	StatusWithdrawn      RegistrationStatus = "withdrawn"
)

// 报名来源枚举。
const (
	SourceMiniapp = "miniapp"
	SourceManual  = "manual"
)

// RegistrationStatus 是报名单状态。
type RegistrationStatus string

// inFlight 判断报名是否处于进行中（占用名额、受部分唯一约束保护）。
func (s RegistrationStatus) inFlight() bool {
	return s == StatusPendingPayment || s == StatusActive
}

// Registration 是报名单领域模型，只表达参赛关系与状态。
type Registration struct {
	ID               uuid.UUID
	EventID          uuid.UUID
	GroupID          uuid.UUID
	PlayerID         uuid.UUID
	UserID           *uuid.UUID
	Level            string
	DanceType        string
	ContactPhone     *string
	Status           RegistrationStatus
	Source           string
	CreatedByAdminID *uuid.UUID
	SubmittedAt      time.Time
	ConfirmedAt      *time.Time
	CanceledAt       *time.Time
	WithdrawnAt      *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// RegistrationRepo 是报名单的持久化接口，由 data 层实现。
type RegistrationRepo interface {
	FindByID(context.Context, uuid.UUID) (*Registration, error)
	ListRegistrations(context.Context, ...biz.ListOption) ([]*Registration, error)
	// CreateRegistration 在同一事务内原子占用组别名额并写入报名单。
	CreateRegistration(context.Context, *Registration) (*Registration, error)
	// ConfirmRegistration 将报名单由 pending_payment 置为 active。
	ConfirmRegistration(context.Context, uuid.UUID, time.Time) (*Registration, error)
	// CancelRegistration 将报名单取消并释放名额，返回是否释放了名额。
	CancelRegistration(context.Context, uuid.UUID, time.Time) (*Registration, bool, error)
	// WithdrawRegistration 将 active 报名单退赛并释放名额，返回是否释放了名额。
	WithdrawRegistration(context.Context, uuid.UUID, time.Time) (*Registration, bool, error)
}

// RegistrationUsecase 负责报名单的业务规则与状态流转。
type RegistrationUsecase struct {
	repo     RegistrationRepo
	events   eventbiz.EventRepo
	groups   eventbiz.EventGroupRepo
	players  playerbiz.PlayerRepo
	recorder audit.Recorder
}

// NewRegistrationUsecase 创建报名单用例。
func NewRegistrationUsecase(
	repo RegistrationRepo,
	events eventbiz.EventRepo,
	groups eventbiz.EventGroupRepo,
	players playerbiz.PlayerRepo,
	recorder audit.Recorder,
) *RegistrationUsecase {
	return &RegistrationUsecase{repo: repo, events: events, groups: groups, players: players, recorder: recorder}
}

// registrationAuditView 提取报名单审计摘要，联系电话做脱敏处理。
func registrationAuditView(r *Registration) map[string]any {
	phone := ""
	if r.ContactPhone != nil {
		phone = mask.Phone(*r.ContactPhone)
	}
	return map[string]any{
		"event_id": r.EventID.String(), "group_id": r.GroupID.String(), "player_id": r.PlayerID.String(),
		"level": r.Level, "dance_type": r.DanceType, "status": string(r.Status),
		"source": r.Source, "contact_phone_masked": phone,
	}
}

// ListRegistrations 按给定的过滤、排序、分页条件查询报名单列表。
func (uc *RegistrationUsecase) ListRegistrations(ctx context.Context, opts ...biz.ListOption) ([]*Registration, error) {
	return uc.repo.ListRegistrations(ctx, opts...)
}

// GetRegistration 按 ID 查询报名单。
func (uc *RegistrationUsecase) GetRegistration(ctx context.Context, id uuid.UUID) (*Registration, error) {
	return uc.repo.FindByID(ctx, id)
}

// CreateRegistration 创建报名单：校验赛事、组别、选手与名额，写入快照并固定为 pending_payment。
// 名额占用与报名单写入由 data 层在同一事务内完成。
func (uc *RegistrationUsecase) CreateRegistration(ctx context.Context, r *Registration) (*Registration, error) {
	if r == nil {
		return nil, invalidRegistrationParam("报名信息不能为空")
	}
	if r.EventID == uuid.Nil || r.GroupID == uuid.Nil || r.PlayerID == uuid.Nil {
		return nil, invalidRegistrationParam("event_id、group_id、player_id 不能为空")
	}
	if r.Source == "" {
		r.Source = SourceMiniapp
	}
	switch r.Source {
	case SourceMiniapp, SourceManual:
	default:
		return nil, invalidRegistrationParam("报名来源必须是 miniapp、manual 之一")
	}

	event, err := uc.events.FindByID(ctx, r.EventID)
	if err != nil {
		return nil, err
	}
	if event.Status != eventbiz.EventStatusRegistering {
		return nil, errors.BadRequest(
			eventv1.ErrorReason_INVALID_EVENT_STATUS.String(),
			"赛事当前状态不允许报名："+string(event.Status),
		)
	}

	group, err := uc.groups.FindEventGroupByID(ctx, r.GroupID)
	if err != nil {
		return nil, err
	}
	if group.EventID != r.EventID {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	if !group.Enabled {
		return nil, eventbiz.ErrEventGroupDisabled
	}
	if group.Taken >= group.Quota {
		return nil, eventbiz.ErrEventGroupFull
	}

	if _, err := uc.players.FindByID(ctx, r.PlayerID); err != nil {
		return nil, err
	}

	// 快照与初始状态由服务端固定，忽略客户端传入值
	r.Level = group.Level
	r.DanceType = group.DanceType
	r.Status = StatusPendingPayment
	r.SubmittedAt = time.Now().UTC()
	r.ConfirmedAt = nil
	r.CanceledAt = nil
	r.WithdrawnAt = nil
	r.ContactPhone = conv.TrimStringPtr(r.ContactPhone)
	created, err := uc.repo.CreateRegistration(ctx, r)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRegistrationCreate, "registration", created.ID.String(),
		audit.Change(nil, registrationAuditView(created))))
	return created, nil
}

// ConfirmRegistration 将待支付报名确认为已报名。
func (uc *RegistrationUsecase) ConfirmRegistration(ctx context.Context, id uuid.UUID) (*Registration, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != StatusPendingPayment {
		return nil, invalidRegistrationStatus("只有待支付报名可以确认，当前状态：%s", current.Status)
	}
	updated, err := uc.repo.ConfirmRegistration(ctx, id, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRegistrationConfirm, "registration", id.String(),
		audit.Change(registrationAuditView(current), registrationAuditView(updated))))
	return updated, nil
}

// CancelRegistration 取消报名并释放名额；已取消报名幂等返回 released=false。
func (uc *RegistrationUsecase) CancelRegistration(ctx context.Context, id uuid.UUID) (*Registration, bool, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if current.Status == StatusCanceled {
		return current, false, nil
	}
	if current.Status == StatusWithdrawn {
		return nil, false, invalidRegistrationStatus("已退赛的报名不可取消")
	}
	updated, released, err := uc.repo.CancelRegistration(ctx, id, time.Now().UTC())
	if err != nil {
		return nil, false, err
	}
	after := registrationAuditView(updated)
	after["released"] = released
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRegistrationCancel, "registration", id.String(),
		audit.Change(registrationAuditView(current), after)))
	return updated, released, nil
}

// WithdrawRegistration 将已报名退赛并释放名额；已退赛幂等返回 released=false。
func (uc *RegistrationUsecase) WithdrawRegistration(ctx context.Context, id uuid.UUID) (*Registration, bool, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, false, err
	}
	if current.Status == StatusWithdrawn {
		return current, false, nil
	}
	if current.Status != StatusActive {
		return nil, false, invalidRegistrationStatus("只有已报名可以退赛，当前状态：%s", current.Status)
	}
	updated, released, err := uc.repo.WithdrawRegistration(ctx, id, time.Now().UTC())
	if err != nil {
		return nil, false, err
	}
	after := registrationAuditView(updated)
	after["released"] = released
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRegistrationWithdraw, "registration", id.String(),
		audit.Change(registrationAuditView(current), after)))
	return updated, released, nil
}
