package judge

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// 业务常量：设备上限、心跳超时、评分范围、轮次。
const (
	MaxDevices   = 3
	HeartbeatTTL = 60 * time.Second

	ScoreMin = 1.0
	ScoreMax = 100.0

	RoundRegular = "regular"
	RoundFinal   = "final"

	// H5 页面状态。
	PageStatusNotStarted = "not_started"
	PageStatusOpen       = "open"
	PageStatusEnded      = "ended"
	PageStatusDisabled   = "disabled"

	// 等待原因。
	WaitingReasonLotteryNotReady = "lottery_not_ready"
	WaitingReasonSync            = "waiting_sync"

	maxTokenAttempt = 5
)

// chinaLocation 是比赛日时间窗口使用的东八区时区。
var chinaLocation = time.FixedZone("CST", 8*60*60)

// ScoringLink 是赛事评委评分链接视图（含关联赛事与公共链接信息）。
type ScoringLink struct {
	ID               uuid.UUID
	EventID          uuid.UUID
	LinkID           uuid.UUID
	LinkToken        string
	LinkStatus       string
	EventName        string
	EventStatus      string
	EventDate        *time.Time
	EventStartAt     *time.Time
	CreatedByAdminID *uuid.UUID
	OnlineDevices    int
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// LinkFilter 是后台评分链接列表的过滤条件。
type LinkFilter struct {
	EventID *uuid.UUID
}

// Performer 是某场次按抽签顺序出场的选手。
type Performer struct {
	PlayerID    uuid.UUID
	Name        string
	Institution string
	Program     string
	AvatarPath  string
	GroupLetter string
	SlotNo      int
	OrderNo     int
}

// Device 是在线评分设备与进度状态。
type Device struct {
	ID               uuid.UUID
	EventID          uuid.UUID
	DeviceID         string
	SlotNo           int
	LastSeenAt       time.Time
	CurrentLevel     *string
	CurrentDanceType *string
	CurrentRound     *string
	CurrentIndex     int
	Pending          bool
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// InScope 判断设备是否处于指定评分组合。
func (d *Device) InScope(level, danceType, round string) bool {
	if d == nil {
		return false
	}
	return d.CurrentLevel != nil && d.CurrentDanceType != nil && d.CurrentRound != nil &&
		*d.CurrentLevel == level && *d.CurrentDanceType == danceType && *d.CurrentRound == round
}

// HasScope 判断设备是否已进入某个评分组合。
func (d *Device) HasScope() bool {
	return d != nil && d.CurrentLevel != nil && d.CurrentDanceType != nil && d.CurrentRound != nil
}

// JudgeScore 是现场评委评分采集记录。
type JudgeScore struct {
	ID        uuid.UUID
	EventID   uuid.UUID
	Level     string
	DanceType string
	Round     string
	PlayerID  uuid.UUID
	JudgeNo   int
	Score     float64
	DeviceID  string
	CreatedAt time.Time
}

// DeviceMutator 在设备事务内修改设备列表，并可选返回一条待写入的评分。
type DeviceMutator func(devices []*Device) ([]*Device, *JudgeScore, error)

// JudgeRepo 是评委评分领域的持久化接口，由 data 层实现。
type JudgeRepo interface {
	FindLinkByID(context.Context, uuid.UUID) (*ScoringLink, error)
	FindLinkByToken(context.Context, string) (*ScoringLink, error)
	FindLinkByEvent(context.Context, uuid.UUID) (*ScoringLink, error)
	ListLinks(context.Context, *LinkFilter, ...biz.ListOption) ([]*ScoringLink, error)
	// CreateLink 在同一事务内创建关联 public_links 与 judge_scoring_links。
	CreateLink(context.Context, *ScoringLink) (*ScoringLink, error)

	// Performers 返回赛事唯一抽签会话下指定组别+舞种的条目，以及整场抽签是否已完成。
	Performers(ctx context.Context, eventID uuid.UUID, level, danceType string) ([]*Performer, bool, error)

	// FindDevice 按赛事+设备标识查询设备（不判断心跳超时）。
	FindDevice(ctx context.Context, eventID uuid.UUID, deviceID string) (*Device, error)
	// ListActiveDevices 查询心跳在线的设备（不落库清理）。
	ListActiveDevices(ctx context.Context, eventID uuid.UUID, cutoff time.Time) ([]*Device, error)
	// MutateDevices 在同一事务内清理超时设备、加载赛事全部设备，交给 fn 修改并持久化；
	// fn 返回的评分在同一事务内追加写入，唯一冲突映射为 ErrScoreAlreadySubmitted。
	MutateDevices(ctx context.Context, eventID uuid.UUID, cutoff time.Time, fn DeviceMutator) ([]*Device, error)

	FindScore(ctx context.Context, eventID uuid.UUID, level, danceType, round string, playerID uuid.UUID, judgeNo int) (*JudgeScore, error)
	ListScores(ctx context.Context, eventID uuid.UUID, level, danceType, round string) ([]*JudgeScore, error)
}

// H5Meta 是评委评分 H5 页面元信息。
type H5Meta struct {
	EventName     string
	EventDate     *time.Time
	Status        string
	ServerTime    time.Time
	OnlineDevices int
	MaxDevices    int
}

// H5State 是评委评分 H5 页面状态。
type H5State struct {
	EventName     string
	Status        string
	JudgeNo       int
	OnlineDevices int
	MaxDevices    int
	InScope       bool
	Level         string
	DanceType     string
	Round         string
	LotteryReady  bool
	WaitingReason string
	CanScore      bool
	CurrentIndex  int
	Total         int
	Pending       bool
	Completed     bool
	Current       *Performer
	ServerTime    time.Time
}

// BoardRow 是后台评分矩阵的一行。
type BoardRow struct {
	Performer  *Performer
	Scores     []*JudgeScore
	TotalScore float64
}

// ScoreBoard 是后台评分矩阵视图。
type ScoreBoard struct {
	Link         *ScoringLink
	Level        string
	DanceType    string
	Round        string
	LotteryReady bool
	Message      string
	Rows         []*BoardRow
	Devices      []*Device
	ServerTime   time.Time
}

// Usecase 负责评委评分链接、设备席位/进度与评分采集的业务规则。
type Usecase struct {
	repo     JudgeRepo
	events   eventbiz.EventRepo
	recorder audit.Recorder
	now      func() time.Time
}

// NewUsecase 创建评委评分用例。
func NewUsecase(repo JudgeRepo, events eventbiz.EventRepo, recorder audit.Recorder) *Usecase {
	return &Usecase{repo: repo, events: events, recorder: recorder, now: time.Now}
}

// nowUTC 返回当前 UTC 时间（便于测试覆盖）。
func (uc *Usecase) nowUTC() time.Time {
	return uc.now().UTC()
}

// validateScope 校验舞种/组别/轮次枚举。
func validateScope(level, danceType, round string) error {
	switch level {
	case eventbiz.LevelU11, eventbiz.LevelU13, eventbiz.LevelU15:
	default:
		return invalidJudgeParam("组别必须是 U11、U13、U15 之一")
	}
	switch danceType {
	case eventbiz.DanceTypeClassical, eventbiz.DanceTypeFolk:
	default:
		return invalidJudgeParam("舞种必须是 classical、folk 之一")
	}
	switch round {
	case RoundRegular, RoundFinal:
	default:
		return invalidJudgeParam("轮次必须是 regular、final 之一")
	}
	return nil
}

// validateScore 校验评分范围与一位小数精度。
func validateScore(score float64) error {
	if math.IsNaN(score) || math.IsInf(score, 0) {
		return invalidJudgeParam("评分不是合法数值")
	}
	if score < ScoreMin || score > ScoreMax {
		return invalidJudgeParam("评分必须在 %.1f 到 %.1f 之间", ScoreMin, ScoreMax)
	}
	if math.Abs(score*10-math.Round(score*10)) > 1e-6 {
		return invalidJudgeParam("评分最多保留一位小数")
	}
	return nil
}

// normalizeDeviceID 校验并规整设备标识。
func normalizeDeviceID(deviceID string) (string, error) {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return "", invalidJudgeParam("设备标识不能为空")
	}
	if len(deviceID) > 128 {
		return "", invalidJudgeParam("设备标识过长")
	}
	return deviceID, nil
}

// eventDayWindow 计算赛事开放窗口：比赛日 00:00 至次日 00:00（东八区）。
// 优先取 event_date，缺失时回退 start_at 所在日期；均缺失时返回 nil（不限制时间）。
func eventDayWindow(eventDate, startAt *time.Time) (start, end *time.Time) {
	base := eventDate
	if base == nil || base.IsZero() {
		base = startAt
	}
	if base == nil || base.IsZero() {
		return nil, nil
	}
	local := base.In(chinaLocation)
	dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, chinaLocation)
	dayEnd := dayStart.Add(24 * time.Hour)
	return &dayStart, &dayEnd
}

// pageStatus 根据链接状态与赛事日期计算 H5 页面状态。
func pageStatus(link *ScoringLink, now time.Time) string {
	if link == nil || link.LinkStatus != linkbizStatusActive {
		return PageStatusDisabled
	}
	start, end := eventDayWindow(link.EventDate, link.EventStartAt)
	if start != nil && now.Before(*start) {
		return PageStatusNotStarted
	}
	if end != nil && !now.Before(*end) {
		return PageStatusEnded
	}
	return PageStatusOpen
}

// checkUsable 要求链接处于可用窗口内，否则返回对应领域错误。
func checkUsable(link *ScoringLink, now time.Time) error {
	switch pageStatus(link, now) {
	case PageStatusDisabled:
		return ErrLinkDisabled
	case PageStatusNotStarted:
		return ErrNotStarted
	case PageStatusEnded:
		return ErrEnded
	default:
		return nil
	}
}

// linkbizStatusActive 与 publiclink.StatusActive 保持一致，避免 biz 间循环引用。
const linkbizStatusActive = "active"

// sortPerformers 按分组字母（A→Z）、组内序号升序排序并写入 OrderNo。
// 返回 false 表示存在未抽签条目（顺序不可用）。
func sortPerformers(list []*Performer) ([]*Performer, bool) {
	if len(list) == 0 {
		return nil, false
	}
	for _, p := range list {
		if p == nil || strings.TrimSpace(p.GroupLetter) == "" || p.SlotNo <= 0 {
			return nil, false
		}
	}
	out := make([]*Performer, len(list))
	copy(out, list)
	sortPerformersSlice(out)
	for i, p := range out {
		p.OrderNo = i + 1
	}
	return out, true
}

// sortPerformersSlice 对手抽签条目排序：字母组升序 → 槽位升序 → 选手 ID 兜底。
func sortPerformersSlice(list []*Performer) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0; j-- {
			a, b := list[j-1], list[j]
			less := false
			if a.GroupLetter != b.GroupLetter {
				less = a.GroupLetter > b.GroupLetter
			} else if a.SlotNo != b.SlotNo {
				less = a.SlotNo > b.SlotNo
			} else if a.PlayerID.String() != b.PlayerID.String() {
				less = a.PlayerID.String() > b.PlayerID.String()
			}
			if !less {
				break
			}
			list[j-1], list[j] = list[j], list[j-1]
		}
	}
}

// initialIndex 计算设备进入评分组合时的初始游标：
// 有在线设备时对齐到最慢设备当前序号；无在线设备时从 1 开始；抽签未完成时为 0。
func initialIndex(devices []*Device, selfDeviceID, level, danceType, round string, orderLen int, ready bool) int {
	if !ready || orderLen <= 0 {
		return 0
	}
	minIdx := 0
	for _, d := range devices {
		if d == nil || d.DeviceID == selfDeviceID || !d.InScope(level, danceType, round) {
			continue
		}
		if d.CurrentIndex <= 0 {
			continue
		}
		if minIdx == 0 || d.CurrentIndex < minIdx {
			minIdx = d.CurrentIndex
		}
	}
	if minIdx == 0 {
		return 1
	}
	if minIdx > orderLen+1 {
		return orderLen + 1
	}
	return minIdx
}

// settlePendingDevices 按进度偏差约束（max - min <= 1）推进已提交但等待的在线设备。
// 规则：设备当前游标 c 已提交（pending），若 c <= 其他同组合在线设备最小游标（无其他设备视为允许），
// 则推进到 c+1 并清除 pending；循环直到没有可推进设备。仅修改传入设备切片。
func settlePendingDevices(devices []*Device, level, danceType, round string, orderLen int) {
	if orderLen <= 0 {
		return
	}
	for {
		changed := false
		for _, d := range devices {
			if d == nil || !d.Pending || !d.InScope(level, danceType, round) {
				continue
			}
			minOther := 0
			for _, o := range devices {
				if o == nil || o == d || !o.InScope(level, danceType, round) {
					continue
				}
				if o.CurrentIndex <= 0 {
					continue
				}
				if minOther == 0 || o.CurrentIndex < minOther {
					minOther = o.CurrentIndex
				}
			}
			allowed := minOther == 0 || d.CurrentIndex <= minOther
			if !allowed {
				continue
			}
			if d.CurrentIndex < orderLen+1 {
				d.CurrentIndex++
			}
			d.Pending = false
			changed = true
		}
		if !changed {
			return
		}
	}
}

// findDevice 在设备列表中按设备标识查找。
func findDevice(devices []*Device, deviceID string) *Device {
	for _, d := range devices {
		if d != nil && d.DeviceID == deviceID {
			return d
		}
	}
	return nil
}
