package event

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// EventStatus 表示赛事状态，取值与数据库及接口层的 lowercase 字符串保持一致。
type EventStatus string

const (
	EventStatusDraft       EventStatus = "draft"
	EventStatusUnpublished EventStatus = "unpublished"
	EventStatusRegistering EventStatus = "registering"
	EventStatusRegClosed   EventStatus = "reg_closed"
	EventStatusOngoing     EventStatus = "ongoing"
	EventStatusFinished    EventStatus = "finished"
	EventStatusOffline     EventStatus = "offline"
)

// 赛事级别常量，与 events.level 保持一致。
const (
	EventLevelGradeA = "grade_a"
	EventLevelSuper  = "super"
	EventLevelFinal  = "final"
)

// Event 是赛事领域模型，不包含 proto 与存储标签。
type Event struct {
	ID         uuid.UUID
	SeasonID   uuid.UUID
	Name       string
	Level      string
	City       string
	Venue      string
	EventDate  *time.Time
	Fee        int64
	CoverPath  string
	Timeline   EventTimeline
	Status     EventStatus
	ScoreRules string
	PrizeRules string

	RefundPolicy       string
	WorkDurationLimit  string
	ProcessDesc        string
	HonorDesc          string
	ExcludeFromPrize   bool
	MaterialsCleanedAt *time.Time

	CreatedAt time.Time
	UpdatedAt time.Time
}

// EventTimeline 聚合时间线 5 个节点，均可为空；非空时须按声明顺序先后排列。
type EventTimeline struct {
	RegStartAt      *time.Time
	RegEndAt        *time.Time
	LotteryAt       *time.Time
	MaterialCheckAt *time.Time
	StartAt         *time.Time
}

// EventRepo 是赛事的持久化接口，由 data 层实现。
type EventRepo interface {
	FindByID(context.Context, uuid.UUID) (*Event, error)
	ListEvents(context.Context, ...biz.ListOption) ([]*Event, error)
	CreateEvent(context.Context, *Event) (*Event, error)
	UpdateEvent(context.Context, *Event) (*Event, error)
	DeleteEvent(context.Context, uuid.UUID) error
}

// EventUsecase 负责赛事的业务规则与状态流转。
type EventUsecase struct {
	repo     EventRepo
	recorder audit.Recorder
}

// NewEventUsecase 创建赛事用例。
func NewEventUsecase(repo EventRepo, recorder audit.Recorder) *EventUsecase {
	return &EventUsecase{repo: repo, recorder: recorder}
}

// eventAuditView 提取写入审计日志的赛事摘要字段。
func eventAuditView(e *Event) map[string]any {
	return map[string]any{
		"name": e.Name, "season_id": e.SeasonID.String(), "level": e.Level,
		"status": string(e.Status), "fee": e.Fee, "city": e.City, "venue": e.Venue,
	}
}

// ListEvents 按给定的过滤、排序、分页条件查询赛事列表。
func (uc *EventUsecase) ListEvents(ctx context.Context, opts ...biz.ListOption) ([]*Event, error) {
	return uc.repo.ListEvents(ctx, opts...)
}

// GetEvent 按 ID 查询赛事。
func (uc *EventUsecase) GetEvent(ctx context.Context, id uuid.UUID) (*Event, error) {
	return uc.repo.FindByID(ctx, id)
}

// CreateEvent 创建赛事。新建赛事固定为 draft，发布由单独命令完成。
func (uc *EventUsecase) CreateEvent(ctx context.Context, e *Event) (*Event, error) {
	e.Status = EventStatusDraft
	if err := validateEvent(e); err != nil {
		return nil, err
	}
	created, err := uc.repo.CreateEvent(ctx, e)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventCreate, "event", created.ID.String(),
		audit.Change(nil, eventAuditView(created))))
	return created, nil
}

// UpdateEvent 更新赛事基础信息。
// 只有 draft / unpublished 可编辑；状态不允许通过更新接口修改。
func (uc *EventUsecase) UpdateEvent(ctx context.Context, e *Event) (*Event, error) {
	current, err := uc.repo.FindByID(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	if !eventEditable(current.Status) {
		return nil, invalidEventStatus("当前状态 %q 不允许编辑赛事", current.Status)
	}
	if err := validateEvent(e); err != nil {
		return nil, err
	}
	// 状态与创建时间从当前记录继承
	e.Status = current.Status
	e.CreatedAt = current.CreatedAt
	updated, err := uc.repo.UpdateEvent(ctx, e)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventUpdate, "event", updated.ID.String(),
		audit.Change(eventAuditView(current), eventAuditView(updated))))
	return updated, nil
}

// PublishEvent 将 draft / unpublished 赛事置为 registering。
func (uc *EventUsecase) PublishEvent(ctx context.Context, id uuid.UUID) (*Event, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != EventStatusDraft && current.Status != EventStatusUnpublished {
		return nil, invalidEventStatus("当前状态 %q 不允许发布赛事", current.Status)
	}
	if err := validateEvent(current); err != nil {
		return nil, err
	}
	beforeStatus := current.Status
	current.Status = EventStatusRegistering
	updated, err := uc.repo.UpdateEvent(ctx, current)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventPublish, "event", updated.ID.String(),
		audit.Change(
			map[string]any{"status": string(beforeStatus)},
			map[string]any{"status": string(updated.Status)},
		)))
	return updated, nil
}

// OfflineEvent 将 registering / reg_closed 赛事下架为 offline。
func (uc *EventUsecase) OfflineEvent(ctx context.Context, id uuid.UUID) (*Event, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != EventStatusRegistering && current.Status != EventStatusRegClosed {
		return nil, invalidEventStatus("当前状态 %q 不允许下架赛事", current.Status)
	}
	beforeStatus := current.Status
	current.Status = EventStatusOffline
	updated, err := uc.repo.UpdateEvent(ctx, current)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventOffline, "event", updated.ID.String(),
		audit.Change(
			map[string]any{"status": string(beforeStatus)},
			map[string]any{"status": string(updated.Status)},
		)))
	return updated, nil
}

// DeleteEvent 删除赛事。仅 draft / unpublished 可删除，已发布赛事只能下架。
func (uc *EventUsecase) DeleteEvent(ctx context.Context, id uuid.UUID) error {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if !eventEditable(current.Status) {
		return invalidEventStatus("当前状态 %q 不允许删除赛事", current.Status)
	}
	if err := uc.repo.DeleteEvent(ctx, id); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventDelete, "event", id.String(),
		audit.Change(eventAuditView(current), nil)))
	return nil
}

// eventEditable 判断赛事是否处于可编辑、可删除状态。
func eventEditable(status EventStatus) bool {
	return status == EventStatusDraft || status == EventStatusUnpublished
}

// validateEvent 校验赛事基础字段与时间线先后顺序。
func validateEvent(e *Event) error {
	if strings.TrimSpace(e.Name) == "" {
		return invalidEventParam("赛事名称不能为空")
	}
	switch e.Level {
	case EventLevelGradeA, EventLevelSuper, EventLevelFinal:
	default:
		return invalidEventParam("赛事级别必须是 grade_a、super、final 之一")
	}
	if e.Fee < 0 {
		return invalidEventParam("报名费不能为负数")
	}
	nodes := []*time.Time{
		e.Timeline.RegStartAt,
		e.Timeline.RegEndAt,
		e.Timeline.LotteryAt,
		e.Timeline.MaterialCheckAt,
		e.Timeline.StartAt,
	}
	var prev *time.Time
	for _, node := range nodes {
		if node == nil {
			continue
		}
		if prev != nil && node.Before(*prev) {
			return invalidEventParam("时间线节点必须按先后顺序排列")
		}
		prev = node
	}
	return nil
}
