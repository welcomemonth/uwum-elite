package waitlist

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

// 候补状态枚举，与数据库及接口层的 lowercase 字符串保持一致。
const (
	StatusWaiting   WaitlistStatus = "waiting"
	StatusNotified  WaitlistStatus = "notified"
	StatusConverted WaitlistStatus = "converted"
	StatusGivenUp   WaitlistStatus = "given_up"
	StatusRemoved   WaitlistStatus = "removed"
)

// WaitlistStatus 是候补记录状态。
type WaitlistStatus string

// Waitlist 是候补队列领域模型。
type Waitlist struct {
	ID                      uuid.UUID
	EventID                 uuid.UUID
	GroupID                 uuid.UUID
	UserID                  *uuid.UUID
	PlayerID                *uuid.UUID
	DanceType               string
	Name                    string
	Institution             *string
	Phone                   string
	Status                  WaitlistStatus
	PositionNo              int
	ConvertedRegistrationID *uuid.UUID
	NotifiedAt              *time.Time
	HandledAt               *time.Time
	CreatedAt               time.Time
	UpdatedAt               time.Time
}

// WaitlistRepo 是候补队列的持久化接口，由 data 层实现。
type WaitlistRepo interface {
	FindByID(context.Context, uuid.UUID) (*Waitlist, error)
	ListWaitlists(context.Context, ...biz.ListOption) ([]*Waitlist, error)
	// CreateWaitlist 原子分配队列序号并写入候补记录。
	CreateWaitlist(context.Context, *Waitlist) (*Waitlist, error)
	UpdateWaitlist(context.Context, *Waitlist) (*Waitlist, error)
}

// WaitlistUsecase 负责候补队列的业务规则与状态流转。
type WaitlistUsecase struct {
	repo          WaitlistRepo
	events        eventbiz.EventRepo
	groups        eventbiz.EventGroupRepo
	players       playerbiz.PlayerRepo
	registrations regbiz.RegistrationRepo
}

// NewWaitlistUsecase 创建候补用例。
func NewWaitlistUsecase(
	repo WaitlistRepo,
	events eventbiz.EventRepo,
	groups eventbiz.EventGroupRepo,
	players playerbiz.PlayerRepo,
	registrations regbiz.RegistrationRepo,
) *WaitlistUsecase {
	return &WaitlistUsecase{
		repo:          repo,
		events:        events,
		groups:        groups,
		players:       players,
		registrations: registrations,
	}
}

// ListWaitlists 按给定的过滤、排序、分页条件查询候补列表。
func (uc *WaitlistUsecase) ListWaitlists(ctx context.Context, opts ...biz.ListOption) ([]*Waitlist, error) {
	return uc.repo.ListWaitlists(ctx, opts...)
}

// GetWaitlist 按 ID 查询候补记录。
func (uc *WaitlistUsecase) GetWaitlist(ctx context.Context, id uuid.UUID) (*Waitlist, error) {
	return uc.repo.FindByID(ctx, id)
}

// CreateWaitlist 创建候补记录：校验赛事、组别与选手，复制舞种快照并固定为 waiting。
// 队列序号由 data 层在同一事务内分配。
func (uc *WaitlistUsecase) CreateWaitlist(ctx context.Context, w *Waitlist) (*Waitlist, error) {
	if w == nil {
		return nil, invalidWaitlistParam("候补信息不能为空")
	}
	if w.EventID == uuid.Nil || w.GroupID == uuid.Nil {
		return nil, invalidWaitlistParam("event_id、group_id 不能为空")
	}
	w.Name = strings.TrimSpace(w.Name)
	w.Phone = strings.TrimSpace(w.Phone)
	if w.Name == "" {
		return nil, invalidWaitlistParam("候补姓名不能为空")
	}
	if w.Phone == "" {
		return nil, invalidWaitlistParam("联系电话不能为空")
	}
	if w.Institution != nil {
		v := strings.TrimSpace(*w.Institution)
		if v == "" {
			w.Institution = nil
		} else {
			w.Institution = &v
		}
	}

	event, err := uc.events.FindByID(ctx, w.EventID)
	if err != nil {
		return nil, err
	}
	if event.Status != eventbiz.EventStatusRegistering {
		return nil, errors.BadRequest(
			eventv1.ErrorReason_INVALID_EVENT_STATUS.String(),
			"赛事当前状态不允许登记候补："+string(event.Status),
		)
	}
	group, err := uc.groups.FindEventGroupByID(ctx, w.GroupID)
	if err != nil {
		return nil, err
	}
	if group.EventID != w.EventID {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	if !group.Enabled {
		return nil, eventbiz.ErrEventGroupDisabled
	}
	if w.PlayerID != nil {
		if _, err := uc.players.FindByID(ctx, *w.PlayerID); err != nil {
			return nil, err
		}
	}

	// 服务端固定字段
	w.DanceType = group.DanceType
	w.Status = StatusWaiting
	w.PositionNo = 0
	w.ConvertedRegistrationID = nil
	w.NotifiedAt = nil
	w.HandledAt = nil
	return uc.repo.CreateWaitlist(ctx, w)
}

// NotifyWaitlist 标记候补已通知（waiting → notified）。
func (uc *WaitlistUsecase) NotifyWaitlist(ctx context.Context, id uuid.UUID) (*Waitlist, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != StatusWaiting {
		return nil, invalidWaitlistStatus("只有等待中的候补可以标记已通知，当前状态：%s", current.Status)
	}
	now := time.Now().UTC()
	current.Status = StatusNotified
	current.NotifiedAt = &now
	return uc.repo.UpdateWaitlist(ctx, current)
}

// RemoveWaitlist 将候补移出队列（waiting/notified → removed）。
func (uc *WaitlistUsecase) RemoveWaitlist(ctx context.Context, id uuid.UUID) (*Waitlist, error) {
	return uc.closeWaitlist(ctx, id, StatusRemoved, "移出队列")
}

// GiveUpWaitlist 将候补标记为放弃（waiting/notified → given_up）。
func (uc *WaitlistUsecase) GiveUpWaitlist(ctx context.Context, id uuid.UUID) (*Waitlist, error) {
	return uc.closeWaitlist(ctx, id, StatusGivenUp, "放弃候补")
}

func (uc *WaitlistUsecase) closeWaitlist(ctx context.Context, id uuid.UUID, target WaitlistStatus, action string) (*Waitlist, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != StatusWaiting && current.Status != StatusNotified {
		return nil, invalidWaitlistStatus("当前状态 %s 不允许%s", current.Status, action)
	}
	now := time.Now().UTC()
	current.Status = target
	current.HandledAt = &now
	return uc.repo.UpdateWaitlist(ctx, current)
}

// ConvertWaitlist 将候补转为正式报名：校验报名单归属、选手与进行中状态后回填 converted_registration_id。
func (uc *WaitlistUsecase) ConvertWaitlist(ctx context.Context, waitlistID, registrationID uuid.UUID) (*Waitlist, error) {
	current, err := uc.repo.FindByID(ctx, waitlistID)
	if err != nil {
		return nil, err
	}
	if current.Status != StatusWaiting && current.Status != StatusNotified {
		return nil, invalidWaitlistStatus("当前状态 %s 不允许转为报名", current.Status)
	}
	reg, err := uc.registrations.FindByID(ctx, registrationID)
	if err != nil {
		return nil, err
	}
	if reg.EventID != current.EventID || reg.GroupID != current.GroupID {
		return nil, invalidWaitlistParam("报名单与本候补不属于同一赛事报名单元")
	}
	if current.PlayerID != nil && reg.PlayerID != *current.PlayerID {
		return nil, invalidWaitlistParam("报名单选手与候补选手不一致")
	}
	if reg.Status != regbiz.StatusPendingPayment && reg.Status != regbiz.StatusActive {
		return nil, invalidWaitlistParam("只有进行中的报名单可以关联候补")
	}
	now := time.Now().UTC()
	current.Status = StatusConverted
	current.ConvertedRegistrationID = &registrationID
	current.HandledAt = &now
	return uc.repo.UpdateWaitlist(ctx, current)
}
