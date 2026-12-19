package event

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// 组别与舞种枚举，与数据库及接口层的 lowercase 字符串保持一致。
const (
	LevelU11 = "U11"
	LevelU13 = "U13"
	LevelU15 = "U15"

	DanceTypeClassical = "classical"
	DanceTypeFolk      = "folk"
)

// EventGroup 是赛事组别×舞种配置的领域模型。
type EventGroup struct {
	ID            uuid.UUID
	EventID       uuid.UUID
	Level         string
	DanceType     string
	BirthYearFrom int
	BirthYearTo   int
	Quota         int
	Taken         int
	Enabled       bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Remaining 返回剩余名额，最小为 0。
func (g *EventGroup) Remaining() int {
	if g.Quota <= g.Taken {
		return 0
	}
	return g.Quota - g.Taken
}

// EventGroupRepo 是赛事组别的持久化接口，由 data 层实现。
type EventGroupRepo interface {
	FindEventGroupByID(context.Context, uuid.UUID) (*EventGroup, error)
	ListEventGroupsByEvent(context.Context, uuid.UUID) ([]*EventGroup, error)
	CreateEventGroup(context.Context, *EventGroup) (*EventGroup, error)
	DeleteEventGroup(context.Context, uuid.UUID) error
	UpdateEventGroupQuota(context.Context, uuid.UUID, int) (*EventGroup, error)
	SetEventGroupEnabled(context.Context, uuid.UUID, bool) (*EventGroup, error)
	// ReserveSeat 原子占用一个名额（条件 UPDATE：enabled 且 taken < quota）。
	ReserveSeat(context.Context, uuid.UUID) (*EventGroup, error)
	// ReleaseSeat 原子释放一个名额。
	ReleaseSeat(context.Context, uuid.UUID) (*EventGroup, error)
}

// EventGroupUsecase 负责赛事组别的业务规则。
type EventGroupUsecase struct {
	repo     EventGroupRepo
	events   EventRepo
	recorder audit.Recorder
}

// NewEventGroupUsecase 创建赛事组别用例。
func NewEventGroupUsecase(repo EventGroupRepo, events EventRepo, recorder audit.Recorder) *EventGroupUsecase {
	return &EventGroupUsecase{repo: repo, events: events, recorder: recorder}
}

// eventGroupAuditView 提取写入审计日志的组别摘要字段。
func eventGroupAuditView(g *EventGroup) map[string]any {
	return map[string]any{
		"event_id": g.EventID.String(), "level": g.Level, "dance_type": g.DanceType,
		"birth_year_from": g.BirthYearFrom, "birth_year_to": g.BirthYearTo,
		"quota": g.Quota, "taken": g.Taken, "enabled": g.Enabled,
	}
}

// 系统默认组别出生年份规则。
var defaultBirthYears = map[string][2]int{
	LevelU11: {2016, 2018},
	LevelU13: {2014, 2015},
	LevelU15: {2012, 2013},
}

// ListEventGroups 查询指定赛事下的全部组别。
func (uc *EventGroupUsecase) ListEventGroups(ctx context.Context, eventID uuid.UUID) ([]*EventGroup, error) {
	if _, err := uc.events.FindByID(ctx, eventID); err != nil {
		return nil, err
	}
	return uc.repo.ListEventGroupsByEvent(ctx, eventID)
}

// GetEventGroup 查询指定赛事下的单个组别，组别不属于该赛事时视为不存在。
func (uc *EventGroupUsecase) GetEventGroup(ctx context.Context, eventID, groupID uuid.UUID) (*EventGroup, error) {
	if _, err := uc.events.FindByID(ctx, eventID); err != nil {
		return nil, err
	}
	group, err := uc.repo.FindEventGroupByID(ctx, groupID)
	if err != nil {
		return nil, err
	}
	if group.EventID != eventID {
		return nil, ErrEventGroupNotFound
	}
	return group, nil
}

// CreateEventGroup 为草稿/未发布赛事新增组别。
func (uc *EventGroupUsecase) CreateEventGroup(ctx context.Context, eventID uuid.UUID, g *EventGroup) (*EventGroup, error) {
	current, err := uc.events.FindByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if !eventEditable(current.Status) {
		return nil, invalidEventStatus("当前状态 %q 不允许新增组别", current.Status)
	}
	g.EventID = eventID
	if err := validateEventGroup(g); err != nil {
		return nil, err
	}
	created, err := uc.repo.CreateEventGroup(ctx, g)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventGroupCreate, "event_group", created.ID.String(),
		audit.Change(nil, eventGroupAuditView(created))))
	return created, nil
}

// DeleteEventGroup 删除草稿/未发布赛事下的组别。
func (uc *EventGroupUsecase) DeleteEventGroup(ctx context.Context, eventID, groupID uuid.UUID) error {
	current, err := uc.events.FindByID(ctx, eventID)
	if err != nil {
		return err
	}
	if !eventEditable(current.Status) {
		return invalidEventStatus("当前状态 %q 不允许删除组别", current.Status)
	}
	group, err := uc.repo.FindEventGroupByID(ctx, groupID)
	if err != nil {
		return err
	}
	if group.EventID != eventID {
		return ErrEventGroupNotFound
	}
	if err := uc.repo.DeleteEventGroup(ctx, groupID); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventGroupDelete, "event_group", groupID.String(),
		audit.Change(eventGroupAuditView(group), nil)))
	return nil
}

// UpdateEventGroupQuota 调整组别名额：只能调大，且不得小于已占名额。
func (uc *EventGroupUsecase) UpdateEventGroupQuota(ctx context.Context, eventID, groupID uuid.UUID, quota int) (*EventGroup, error) {
	current, err := uc.events.FindByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if eventGroupTerminal(current.Status) {
		return nil, invalidEventStatus("当前状态 %q 不允许调整名额", current.Status)
	}
	group, err := uc.requireGroup(ctx, eventID, groupID)
	if err != nil {
		return nil, err
	}
	if quota <= 0 {
		return nil, invalidEventGroupParam("名额必须为正整数")
	}
	if quota < group.Quota {
		return nil, invalidEventGroupParam("名额只能调大，当前名额为 %d", group.Quota)
	}
	if quota < group.Taken {
		return nil, invalidEventGroupParam("名额不能小于已占名额 %d", group.Taken)
	}
	updated, err := uc.repo.UpdateEventGroupQuota(ctx, groupID, quota)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionEventGroupQuota, "event_group", groupID.String(),
		audit.Change(
			map[string]any{"quota": group.Quota, "taken": group.Taken},
			map[string]any{"quota": updated.Quota, "taken": updated.Taken},
		)))
	return updated, nil
}

// CloseEventGroup 关闭组别（幂等），结束后该组别不可再报名。
func (uc *EventGroupUsecase) CloseEventGroup(ctx context.Context, eventID, groupID uuid.UUID) (*EventGroup, error) {
	return uc.setGroupEnabled(ctx, eventID, groupID, false, audit.ActionEventGroupClose)
}

// ReopenEventGroup 重新开放组别（幂等）。
func (uc *EventGroupUsecase) ReopenEventGroup(ctx context.Context, eventID, groupID uuid.UUID) (*EventGroup, error) {
	return uc.setGroupEnabled(ctx, eventID, groupID, true, audit.ActionEventGroupReopen)
}

func (uc *EventGroupUsecase) setGroupEnabled(ctx context.Context, eventID, groupID uuid.UUID, enabled bool, action string) (*EventGroup, error) {
	current, err := uc.events.FindByID(ctx, eventID)
	if err != nil {
		return nil, err
	}
	if eventGroupTerminal(current.Status) {
		return nil, invalidEventStatus("当前状态 %q 不允许操作组别", current.Status)
	}
	group, err := uc.requireGroup(ctx, eventID, groupID)
	if err != nil {
		return nil, err
	}
	if group.Enabled == enabled {
		return group, nil
	}
	updated, err := uc.repo.SetEventGroupEnabled(ctx, groupID, enabled)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, action, "event_group", groupID.String(),
		audit.Change(
			map[string]any{"enabled": group.Enabled},
			map[string]any{"enabled": updated.Enabled},
		)))
	return updated, nil
}

// ReserveSeat 原子占用一个组别名额。
func (uc *EventGroupUsecase) ReserveSeat(ctx context.Context, groupID uuid.UUID) (*EventGroup, error) {
	group, err := uc.repo.FindEventGroupByID(ctx, groupID)
	if err != nil {
		return nil, err
	}
	if !group.Enabled {
		return nil, ErrEventGroupDisabled
	}
	if group.Taken >= group.Quota {
		return nil, ErrEventGroupFull
	}
	return uc.repo.ReserveSeat(ctx, groupID)
}

// ReleaseSeat 原子释放一个组别名额，名额为 0 时保持幂等。
func (uc *EventGroupUsecase) ReleaseSeat(ctx context.Context, groupID uuid.UUID) (*EventGroup, error) {
	group, err := uc.repo.FindEventGroupByID(ctx, groupID)
	if err != nil {
		return nil, err
	}
	if group.Taken == 0 {
		return group, nil
	}
	return uc.repo.ReleaseSeat(ctx, groupID)
}

// requireGroup 查询组别并校验归属赛事。
func (uc *EventGroupUsecase) requireGroup(ctx context.Context, eventID, groupID uuid.UUID) (*EventGroup, error) {
	group, err := uc.repo.FindEventGroupByID(ctx, groupID)
	if err != nil {
		return nil, err
	}
	if group.EventID != eventID {
		return nil, ErrEventGroupNotFound
	}
	return group, nil
}

// eventGroupTerminal 判断赛事是否已处于不可调整组别的终态。
func eventGroupTerminal(status EventStatus) bool {
	return status == EventStatusFinished || status == EventStatusOffline
}

// validateEventGroup 校验组别字段，未提供出生年份时按系统默认规则补齐。
func validateEventGroup(g *EventGroup) error {
	if g == nil {
		return invalidEventGroupParam("组别不能为空")
	}
	switch g.Level {
	case LevelU11, LevelU13, LevelU15:
	default:
		return invalidEventGroupParam("组别必须是 U11、U13、U15 之一")
	}
	switch g.DanceType {
	case DanceTypeClassical, DanceTypeFolk:
	default:
		return invalidEventGroupParam("舞种必须是 classical、folk 之一")
	}
	if g.BirthYearFrom == 0 && g.BirthYearTo == 0 {
		years := defaultBirthYears[g.Level]
		g.BirthYearFrom, g.BirthYearTo = years[0], years[1]
	} else if g.BirthYearFrom <= 0 || g.BirthYearTo <= 0 {
		return invalidEventGroupParam("出生年份范围必须同时填写")
	}
	if g.BirthYearFrom > g.BirthYearTo {
		return invalidEventGroupParam("出生起始年份不能晚于结束年份")
	}
	if g.Quota <= 0 {
		return invalidEventGroupParam("名额必须为正整数")
	}
	// 新建组别固定从 0 占位、默认启用
	g.Taken = 0
	g.Enabled = true
	return nil
}

// invalidEventGroupParam 构造组别参数校验错误。
func invalidEventGroupParam(format string, args ...any) error {
	return invalidEventParamWithReason(groupErrorReasonInvalidParameter, format, args...)
}
