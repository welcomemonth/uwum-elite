package ranking

import (
	"context"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// 组别与舞种枚举（与 event_groups 保持一致）。
const (
	LevelU11 = "U11"
	LevelU13 = "U13"
	LevelU15 = "U15"

	DanceTypeClassical = "classical"
	DanceTypeFolk      = "folk"
)

// 榜单状态。
const (
	BoardStatusActive = "active"
)

// 奖项枚举。
const (
	AwardChampion    = "champion"
	AwardRunnerUp    = "runner_up"
	AwardThird       = "third"
	AwardEliteDancer = "elite_dancer"
	AwardSpecialGold = "special_gold"
	AwardGold        = "gold"
	AwardSilver      = "silver"
)

// 成绩状态。
const (
	ResultStatusPublished = "published"
	ResultStatusCorrected = "corrected"
	ResultStatusVoided    = "voided"
)

// 评委打分轮次。
const (
	RoundRegular = "regular"
	RoundFinal   = "final"
)

// 总决赛资格来源与状态。
const (
	QualSourceAutoDirect   = "auto_direct"
	QualSourceManualDirect = "manual_direct"
	QualSourcePoints       = "points"
	QualSourceManual       = "manual"
	QualStatusValid        = "valid"
	QualStatusCanceled     = "canceled"
)

// 奖金状态。
const (
	PrizeStatusPending = "pending"
	PrizeStatusGranted = "granted"
	PrizeStatusSkipped = "skipped"
)

// 积分晋级名额与最高计入场次。
const (
	advanceQuota     = 20
	maxCountedEvents = 3
)

// Board 是赛季榜单。
type Board struct {
	ID          uuid.UUID
	SeasonID    uuid.UUID
	Level       string
	DanceType   string
	Status      string
	PublishedAt *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Result 是成绩记录。
type Result struct {
	ID                      uuid.UUID
	EventID                 uuid.UUID
	BoardID                 uuid.UUID
	PlayerID                uuid.UUID
	InstitutionID           *uuid.UUID
	InstitutionNameSnapshot *string
	Award                   string
	RegularTotal            *float64
	FinalTotal              *float64
	Points                  int
	PrizeAmount             int64
	AdvancedToFinal         bool
	Remark                  *string
	Status                  string
	ImportBatch             *string
	CreatedByAdminID        *uuid.UUID
	Scores                  []*ResultScore
	CreatedAt               time.Time
	UpdatedAt               time.Time
}

// ResultScore 是评委打分记录（只追加）。
type ResultScore struct {
	ID        uuid.UUID
	ResultID  uuid.UUID
	Round     string
	JudgeNo   int
	Score     float64
	CreatedAt time.Time
}

// PlayerPoint 是选手积分快照。
type PlayerPoint struct {
	ID           uuid.UUID
	SeasonID     uuid.UUID
	BoardID      uuid.UUID
	PlayerID     uuid.UUID
	TotalPoints  int
	UsedEventIDs string
	Rank         *int
	DisplayName  *string
	Hidden       bool
	ComputedAt   *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// PlayerPointView 是后台榜单积分视图（含选手基础信息）。
type PlayerPointView struct {
	Point      *PlayerPoint
	PlayerName string
	PlayerNo   string
	AvatarPath *string
}

// InstitutionPoint 是机构年度榜快照。
type InstitutionPoint struct {
	ID              uuid.UUID
	SeasonID        uuid.UUID
	InstitutionName string
	TotalPoints     int
	PlayerCount     int
	Rank            *int
	ComputedAt      *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// FinalQualification 是总决赛资格名单记录。
type FinalQualification struct {
	ID               uuid.UUID
	SeasonID         uuid.UUID
	BoardID          uuid.UUID
	PlayerID         uuid.UUID
	Source           string
	Reason           *string
	Status           string
	CreatedByAdminID *uuid.UUID
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Prize 是奖金明细单。
type Prize struct {
	ID              uuid.UUID
	SeasonID        uuid.UUID
	EventID         *uuid.UUID
	BoardID         *uuid.UUID
	PlayerID        *uuid.UUID
	InstitutionName *string
	Award           string
	Amount          int64
	Status          string
	GrantedAt       *time.Time
	GranteeNote     *string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// ScoreInput 是成绩录入的单个评委分。
type ScoreInput struct {
	Round   string
	JudgeNo int
	Score   float64
}

// ScorePublishRow 是成绩发布行输入。
type ScorePublishRow struct {
	PlayerID                uuid.UUID
	Award                   string
	AdvancedToFinal         bool
	Remark                  *string
	InstitutionNameSnapshot *string
	RegularTotal            *float64
	FinalTotal              *float64
	Scores                  []*ScoreInput
}

// ResultCorrection 是成绩纠错输入。
type ResultCorrection struct {
	Award           string
	AdvancedToFinal bool
	Remark          *string
	RegularTotal    *float64
	FinalTotal      *float64
	Scores          []*ScoreInput
}

// BoardFilter 是榜单列表筛选。
type BoardFilter struct {
	SeasonID  *uuid.UUID
	Level     string
	DanceType string
	Status    string
}

// ResultFilter 是成绩列表筛选。
type ResultFilter struct {
	EventID   *uuid.UUID
	BoardID   *uuid.UUID
	SeasonID  *uuid.UUID
	PlayerID  *uuid.UUID
	Level     string
	DanceType string
	Status    string
}

// PlayerPointFilter 是积分快照筛选。
type PlayerPointFilter struct {
	SeasonID      *uuid.UUID
	BoardID       *uuid.UUID
	IncludeHidden bool
}

// QualificationFilter 是资格名单筛选。
type QualificationFilter struct {
	SeasonID *uuid.UUID
	BoardID  *uuid.UUID
	PlayerID *uuid.UUID
	Status   string
}

// QualificationCandidate 是资格重算候选。
type QualificationCandidate struct {
	PlayerID uuid.UUID
	Reason   string
}

// PrizeFilter 是奖金列表筛选。
type PrizeFilter struct {
	SeasonID *uuid.UUID
	EventID  *uuid.UUID
	Status   string
}

// SeasonEvent 是榜单计算需要的赛事信息。
type SeasonEvent struct {
	ID               uuid.UUID
	Name             string
	Level            string
	EventDate        *time.Time
	ExcludeFromPrize bool
	ScoreRules       string
	PrizeRules       string
}

// SeasonInfo 是当前赛季信息。
type SeasonInfo struct {
	ID   uuid.UUID
	Name string
}

// PublicRankingEntry 是公开榜单条目。
type PublicRankingEntry struct {
	PointID     uuid.UUID
	PlayerID    uuid.UUID
	Rank        *int
	Name        string
	AvatarURL   string
	TotalPoints int
	IsDirect    bool
}

// PublicRanking 是公开榜单结果。
type PublicRanking struct {
	Board     *Board
	UpdatedAt *time.Time
	Direct    []*PublicRankingEntry
	Ranking   []*PublicRankingEntry
}

// PublicInstitutionRow 是公开机构榜行。
type PublicInstitutionRow struct {
	Rank        int
	Name        string
	TotalPoints int
	PlayerCount int
	Honor       string
}

// PublicInstitutionRanking 是公开机构榜结果。
type PublicInstitutionRanking struct {
	UpdatedAt    *time.Time
	Institutions []*PublicInstitutionRow
}

// DancerEvent 是选手积分详情中的场次成绩。
type DancerEvent struct {
	EventName string
	EventDate *time.Time
	Level     string
	Award     string
	Points    int
}

// DancerQualification 是选手晋级信息。
type DancerQualification struct {
	Type   string
	Source string
}

// PublicDancerDetail 是选手积分详情。
type PublicDancerDetail struct {
	Point         *PlayerPoint
	PlayerID      uuid.UUID
	Rank          *int
	TotalPoints   int
	Name          string
	AvatarURL     string
	Board         *Board
	CountedEvents []*DancerEvent
	History       []*DancerEvent
	Honors        []string
	Qualification *DancerQualification
}

// RankingRepo 是榜单、成绩、积分与奖金的持久化接口，由 data 层实现。
type RankingRepo interface {
	FindBoardByID(context.Context, uuid.UUID) (*Board, error)
	FindBoardByKey(context.Context, uuid.UUID, string, string) (*Board, error)
	ListBoards(context.Context, *BoardFilter) ([]*Board, error)
	CreateBoard(context.Context, *Board) (*Board, error)
	PublishBoard(context.Context, uuid.UUID, time.Time) (*Board, error)

	ListResults(context.Context, *ResultFilter) ([]*Result, error)
	FindResultByID(context.Context, uuid.UUID) (*Result, error)
	PublishResults(context.Context, uuid.UUID, uuid.UUID, []*Result, time.Time) ([]*Result, error)
	CorrectResult(context.Context, uuid.UUID, *Result, []*ResultScore, time.Time) (*Result, error)

	ListPlayerPoints(context.Context, *PlayerPointFilter) ([]*PlayerPoint, error)
	FindPlayerPoint(context.Context, uuid.UUID) (*PlayerPoint, error)
	UpdatePlayerPointVisibility(context.Context, uuid.UUID, *string, bool, *bool) (*PlayerPoint, error)
	SavePlayerPointsSnapshot(context.Context, uuid.UUID, uuid.UUID, []*PlayerPoint) error

	ListQualifications(context.Context, *QualificationFilter) ([]*FinalQualification, error)
	ReconcileQualifications(context.Context, uuid.UUID, uuid.UUID, []*QualificationCandidate, []*QualificationCandidate, time.Time) error
	CreateQualification(context.Context, *FinalQualification) (*FinalQualification, error)
	CancelQualification(context.Context, uuid.UUID, time.Time) (*FinalQualification, error)

	SaveInstitutionPoints(context.Context, uuid.UUID, []*InstitutionPoint) error
	ListInstitutionPoints(context.Context, uuid.UUID) ([]*InstitutionPoint, error)

	ReconcileEventPrizes(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, []*Prize, time.Time) error
	ReconcileInstitutionPrizes(context.Context, uuid.UUID, []*Prize, time.Time) error
	ListPrizes(context.Context, *PrizeFilter) ([]*Prize, error)
	FindPrizeByID(context.Context, uuid.UUID) (*Prize, error)
	UpdatePrizeAmount(context.Context, uuid.UUID, int64, *string, time.Time) (*Prize, error)
	GrantPrize(context.Context, uuid.UUID, *string, time.Time) (*Prize, error)

	ListSeasonEvents(context.Context, uuid.UUID) ([]*SeasonEvent, error)
	ResolveCurrentSeason(context.Context) (*SeasonInfo, error)
}

// RankingUsecase 负责榜单、成绩、积分计算、晋级与奖金业务规则。
type RankingUsecase struct {
	repo     RankingRepo
	seasons  seasonbiz.SeasonRepo
	events   eventbiz.EventRepo
	players  playerbiz.PlayerRepo
	settings systembiz.SettingRepo
	recorder audit.Recorder
}

// NewRankingUsecase 创建榜单用例。
func NewRankingUsecase(
	repo RankingRepo,
	seasons seasonbiz.SeasonRepo,
	events eventbiz.EventRepo,
	players playerbiz.PlayerRepo,
	settings systembiz.SettingRepo,
	recorder audit.Recorder,
) *RankingUsecase {
	return &RankingUsecase{
		repo: repo, seasons: seasons, events: events, players: players,
		settings: settings, recorder: recorder,
	}
}
