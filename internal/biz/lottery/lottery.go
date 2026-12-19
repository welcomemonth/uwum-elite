package lottery

import (
	"context"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/token"
)

// 抽签来源枚举。
const (
	SourceExcel = "excel"
	SourceEvent = "event"
)

// maxEventRegistrationScan 是赛事来源拉取有效报名时的扫描上限。
const maxEventRegistrationScan = 100000

// LotterySession 是抽签会话领域模型。
type LotterySession struct {
	ID     uuid.UUID
	LinkID uuid.UUID
	// LinkToken 仅创建时用于生成 public_links.token，读取时由 data 层回填。
	LinkToken string
	// LinkStatus 是关联 public_links 状态（active/disabled），读取时由 data 层回填。
	LinkStatus          string
	EventID             *uuid.UUID
	EventName           string
	Source              string
	StartAt             *time.Time
	EndAt               *time.Time
	RemindBeforeMinutes int
	SMSRemindTemplate   *string
	SMSResultTemplate   *string
	CompetitionTime     *string
	CompetitionVenue    *string
	CreatedByAdminID    *uuid.UUID
	Groups              []*LotteryGroup
	Entries             []*LotteryEntry
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// LotteryGroup 是抽签字母分组领域模型。
type LotteryGroup struct {
	ID        uuid.UUID
	SessionID uuid.UUID
	Genre     string
	AgeGroup  string
	Letter    string
	Size      int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// LotteryEntry 是抽签条目领域模型。
type LotteryEntry struct {
	ID                  uuid.UUID
	SessionID           uuid.UUID
	PlayerID            uuid.UUID
	RegistrationID      *uuid.UUID
	Genre               string
	AgeGroup            string
	NameSnapshot        string
	InstitutionSnapshot *string
	ProgramSnapshot     *string
	ContactPhone        *string
	GroupLetter         *string
	SlotNo              *int
	DrawnAt             *time.Time
	AutoDrawn           bool
	DrawnByUserID       *uuid.UUID
	DrawnByIdentityID   *uuid.UUID
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// LotterySessionRepo 是抽签会话的持久化接口，由 data 层实现。
type LotterySessionRepo interface {
	FindSessionByID(context.Context, uuid.UUID) (*LotterySession, error)
	ListSessions(context.Context, ...biz.ListOption) ([]*LotterySession, error)
	// CreateSession 在同一事务内创建关联 public_link、会话、分组与条目。
	CreateSession(context.Context, *LotterySession) (*LotterySession, error)
	// UpdateSession 仅更新会话设置字段，返回带分组/条目的完整会话。
	UpdateSession(context.Context, *LotterySession) (*LotterySession, error)
	// DeleteSession 级联删除会话、分组、条目及关联 public_link。
	DeleteSession(context.Context, uuid.UUID) error
	// DrawEntry 在事务内为条目分配分组与槽位。
	DrawEntry(context.Context, uuid.UUID, uuid.UUID, *string, *uuid.UUID, *uuid.UUID, time.Time) (*LotteryEntry, error)
	// AutoDraw 在事务内为所有未抽条目自动分配槽位；容量不足整体回滚。
	AutoDraw(context.Context, uuid.UUID, time.Time) ([]*LotteryEntry, error)
	// ListDueAutoDrawSessions 查询已到截止时间且仍有未抽条目的抽签会话（含关联链接状态），
	// 供调度任务在截止后自动分配槽位；是否跳过停用链接由业务层判断。
	ListDueAutoDrawSessions(ctx context.Context, now time.Time, limit int) ([]*LotterySession, error)
	// FindSessionByToken 按关联 public_links.token（kind=lottery）查询抽签会话（含链接状态）。
	FindSessionByToken(ctx context.Context, token string) (*LotterySession, error)
}

// LotterySessionUsecase 负责抽签会话的业务规则。
type LotterySessionUsecase struct {
	repo     LotterySessionRepo
	events   eventbiz.EventRepo
	regs     regbiz.RegistrationRepo
	players  playerbiz.PlayerRepo
	recorder audit.Recorder
}

// NewLotterySessionUsecase 创建抽签用例。
func NewLotterySessionUsecase(
	repo LotterySessionRepo,
	events eventbiz.EventRepo,
	regs regbiz.RegistrationRepo,
	players playerbiz.PlayerRepo,
	recorder audit.Recorder,
) *LotterySessionUsecase {
	return &LotterySessionUsecase{repo: repo, events: events, regs: regs, players: players, recorder: recorder}
}

// lotteryAuditView 提取抽签会话审计摘要。
func lotteryAuditView(s *LotterySession) map[string]any {
	return map[string]any{
		"event_id": s.EventID, "event_name": s.EventName, "source": s.Source,
		"start_at": s.StartAt, "end_at": s.EndAt,
		"remind_before_minutes": s.RemindBeforeMinutes,
		"competition_time":      s.CompetitionTime, "competition_venue": s.CompetitionVenue,
		"group_count": len(s.Groups), "entry_count": len(s.Entries),
	}
}

// ListLotterySessions 按给定的过滤、排序、分页条件查询抽签会话列表。
func (uc *LotterySessionUsecase) ListLotterySessions(ctx context.Context, opts ...biz.ListOption) ([]*LotterySession, error) {
	return uc.repo.ListSessions(ctx, opts...)
}

// GetLotterySession 按 ID 查询抽签会话。
func (uc *LotterySessionUsecase) GetLotterySession(ctx context.Context, id uuid.UUID) (*LotterySession, error) {
	return uc.repo.FindSessionByID(ctx, id)
}

// CreateLotterySession 创建抽签会话：校验来源/分组/条目，按来源生成条目，
// 生成关联 public_links 的 token（冲突时重试）。
func (uc *LotterySessionUsecase) CreateLotterySession(ctx context.Context, s *LotterySession) (*LotterySession, error) {
	if s == nil {
		return nil, invalidLotteryParam("抽签会话信息不能为空")
	}
	switch s.Source {
	case SourceExcel, SourceEvent:
	default:
		return nil, invalidLotteryParam("抽签来源必须是 excel、event 之一")
	}
	s.EventName = strings.TrimSpace(s.EventName)
	if s.StartAt != nil && s.EndAt != nil && s.EndAt.Before(*s.StartAt) {
		return nil, invalidLotteryParam("抽签结束时间不能早于开始时间")
	}
	if s.RemindBeforeMinutes < 0 {
		return nil, invalidLotteryParam("提醒分钟数不能为负数")
	}
	if s.RemindBeforeMinutes == 0 {
		s.RemindBeforeMinutes = 120
	}
	s.SMSRemindTemplate = conv.TrimStringPtr(s.SMSRemindTemplate)
	s.SMSResultTemplate = conv.TrimStringPtr(s.SMSResultTemplate)
	s.CompetitionTime = conv.TrimStringPtr(s.CompetitionTime)
	s.CompetitionVenue = conv.TrimStringPtr(s.CompetitionVenue)

	if err := validateGroups(s.Groups); err != nil {
		return nil, err
	}

	// 按来源生成/整理条目
	if s.Source == SourceEvent {
		if s.EventID == nil {
			return nil, invalidLotteryParam("赛事来源必须提供 event_id")
		}
		event, err := uc.events.FindByID(ctx, *s.EventID)
		if err != nil {
			return nil, err
		}
		if s.EventName == "" {
			s.EventName = strings.TrimSpace(event.Name)
		}
		entries, err := uc.buildEventEntries(ctx, *s.EventID)
		if err != nil {
			return nil, err
		}
		s.Entries = entries
	}
	if s.EventName == "" {
		return nil, invalidLotteryParam("抽签名称/赛事名称不能为空")
	}
	if len(s.Entries) == 0 {
		return nil, invalidLotteryParam("抽签条目不能为空")
	}
	if err := uc.validateEntries(ctx, s.Groups, s.Entries); err != nil {
		return nil, err
	}

	s.LinkID = uuid.New()
	for i := 0; i < 5; i++ {
		token, err := token.Generate()
		if err != nil {
			return nil, err
		}
		s.LinkToken = token
		created, err := uc.repo.CreateSession(ctx, s)
		if err == nil {
			audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionLotteryCreate, "lottery_session", created.ID.String(),
				audit.Change(nil, lotteryAuditView(created))))
			return created, nil
		}
		if errors.Is(err, linkbiz.ErrPublicLinkTokenConflict) {
			continue
		}
		return nil, err
	}
	return nil, linkbiz.ErrPublicLinkTokenConflict
}

// UpdateLotterySessionSettings 更新抽签设置；关联链接、赛事快照、来源不可改。
func (uc *LotterySessionUsecase) UpdateLotterySessionSettings(ctx context.Context, s *LotterySession) (*LotterySession, error) {
	current, err := uc.repo.FindSessionByID(ctx, s.ID)
	if err != nil {
		return nil, err
	}
	// 保护字段从当前记录继承
	s.LinkID = current.LinkID
	s.LinkToken = current.LinkToken
	s.EventID = current.EventID
	s.EventName = current.EventName
	s.Source = current.Source
	s.CreatedByAdminID = current.CreatedByAdminID
	s.CreatedAt = current.CreatedAt
	s.Groups = current.Groups
	s.Entries = current.Entries

	if s.RemindBeforeMinutes < 0 {
		return nil, invalidLotteryParam("提醒分钟数不能为负数")
	}
	if s.RemindBeforeMinutes == 0 {
		s.RemindBeforeMinutes = current.RemindBeforeMinutes
	}
	if s.StartAt != nil && s.EndAt != nil && s.EndAt.Before(*s.StartAt) {
		return nil, invalidLotteryParam("抽签结束时间不能早于开始时间")
	}
	s.SMSRemindTemplate = conv.TrimStringPtr(s.SMSRemindTemplate)
	s.SMSResultTemplate = conv.TrimStringPtr(s.SMSResultTemplate)
	s.CompetitionTime = conv.TrimStringPtr(s.CompetitionTime)
	s.CompetitionVenue = conv.TrimStringPtr(s.CompetitionVenue)
	updated, err := uc.repo.UpdateSession(ctx, s)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionLotteryUpdate, "lottery_session", updated.ID.String(),
		audit.Change(lotteryAuditView(current), lotteryAuditView(updated))))
	return updated, nil
}

// DeleteLotterySession 删除抽签会话并级联清理关联数据。
func (uc *LotterySessionUsecase) DeleteLotterySession(ctx context.Context, id uuid.UUID) error {
	current, err := uc.repo.FindSessionByID(ctx, id)
	if err != nil {
		return err
	}
	if err := uc.repo.DeleteSession(ctx, id); err != nil {
		return err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionLotteryDelete, "lottery_session", id.String(),
		audit.Change(lotteryAuditView(current), nil)))
	return nil
}

// DrawEntry 手动/指定字母组抽签：为条目分配分组与槽位。
func (uc *LotterySessionUsecase) DrawEntry(ctx context.Context, sessionID, entryID uuid.UUID, groupLetter *string, drawnByUserID, drawnByIDentityID *uuid.UUID) (*LotteryEntry, error) {
	if _, err := uc.repo.FindSessionByID(ctx, sessionID); err != nil {
		return nil, err
	}
	letter := groupLetter
	if letter != nil {
		v := strings.ToUpper(strings.TrimSpace(*letter))
		if v == "" {
			letter = nil
		} else {
			letter = &v
		}
	}
	entry, err := uc.repo.DrawEntry(ctx, sessionID, entryID, letter, drawnByUserID, drawnByIDentityID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionLotteryDraw, "lottery_entry", entry.ID.String(),
		audit.Change(nil, map[string]any{
			"session_id": sessionID.String(), "group_letter": entry.GroupLetter,
			"slot_no": entry.SlotNo, "auto_drawn": entry.AutoDrawn,
		})))
	return entry, nil
}

// AutoDraw 为所有未抽条目自动分配槽位。
func (uc *LotterySessionUsecase) AutoDraw(ctx context.Context, sessionID uuid.UUID) ([]*LotteryEntry, error) {
	session, err := uc.repo.FindSessionByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	pending := countUndrawnEntries(session.Entries)
	entries, err := uc.repo.AutoDraw(ctx, sessionID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionLotteryAutoDraw, "lottery_session", sessionID.String(),
		audit.Change(nil, map[string]any{
			"session_id": sessionID.String(), "drawn_count": pending, "auto_drawn": true,
		})))
	return entries, nil
}

func countUndrawnEntries(entries []*LotteryEntry) int {
	count := 0
	for _, e := range entries {
		if e != nil && e.SlotNo == nil {
			count++
		}
	}
	return count
}

// buildEventEntries 从赛事的有效报名生成抽签条目。
func (uc *LotterySessionUsecase) buildEventEntries(ctx context.Context, eventID uuid.UUID) ([]*LotteryEntry, error) {
	regs, err := uc.regs.ListRegistrations(ctx, biz.ListLimit(maxEventRegistrationScan))
	if err != nil {
		return nil, err
	}
	entries := make([]*LotteryEntry, 0)
	for _, reg := range regs {
		if reg.EventID != eventID || reg.Status != regbiz.StatusActive {
			continue
		}
		player, err := uc.players.FindByID(ctx, reg.PlayerID)
		if err != nil {
			return nil, err
		}
		regID := reg.ID
		entries = append(entries, &LotteryEntry{
			PlayerID:       reg.PlayerID,
			RegistrationID: &regID,
			Genre:          reg.DanceType,
			AgeGroup:       reg.Level,
			NameSnapshot:   player.Name,
			ContactPhone:   reg.ContactPhone,
		})
	}
	return entries, nil
}

// validateGroups 校验并归一化分组配置。
func validateGroups(groups []*LotteryGroup) error {
	if len(groups) == 0 {
		return invalidLotteryParam("至少需要配置一个抽签分组")
	}
	seen := make(map[string]struct{})
	for i, g := range groups {
		if g == nil {
			return invalidLotteryParam("第 %d 个分组为空", i+1)
		}
		switch g.Genre {
		case eventbiz.DanceTypeClassical, eventbiz.DanceTypeFolk:
		default:
			return invalidLotteryParam("分组舞种必须是 classical、folk 之一")
		}
		switch g.AgeGroup {
		case eventbiz.LevelU11, eventbiz.LevelU13, eventbiz.LevelU15:
		default:
			return invalidLotteryParam("分组年龄组必须是 U11、U13、U15 之一")
		}
		g.Letter = strings.ToUpper(strings.TrimSpace(g.Letter))
		if g.Letter == "" {
			return invalidLotteryParam("分组字母不能为空")
		}
		if g.Size <= 0 {
			return invalidLotteryParam("分组容量必须为正整数")
		}
		key := g.Genre + ":" + g.AgeGroup + ":" + g.Letter
		if _, dup := seen[key]; dup {
			return invalidLotteryParam("分组 %s/%s/%s 重复", g.Genre, g.AgeGroup, g.Letter)
		}
		seen[key] = struct{}{}
	}
	return nil
}

// validateEntries 校验条目字段、选手存在、匹配分组与同场同选手同舞种唯一。
func (uc *LotterySessionUsecase) validateEntries(ctx context.Context, groups []*LotteryGroup, entries []*LotteryEntry) error {
	groupKeys := make(map[string]struct{}, len(groups))
	for _, g := range groups {
		groupKeys[g.Genre+":"+g.AgeGroup] = struct{}{}
	}
	seen := make(map[string]struct{}, len(entries))
	for i, e := range entries {
		if e == nil {
			return invalidLotteryParam("第 %d 条条目为空", i+1)
		}
		if e.PlayerID == uuid.Nil {
			return invalidLotteryParam("第 %d 条条目缺少选手", i+1)
		}
		switch e.Genre {
		case eventbiz.DanceTypeClassical, eventbiz.DanceTypeFolk:
		default:
			return invalidLotteryParam("条目舞种必须是 classical、folk 之一")
		}
		switch e.AgeGroup {
		case eventbiz.LevelU11, eventbiz.LevelU13, eventbiz.LevelU15:
		default:
			return invalidLotteryParam("条目年龄组必须是 U11、U13、U15 之一")
		}
		e.NameSnapshot = strings.TrimSpace(e.NameSnapshot)
		if e.NameSnapshot == "" {
			return invalidLotteryParam("条目姓名快照不能为空")
		}
		if _, err := uc.players.FindByID(ctx, e.PlayerID); err != nil {
			return err
		}
		if _, ok := groupKeys[e.Genre+":"+e.AgeGroup]; !ok {
			return invalidLotteryParam("条目 %s 缺少 %s/%s 对应的抽签分组", e.NameSnapshot, e.Genre, e.AgeGroup)
		}
		key := e.PlayerID.String() + ":" + e.Genre
		if _, dup := seen[key]; dup {
			return invalidLotteryParam("同一选手同一舞种条目重复：%s", e.NameSnapshot)
		}
		seen[key] = struct{}{}
		e.InstitutionSnapshot = conv.TrimStringPtr(e.InstitutionSnapshot)
		e.ProgramSnapshot = conv.TrimStringPtr(e.ProgramSnapshot)
		e.ContactPhone = conv.TrimStringPtr(e.ContactPhone)
		e.GroupLetter = nil
		e.SlotNo = nil
		e.DrawnAt = nil
		e.AutoDrawn = false
		e.DrawnByUserID = nil
		e.DrawnByIdentityID = nil
	}
	return nil
}
