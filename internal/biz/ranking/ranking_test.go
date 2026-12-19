package ranking

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	rankingv1 "github.com/welcomemonth/uwum-elite/api/ranking/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
)

// ---- 测试替身 ----

type fakeSeasonRepo struct {
	items map[uuid.UUID]*seasonbiz.Season
}

func (r *fakeSeasonRepo) FindByID(_ context.Context, id uuid.UUID) (*seasonbiz.Season, error) {
	s, ok := r.items[id]
	if !ok {
		return nil, seasonbiz.ErrSeasonNotFound
	}
	cp := *s
	return &cp, nil
}
func (r *fakeSeasonRepo) ListSeasons(context.Context, ...biz.ListOption) ([]*seasonbiz.Season, error) {
	return nil, nil
}
func (r *fakeSeasonRepo) CreateSeason(context.Context, *seasonbiz.Season) (*seasonbiz.Season, error) {
	return nil, nil
}
func (r *fakeSeasonRepo) UpdateSeason(context.Context, *seasonbiz.Season) (*seasonbiz.Season, error) {
	return nil, nil
}
func (r *fakeSeasonRepo) DeleteSeason(context.Context, uuid.UUID) error { return nil }
func (r *fakeSeasonRepo) ActivateSeason(context.Context, uuid.UUID, time.Time) (*seasonbiz.Season, error) {
	return nil, nil
}
func (r *fakeSeasonRepo) ArchiveSeason(context.Context, uuid.UUID, time.Time) (*seasonbiz.Season, error) {
	return nil, nil
}

type fakeEventRepo struct {
	items map[uuid.UUID]*eventbiz.Event
}

func (r *fakeEventRepo) FindByID(_ context.Context, id uuid.UUID) (*eventbiz.Event, error) {
	e, ok := r.items[id]
	if !ok {
		return nil, eventbiz.ErrEventNotFound
	}
	cp := *e
	return &cp, nil
}
func (r *fakeEventRepo) ListEvents(context.Context, ...biz.ListOption) ([]*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) CreateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) UpdateEvent(context.Context, *eventbiz.Event) (*eventbiz.Event, error) {
	return nil, nil
}
func (r *fakeEventRepo) DeleteEvent(context.Context, uuid.UUID) error { return nil }

type fakePlayerRepo struct {
	items map[uuid.UUID]*playerbiz.Player
}

func (r *fakePlayerRepo) FindByID(_ context.Context, id uuid.UUID) (*playerbiz.Player, error) {
	p, ok := r.items[id]
	if !ok {
		return nil, playerbiz.ErrPlayerNotFound
	}
	cp := *p
	return &cp, nil
}
func (r *fakePlayerRepo) FindByPlayerNo(context.Context, string) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakePlayerRepo) FindByIDCardHash(context.Context, string) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakePlayerRepo) ListPlayers(context.Context, ...biz.ListOption) ([]*playerbiz.Player, error) {
	return nil, nil
}
func (r *fakePlayerRepo) CreatePlayer(context.Context, *playerbiz.Player) (*playerbiz.Player, error) {
	return nil, nil
}
func (r *fakePlayerRepo) UpdatePlayer(context.Context, *playerbiz.Player) (*playerbiz.Player, error) {
	return nil, nil
}

type qualReconcileCall struct {
	seasonID   uuid.UUID
	boardID    uuid.UUID
	autoDirect []*QualificationCandidate
	points     []*QualificationCandidate
}

type fakeRankingRepo struct {
	boards        map[uuid.UUID]*Board
	results       map[uuid.UUID]*Result
	points        map[uuid.UUID]*PlayerPoint
	quals         map[uuid.UUID]*FinalQualification
	instPoints    []*InstitutionPoint
	prizes        map[uuid.UUID]*Prize
	seasonEvents  []*SeasonEvent
	currentSeason *SeasonInfo

	publishCalls int
	correctCalls int
	savedPoints  map[string][]*PlayerPoint
	qualCalls    []qualReconcileCall
	savedInst    []*InstitutionPoint
	eventPrizes  []*Prize
	instPrizes   []*Prize
}

func newFakeRankingRepo() *fakeRankingRepo {
	return &fakeRankingRepo{
		boards:      make(map[uuid.UUID]*Board),
		results:     make(map[uuid.UUID]*Result),
		points:      make(map[uuid.UUID]*PlayerPoint),
		quals:       make(map[uuid.UUID]*FinalQualification),
		prizes:      make(map[uuid.UUID]*Prize),
		savedPoints: make(map[string][]*PlayerPoint),
	}
}

func (r *fakeRankingRepo) FindBoardByID(_ context.Context, id uuid.UUID) (*Board, error) {
	b, ok := r.boards[id]
	if !ok {
		return nil, ErrBoardNotFound
	}
	cp := *b
	return &cp, nil
}
func (r *fakeRankingRepo) FindBoardByKey(_ context.Context, seasonID uuid.UUID, level, danceType string) (*Board, error) {
	for _, b := range r.boards {
		if b.SeasonID == seasonID && b.Level == level && b.DanceType == danceType {
			cp := *b
			return &cp, nil
		}
	}
	return nil, ErrBoardNotFound
}
func (r *fakeRankingRepo) ListBoards(_ context.Context, filter *BoardFilter) ([]*Board, error) {
	out := make([]*Board, 0)
	for _, b := range r.boards {
		if filter != nil {
			if filter.SeasonID != nil && b.SeasonID != *filter.SeasonID {
				continue
			}
			if filter.Level != "" && b.Level != filter.Level {
				continue
			}
			if filter.DanceType != "" && b.DanceType != filter.DanceType {
				continue
			}
			if filter.Status != "" && b.Status != filter.Status {
				continue
			}
		}
		cp := *b
		out = append(out, &cp)
	}
	return out, nil
}
func (r *fakeRankingRepo) CreateBoard(_ context.Context, b *Board) (*Board, error) {
	for _, existing := range r.boards {
		if existing.SeasonID == b.SeasonID && existing.Level == b.Level && existing.DanceType == b.DanceType {
			return nil, ErrBoardAlreadyExists
		}
	}
	created := *b
	if created.ID == uuid.Nil {
		created.ID = uuid.New()
	}
	r.boards[created.ID] = &created
	out := created
	return &out, nil
}
func (r *fakeRankingRepo) PublishBoard(_ context.Context, id uuid.UUID, now time.Time) (*Board, error) {
	b, ok := r.boards[id]
	if !ok {
		return nil, ErrBoardNotFound
	}
	if b.PublishedAt == nil {
		t := now
		b.PublishedAt = &t
	}
	cp := *b
	return &cp, nil
}
func (r *fakeRankingRepo) ListResults(_ context.Context, filter *ResultFilter) ([]*Result, error) {
	out := make([]*Result, 0)
	for _, res := range r.results {
		if filter != nil {
			if filter.EventID != nil && res.EventID != *filter.EventID {
				continue
			}
			if filter.BoardID != nil && res.BoardID != *filter.BoardID {
				continue
			}
			if filter.PlayerID != nil && res.PlayerID != *filter.PlayerID {
				continue
			}
			if filter.Status != "" && res.Status != filter.Status {
				continue
			}
		}
		cp := *res
		out = append(out, &cp)
	}
	return out, nil
}
func (r *fakeRankingRepo) FindResultByID(_ context.Context, id uuid.UUID) (*Result, error) {
	res, ok := r.results[id]
	if !ok {
		return nil, ErrResultNotFound
	}
	cp := *res
	return &cp, nil
}
func (r *fakeRankingRepo) PublishResults(_ context.Context, eventID, boardID uuid.UUID, results []*Result, now time.Time) ([]*Result, error) {
	r.publishCalls++
	for _, res := range results {
		for _, existing := range r.results {
			if existing.EventID == eventID && existing.BoardID == boardID && existing.PlayerID == res.PlayerID && existing.Status == ResultStatusPublished {
				return nil, ErrResultAlreadyPublished
			}
		}
		created := *res
		created.ID = uuid.New()
		created.EventID = eventID
		created.BoardID = boardID
		created.CreatedAt = now
		created.UpdatedAt = now
		if len(res.Scores) > 0 {
			created.Scores = make([]*ResultScore, 0, len(res.Scores))
			for _, sc := range res.Scores {
				cp := *sc
				cp.ID = uuid.New()
				cp.ResultID = created.ID
				cp.CreatedAt = now
				created.Scores = append(created.Scores, &cp)
			}
		}
		r.results[created.ID] = &created
	}
	out := make([]*Result, 0, len(results))
	for _, res := range results {
		for _, created := range r.results {
			if created.EventID == eventID && created.BoardID == boardID && created.PlayerID == res.PlayerID && created.Status == ResultStatusPublished {
				cp := *created
				out = append(out, &cp)
			}
		}
	}
	return out, nil
}
func (r *fakeRankingRepo) CorrectResult(_ context.Context, oldID uuid.UUID, replacement *Result, scores []*ResultScore, now time.Time) (*Result, error) {
	r.correctCalls++
	old, ok := r.results[oldID]
	if !ok {
		return nil, ErrResultNotFound
	}
	old.Status = ResultStatusCorrected
	old.UpdatedAt = now
	created := *replacement
	created.ID = uuid.New()
	created.Status = ResultStatusPublished
	created.CreatedAt = now
	created.UpdatedAt = now
	created.Scores = make([]*ResultScore, 0, len(scores))
	for _, sc := range scores {
		cp := *sc
		cp.ID = uuid.New()
		cp.ResultID = created.ID
		cp.CreatedAt = now
		created.Scores = append(created.Scores, &cp)
	}
	r.results[created.ID] = &created
	cp := created
	return &cp, nil
}
func (r *fakeRankingRepo) ListPlayerPoints(_ context.Context, filter *PlayerPointFilter) ([]*PlayerPoint, error) {
	out := make([]*PlayerPoint, 0)
	for _, p := range r.points {
		if filter != nil {
			if filter.SeasonID != nil && p.SeasonID != *filter.SeasonID {
				continue
			}
			if filter.BoardID != nil && p.BoardID != *filter.BoardID {
				continue
			}
			if !filter.IncludeHidden && p.Hidden {
				continue
			}
		}
		cp := *p
		out = append(out, &cp)
	}
	return out, nil
}
func (r *fakeRankingRepo) FindPlayerPoint(_ context.Context, id uuid.UUID) (*PlayerPoint, error) {
	p, ok := r.points[id]
	if !ok {
		return nil, ErrPlayerPointNotFound
	}
	cp := *p
	return &cp, nil
}
func (r *fakeRankingRepo) UpdatePlayerPointVisibility(_ context.Context, id uuid.UUID, displayName *string, setDisplayName bool, hidden *bool) (*PlayerPoint, error) {
	p, ok := r.points[id]
	if !ok {
		return nil, ErrPlayerPointNotFound
	}
	if setDisplayName {
		p.DisplayName = displayName
	}
	if hidden != nil {
		p.Hidden = *hidden
	}
	cp := *p
	return &cp, nil
}
func (r *fakeRankingRepo) SavePlayerPointsSnapshot(_ context.Context, seasonID, boardID uuid.UUID, points []*PlayerPoint) error {
	key := seasonID.String() + ":" + boardID.String()
	copied := make([]*PlayerPoint, 0, len(points))
	for id, p := range r.points {
		if p.SeasonID == seasonID && p.BoardID == boardID {
			delete(r.points, id)
		}
	}
	for _, p := range points {
		cp := *p
		if cp.ID == uuid.Nil {
			for _, old := range r.points {
				_ = old
			}
			cp.ID = uuid.New()
		}
		cp.SeasonID = seasonID
		cp.BoardID = boardID
		r.points[cp.ID] = &cp
		copied = append(copied, &cp)
	}
	r.savedPoints[key] = copied
	return nil
}
func (r *fakeRankingRepo) ListQualifications(_ context.Context, filter *QualificationFilter) ([]*FinalQualification, error) {
	out := make([]*FinalQualification, 0)
	for _, q := range r.quals {
		if filter != nil {
			if filter.SeasonID != nil && q.SeasonID != *filter.SeasonID {
				continue
			}
			if filter.BoardID != nil && q.BoardID != *filter.BoardID {
				continue
			}
			if filter.PlayerID != nil && q.PlayerID != *filter.PlayerID {
				continue
			}
			if filter.Status != "" && q.Status != filter.Status {
				continue
			}
		}
		cp := *q
		out = append(out, &cp)
	}
	return out, nil
}
func (r *fakeRankingRepo) ReconcileQualifications(_ context.Context, seasonID, boardID uuid.UUID, autoDirect, points []*QualificationCandidate, now time.Time) error {
	a := append([]*QualificationCandidate(nil), autoDirect...)
	p := append([]*QualificationCandidate(nil), points...)
	r.qualCalls = append(r.qualCalls, qualReconcileCall{seasonID: seasonID, boardID: boardID, autoDirect: a, points: p})
	// 简化模拟：清空该榜单 valid 行后重建（manual 保留）
	for id, q := range r.quals {
		if q.SeasonID == seasonID && q.BoardID == boardID && q.Status == QualStatusValid && q.Source != QualSourceManual && q.Source != QualSourceManualDirect {
			delete(r.quals, id)
		}
	}
	for _, c := range autoDirect {
		r.quals[uuid.New()] = &FinalQualification{
			ID: uuid.New(), SeasonID: seasonID, BoardID: boardID, PlayerID: c.PlayerID,
			Source: QualSourceAutoDirect, Reason: strPtr(c.Reason), Status: QualStatusValid,
		}
	}
	for _, c := range points {
		r.quals[uuid.New()] = &FinalQualification{
			ID: uuid.New(), SeasonID: seasonID, BoardID: boardID, PlayerID: c.PlayerID,
			Source: QualSourcePoints, Reason: strPtr(c.Reason), Status: QualStatusValid,
		}
	}
	return nil
}
func (r *fakeRankingRepo) CreateQualification(_ context.Context, q *FinalQualification) (*FinalQualification, error) {
	for _, existing := range r.quals {
		if existing.SeasonID == q.SeasonID && existing.BoardID == q.BoardID &&
			existing.PlayerID == q.PlayerID && existing.Status == QualStatusValid {
			return nil, ErrQualificationAlreadyExists
		}
	}
	created := *q
	if created.ID == uuid.Nil {
		created.ID = uuid.New()
	}
	if created.Status == "" {
		created.Status = QualStatusValid
	}
	r.quals[created.ID] = &created
	out := created
	return &out, nil
}
func (r *fakeRankingRepo) CancelQualification(_ context.Context, id uuid.UUID, now time.Time) (*FinalQualification, error) {
	q, ok := r.quals[id]
	if !ok {
		return nil, ErrQualificationNotFound
	}
	q.Status = QualStatusCanceled
	q.UpdatedAt = now
	cp := *q
	return &cp, nil
}
func (r *fakeRankingRepo) SaveInstitutionPoints(_ context.Context, seasonID uuid.UUID, points []*InstitutionPoint) error {
	kept := make([]*InstitutionPoint, 0)
	for _, p := range r.instPoints {
		if p.SeasonID != seasonID {
			kept = append(kept, p)
		}
	}
	for _, p := range points {
		cp := *p
		if cp.ID == uuid.Nil {
			cp.ID = uuid.New()
		}
		kept = append(kept, &cp)
	}
	r.instPoints = kept
	r.savedInst = points
	return nil
}
func (r *fakeRankingRepo) ListInstitutionPoints(_ context.Context, seasonID uuid.UUID) ([]*InstitutionPoint, error) {
	out := make([]*InstitutionPoint, 0)
	for _, p := range r.instPoints {
		if p.SeasonID == seasonID {
			cp := *p
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (r *fakeRankingRepo) ReconcileEventPrizes(_ context.Context, seasonID, eventID, boardID uuid.UUID, prizes []*Prize, now time.Time) error {
	r.eventPrizes = append([]*Prize(nil), prizes...)
	for _, p := range prizes {
		created := *p
		created.ID = uuid.New()
		created.SeasonID = seasonID
		created.EventID = &eventID
		created.BoardID = &boardID
		created.Status = PrizeStatusPending
		if created.PlayerID != nil {
			for id, old := range r.prizes {
				if old.EventID != nil && *old.EventID == eventID && old.BoardID != nil && *old.BoardID == boardID &&
					old.PlayerID != nil && *old.PlayerID == *created.PlayerID && old.Status == PrizeStatusPending {
					delete(r.prizes, id)
				}
			}
		}
		r.prizes[created.ID] = &created
	}
	return nil
}
func (r *fakeRankingRepo) ReconcileInstitutionPrizes(_ context.Context, seasonID uuid.UUID, prizes []*Prize, now time.Time) error {
	r.instPrizes = append([]*Prize(nil), prizes...)
	for _, p := range prizes {
		created := *p
		created.ID = uuid.New()
		created.SeasonID = seasonID
		created.Status = PrizeStatusPending
		r.prizes[created.ID] = &created
	}
	return nil
}
func (r *fakeRankingRepo) ListPrizes(_ context.Context, filter *PrizeFilter) ([]*Prize, error) {
	out := make([]*Prize, 0)
	for _, p := range r.prizes {
		if filter != nil {
			if filter.SeasonID != nil && p.SeasonID != *filter.SeasonID {
				continue
			}
			if filter.EventID != nil && (p.EventID == nil || *p.EventID != *filter.EventID) {
				continue
			}
			if filter.Status != "" && p.Status != filter.Status {
				continue
			}
		}
		cp := *p
		out = append(out, &cp)
	}
	return out, nil
}
func (r *fakeRankingRepo) FindPrizeByID(_ context.Context, id uuid.UUID) (*Prize, error) {
	p, ok := r.prizes[id]
	if !ok {
		return nil, ErrPrizeNotFound
	}
	cp := *p
	return &cp, nil
}
func (r *fakeRankingRepo) UpdatePrizeAmount(_ context.Context, id uuid.UUID, amount int64, note *string, now time.Time) (*Prize, error) {
	p, ok := r.prizes[id]
	if !ok {
		return nil, ErrPrizeNotFound
	}
	p.Amount = amount
	if note != nil {
		p.GranteeNote = note
	}
	p.UpdatedAt = now
	cp := *p
	return &cp, nil
}
func (r *fakeRankingRepo) GrantPrize(_ context.Context, id uuid.UUID, note *string, now time.Time) (*Prize, error) {
	p, ok := r.prizes[id]
	if !ok {
		return nil, ErrPrizeNotFound
	}
	p.Status = PrizeStatusGranted
	t := now
	p.GrantedAt = &t
	if note != nil {
		p.GranteeNote = note
	}
	p.UpdatedAt = now
	cp := *p
	return &cp, nil
}
func (r *fakeRankingRepo) ListSeasonEvents(_ context.Context, seasonID uuid.UUID) ([]*SeasonEvent, error) {
	out := make([]*SeasonEvent, 0)
	for _, e := range r.seasonEvents {
		cp := *e
		out = append(out, &cp)
	}
	return out, nil
}
func (r *fakeRankingRepo) ResolveCurrentSeason(context.Context) (*SeasonInfo, error) {
	if r.currentSeason == nil {
		return nil, seasonbiz.ErrSeasonNotFound
	}
	cp := *r.currentSeason
	return &cp, nil
}

func requireRankingReason(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("期望返回错误 %s，实际为 nil", want)
	}
	if got := errors.Reason(err); got != want {
		t.Fatalf("期望 reason=%s，实际=%s（err=%v）", want, got, err)
	}
}

func strPtr(s string) *string   { return &s }
func boolPtr(b bool) *bool      { return &b }
func f64Ptr(v float64) *float64 { return &v }

type rankingEnv struct {
	uc        *RankingUsecase
	repo      *fakeRankingRepo
	seasons   *fakeSeasonRepo
	events    *fakeEventRepo
	players   *fakePlayerRepo
	settings  *fakeSeasonSettingRepo
	seasonID  uuid.UUID
	eventID   uuid.UUID
	boardID   uuid.UUID
	playerIDs [3]uuid.UUID
}

func newRankingEnv(t *testing.T) *rankingEnv {
	t.Helper()
	seasonID := uuid.New()
	eventID := uuid.New()
	boardID := uuid.New()
	p1, p2, p3 := uuid.New(), uuid.New(), uuid.New()
	scoreRules := `{"base_points":{"champion":100,"runner_up":80,"third":60},"level_weights":{"grade_a":1.0,"super":1.5},"size_bands":[{"min_players":3,"factor":1.5},{"min_players":0,"factor":1.0}]}`
	prizeRules := `{"grade_a":{"threshold":3,"high":{"champion":200000},"low":{"champion":100000}},"super":{"threshold":2,"high":{"champion":300000,"runner_up":150000},"low":{"champion":200000,"runner_up":100000}},"institution":{"top3":1000000}}`
	seasons := &fakeSeasonRepo{items: map[uuid.UUID]*seasonbiz.Season{
		seasonID: {ID: seasonID, Name: "2027 赛季", Status: seasonbiz.SeasonStatusActive},
	}}
	events := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{
		eventID: {
			ID: eventID, SeasonID: seasonID, Name: "2027 甲级赛", Level: eventbiz.EventLevelGradeA,
			ScoreRules: scoreRules, PrizeRules: prizeRules,
		},
	}}
	players := &fakePlayerRepo{items: map[uuid.UUID]*playerbiz.Player{
		p1: {ID: p1, PlayerNo: "aaaaaaaa", Name: "张三"},
		p2: {ID: p2, PlayerNo: "bbbbbbbb", Name: "李四"},
		p3: {ID: p3, PlayerNo: "cccccccc", Name: "王五"},
	}}
	repo := newFakeRankingRepo()
	repo.boards[boardID] = &Board{
		ID: boardID, SeasonID: seasonID, Level: LevelU13, DanceType: DanceTypeClassical, Status: BoardStatusActive,
	}
	repo.seasonEvents = []*SeasonEvent{{
		ID: eventID, Name: "2027 甲级赛", Level: eventbiz.EventLevelGradeA,
		ScoreRules: scoreRules, PrizeRules: prizeRules,
	}}
	repo.currentSeason = &SeasonInfo{ID: seasonID, Name: "2027 赛季"}
	settings := newFakeSeasonSettingRepo()
	uc := NewRankingUsecase(repo, seasons, events, players, settings, nil)
	return &rankingEnv{
		uc: uc, repo: repo, seasons: seasons, events: events, players: players, settings: settings,
		seasonID: seasonID, eventID: eventID, boardID: boardID,
		playerIDs: [3]uuid.UUID{p1, p2, p3},
	}
}

func TestCreateBoard_Validation(t *testing.T) {
	env := newRankingEnv(t)
	ctx := context.Background()

	_, err := env.uc.CreateBoard(ctx, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())

	// 赛季不存在
	_, err = env.uc.CreateBoard(ctx, &Board{SeasonID: uuid.New(), Level: LevelU11, DanceType: DanceTypeClassical})
	requireRankingReason(t, err, errors.Reason(seasonbiz.ErrSeasonNotFound))

	// 非法级别/舞种
	_, err = env.uc.CreateBoard(ctx, &Board{SeasonID: env.seasonID, Level: "U99", DanceType: DanceTypeClassical})
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())
	_, err = env.uc.CreateBoard(ctx, &Board{SeasonID: env.seasonID, Level: LevelU11, DanceType: "ballet"})
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())

	// 已存在 (season, level, dance_type)
	_, err = env.uc.CreateBoard(ctx, &Board{SeasonID: env.seasonID, Level: LevelU13, DanceType: DanceTypeClassical})
	requireRankingReason(t, err, rankingv1.ErrorReason_RANKING_BOARD_ALREADY_EXISTS.String())

	// 正常创建：默认 active，未发布
	created, err := env.uc.CreateBoard(ctx, &Board{SeasonID: env.seasonID, Level: LevelU11, DanceType: DanceTypeFolk})
	if err != nil {
		t.Fatalf("创建榜单失败: %v", err)
	}
	if created.ID == uuid.Nil || created.Status != BoardStatusActive || created.PublishedAt != nil {
		t.Fatalf("创建结果异常: %+v", created)
	}
	// 发布
	published, err := env.uc.PublishBoard(ctx, created.ID)
	if err != nil || published.PublishedAt == nil {
		t.Fatalf("发布榜单失败: %+v err=%v", published, err)
	}
	_, err = env.uc.PublishBoard(ctx, uuid.New())
	requireRankingReason(t, err, rankingv1.ErrorReason_RANKING_BOARD_NOT_FOUND.String())
}

func TestPublishEventScores_PointsPrizesAndRecalc(t *testing.T) {
	env := newRankingEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	rows := []*ScorePublishRow{
		{
			PlayerID: env.playerIDs[0], Award: "champion", AdvancedToFinal: true,
			InstitutionNameSnapshot: strPtr("小天鹅"),
			Scores: []*ScoreInput{
				{Round: RoundRegular, JudgeNo: 1, Score: 90},
				{Round: RoundRegular, JudgeNo: 2, Score: 95},
				{Round: RoundFinal, JudgeNo: 1, Score: 96},
			},
		},
		{PlayerID: env.playerIDs[1], Award: "runner_up", InstitutionNameSnapshot: strPtr("小天鹅")},
		{PlayerID: env.playerIDs[2], Award: "third", InstitutionNameSnapshot: strPtr("另一机构")},
	}
	results, err := env.uc.PublishEventScores(ctx, env.eventID, env.boardID, rows, strPtr("batch-1"), &env.playerIDs[0])
	if err != nil {
		t.Fatalf("发布成绩失败: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("应返回 3 条成绩，实际=%d", len(results))
	}
	byPlayer := make(map[uuid.UUID]*Result)
	for _, r := range results {
		byPlayer[r.PlayerID] = r
	}
	p1 := byPlayer[env.playerIDs[0]]
	if p1 == nil || p1.Points != 150 || p1.PrizeAmount != 200000 {
		t.Fatalf("冠军积分/奖金异常: %+v", p1)
	}
	if p1.RegularTotal == nil || math.Abs(*p1.RegularTotal-185) > 0.001 {
		t.Fatalf("常规赛总分应由评委分求和为 185: %v", p1.RegularTotal)
	}
	if p1.FinalTotal == nil || math.Abs(*p1.FinalTotal-96) > 0.001 {
		t.Fatalf("决赛总分应为 96: %v", p1.FinalTotal)
	}
	if len(p1.Scores) != 3 || p1.Status != ResultStatusPublished || p1.ImportBatch == nil || *p1.ImportBatch != "batch-1" {
		t.Fatalf("成绩明细/状态异常: %+v", p1)
	}
	if p2 := byPlayer[env.playerIDs[1]]; p2 == nil || p2.Points != 120 || p2.PrizeAmount != 0 {
		t.Fatalf("亚军积分/奖金异常: %+v", p2)
	}
	if p3 := byPlayer[env.playerIDs[2]]; p3 == nil || p3.Points != 90 {
		t.Fatalf("季军积分异常: %+v", p3)
	}

	// 榜单积分快照：排名、最高积分、used_event_ids
	key := env.seasonID.String() + ":" + env.boardID.String()
	saved := env.repo.savedPoints[key]
	if len(saved) != 3 {
		t.Fatalf("应保存 3 条选手积分快照，实际=%d", len(saved))
	}
	pointsByPlayer := make(map[uuid.UUID]*PlayerPoint)
	for _, p := range saved {
		pointsByPlayer[p.PlayerID] = p
	}
	if got := pointsByPlayer[env.playerIDs[0]]; got == nil || got.Rank == nil || *got.Rank != 1 || got.TotalPoints != 150 {
		t.Fatalf("榜首快照异常: %+v", got)
	}
	if got := pointsByPlayer[env.playerIDs[1]]; got == nil || got.Rank == nil || *got.Rank != 2 || got.TotalPoints != 120 {
		t.Fatalf("第二名快照异常: %+v", got)
	}
	var used []string
	if got := pointsByPlayer[env.playerIDs[0]]; got == nil || json.Unmarshal([]byte(got.UsedEventIDs), &used) != nil || len(used) != 1 || used[0] != env.eventID.String() {
		t.Fatalf("used_event_ids 异常: %+v", got)
	}

	// 直通卡 + 积分资格
	if len(env.repo.qualCalls) != 1 {
		t.Fatalf("应调用资格重算一次，实际=%d", len(env.repo.qualCalls))
	}
	call := env.repo.qualCalls[0]
	if len(call.autoDirect) != 1 || call.autoDirect[0].PlayerID != env.playerIDs[0] {
		t.Fatalf("甲级赛冠军应自动直通: %+v", call.autoDirect)
	}
	if len(call.points) != 2 {
		t.Fatalf("积分晋级应排除直通选手后取其余 2 人: %+v", call.points)
	}

	// 奖金明细单
	if len(env.repo.eventPrizes) != 1 || env.repo.eventPrizes[0].PlayerID == nil ||
		*env.repo.eventPrizes[0].PlayerID != env.playerIDs[0] || env.repo.eventPrizes[0].Amount != 200000 {
		t.Fatalf("赛事奖金核算异常: %+v", env.repo.eventPrizes)
	}

	// 机构积分：小天鹅 270（2 人），另一机构 90（1 人）
	if len(env.repo.savedInst) != 2 {
		t.Fatalf("机构积分应 2 条，实际=%d", len(env.repo.savedInst))
	}
	if env.repo.savedInst[0].InstitutionName != "小天鹅" || env.repo.savedInst[0].TotalPoints != 270 ||
		env.repo.savedInst[0].PlayerCount != 2 || env.repo.savedInst[0].Rank == nil || *env.repo.savedInst[0].Rank != 1 {
		t.Fatalf("机构积分第一名异常: %+v", env.repo.savedInst[0])
	}
	if len(env.repo.instPrizes) != 2 {
		t.Fatalf("机构奖金应有前 2 名（不足 3 名）: %+v", env.repo.instPrizes)
	}
	_ = now

	// 已发布过同一赛事榜单后再次发布应冲突
	_, err = env.uc.PublishEventScores(ctx, env.eventID, env.boardID, rows, nil, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_RESULT_ALREADY_PUBLISHED.String())

	// 参数校验
	invalidRows := []struct {
		name string
		rows []*ScorePublishRow
	}{
		{"空行", nil},
		{"非法奖项", []*ScorePublishRow{{PlayerID: env.playerIDs[0], Award: "winner"}}},
		{"同一选手重复", []*ScorePublishRow{{PlayerID: env.playerIDs[0], Award: "champion"}, {PlayerID: env.playerIDs[0], Award: "runner_up"}}},
		{"非法轮次", []*ScorePublishRow{{PlayerID: env.playerIDs[0], Award: "champion", Scores: []*ScoreInput{{Round: "semi", JudgeNo: 1, Score: 90}}}}},
		{"评委序号非法", []*ScorePublishRow{{PlayerID: env.playerIDs[0], Award: "champion", Scores: []*ScoreInput{{Round: RoundRegular, JudgeNo: 0, Score: 90}}}}},
	}
	for _, tc := range invalidRows {
		t.Run(tc.name, func(t *testing.T) {
			_, err := env.uc.PublishEventScores(ctx, env.eventID, env.boardID, tc.rows, nil, nil)
			requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())
		})
	}
	_, err = env.uc.PublishEventScores(ctx, env.eventID, uuid.New(), rows, nil, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_RANKING_BOARD_NOT_FOUND.String())
	_, err = env.uc.PublishEventScores(ctx, uuid.New(), env.boardID, rows, nil, nil)
	requireRankingReason(t, err, errors.Reason(eventbiz.ErrEventNotFound))
	_, err = env.uc.PublishEventScores(ctx, env.eventID, env.boardID, []*ScorePublishRow{{PlayerID: uuid.New(), Award: "champion"}}, nil, nil)
	requireRankingReason(t, err, errors.Reason(playerbiz.ErrPlayerNotFound))
}

func TestCorrectResultAndPrizes(t *testing.T) {
	env := newRankingEnv(t)
	ctx := context.Background()
	rows := []*ScorePublishRow{
		{PlayerID: env.playerIDs[0], Award: "champion"},
		{PlayerID: env.playerIDs[1], Award: "runner_up"},
		{PlayerID: env.playerIDs[2], Award: "third", Scores: []*ScoreInput{{Round: RoundRegular, JudgeNo: 1, Score: 88}}, RegularTotal: f64Ptr(99)},
	}
	results, err := env.uc.PublishEventScores(ctx, env.eventID, env.boardID, rows, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var oldThird *Result
	for _, r := range results {
		if r.PlayerID == env.playerIDs[2] {
			oldThird = r
		}
	}
	if oldThird == nil {
		t.Fatal("未找到季军成绩")
	}
	if oldThird.RegularTotal == nil || math.Abs(*oldThird.RegularTotal-88) > 0.001 {
		t.Fatalf("有评委分时应以评委分求和覆盖总分: %v", oldThird.RegularTotal)
	}

	// 纠错：季军改为亚军，备注原因；无评委分时复制旧评委分
	p1Result := results[0]
	if p1Result.PlayerID != env.playerIDs[0] {
		for _, r := range results {
			if r.PlayerID == env.playerIDs[0] {
				p1Result = r
			}
		}
	}
	_ = p1Result
	p3New, err := env.uc.CorrectResult(ctx, oldThird.ID, &ResultCorrection{
		Award: "runner_up", AdvancedToFinal: true, Remark: strPtr(" 成绩更正 "),
	}, nil)
	if err != nil {
		t.Fatalf("成绩纠错失败: %v", err)
	}
	if p3New.ID == oldThird.ID || p3New.Award != "runner_up" || p3New.Points != 120 || !p3New.AdvancedToFinal {
		t.Fatalf("纠错后成绩异常: %+v", p3New)
	}
	if p3New.Remark == nil || *p3New.Remark != "成绩更正" {
		t.Fatalf("纠错备注异常: %+v", p3New.Remark)
	}
	if len(p3New.Scores) != 1 || p3New.RegularTotal == nil || math.Abs(*p3New.RegularTotal-88) > 0.001 {
		t.Fatalf("纠错应复制原评委分与总分: %+v", p3New)
	}
	oldAfter, _ := env.repo.FindResultByID(ctx, oldThird.ID)
	if oldAfter.Status != ResultStatusCorrected {
		t.Fatalf("旧成绩应置 corrected: %+v", oldAfter)
	}
	// 纠错后榜单重算：P3 积分 120，与 P2 同分按 player_id 升序
	key := env.seasonID.String() + ":" + env.boardID.String()
	saved := env.repo.savedPoints[key]
	var p3Point *PlayerPoint
	for _, p := range saved {
		if p.PlayerID == env.playerIDs[2] {
			p3Point = p
		}
	}
	if p3Point == nil || p3Point.TotalPoints != 120 {
		t.Fatalf("纠错后 P3 积分快照异常: %+v", p3Point)
	}

	// 错误场景
	_, err = env.uc.CorrectResult(ctx, uuid.New(), &ResultCorrection{Award: "champion"}, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_RESULT_NOT_FOUND.String())
	_, err = env.uc.CorrectResult(ctx, oldThird.ID, &ResultCorrection{Award: "champion"}, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_RESULT_STATUS.String())
	_, err = env.uc.CorrectResult(ctx, p3New.ID, &ResultCorrection{Award: "winner"}, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())

	// 奖金操作：调整金额（仅 pending）、登记发放（仅 pending）
	prizes, err := env.uc.ListPrizes(ctx, &PrizeFilter{SeasonID: &env.seasonID})
	if err != nil || len(prizes) == 0 {
		t.Fatalf("奖金列表异常: %+v err=%v", prizes, err)
	}
	var pendingEventPrize *Prize
	for _, p := range prizes {
		if p.EventID != nil && *p.EventID == env.eventID {
			pendingEventPrize = p
			break
		}
	}
	if pendingEventPrize == nil {
		t.Fatal("未找到赛事奖金")
	}
	adjusted, err := env.uc.UpdatePrizeAmount(ctx, pendingEventPrize.ID, 250000, strPtr("人工调整"))
	if err != nil || adjusted.Amount != 250000 || adjusted.GranteeNote == nil || *adjusted.GranteeNote != "人工调整" {
		t.Fatalf("调整奖金失败: %+v err=%v", adjusted, err)
	}
	_, err = env.uc.UpdatePrizeAmount(ctx, pendingEventPrize.ID, -1, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())
	_, err = env.uc.UpdatePrizeAmount(ctx, uuid.New(), 100, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_PRIZE_NOT_FOUND.String())

	granted, err := env.uc.GrantPrize(ctx, pendingEventPrize.ID, strPtr("现场发放"))
	if err != nil || granted.Status != PrizeStatusGranted || granted.GrantedAt == nil {
		t.Fatalf("登记发放失败: %+v err=%v", granted, err)
	}
	_, err = env.uc.GrantPrize(ctx, pendingEventPrize.ID, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_PRIZE_STATUS.String())
	_, err = env.uc.UpdatePrizeAmount(ctx, pendingEventPrize.ID, 100, nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_PRIZE_STATUS.String())
}

func TestManualQualifications(t *testing.T) {
	env := newRankingEnv(t)
	ctx := context.Background()

	created, err := env.uc.AddManualQualification(ctx, env.seasonID, env.boardID, env.playerIDs[2], " 组委会增补 ", &env.playerIDs[0])
	if err != nil {
		t.Fatalf("手动增补资格失败: %v", err)
	}
	if created.Source != QualSourceManual || created.Status != QualStatusValid ||
		created.Reason == nil || *created.Reason != "组委会增补" {
		t.Fatalf("手动资格结果异常: %+v", created)
	}
	_, err = env.uc.AddManualQualification(ctx, env.seasonID, env.boardID, env.playerIDs[2], "重复", nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_QUALIFICATION_ALREADY_EXISTS.String())
	_, err = env.uc.AddManualQualification(ctx, env.seasonID, env.boardID, env.playerIDs[1], " ", nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())
	_, err = env.uc.AddManualQualification(ctx, uuid.New(), env.boardID, env.playerIDs[1], "原因", nil)
	requireRankingReason(t, err, errors.Reason(seasonbiz.ErrSeasonNotFound))
	_, err = env.uc.AddManualQualification(ctx, env.seasonID, uuid.New(), env.playerIDs[1], "原因", nil)
	requireRankingReason(t, err, rankingv1.ErrorReason_RANKING_BOARD_NOT_FOUND.String())
	_, err = env.uc.AddManualQualification(ctx, env.seasonID, env.boardID, uuid.New(), "原因", nil)
	requireRankingReason(t, err, errors.Reason(playerbiz.ErrPlayerNotFound))

	canceled, err := env.uc.CancelQualification(ctx, created.ID)
	if err != nil || canceled.Status != QualStatusCanceled {
		t.Fatalf("取消资格失败: %+v err=%v", canceled, err)
	}
	_, err = env.uc.CancelQualification(ctx, uuid.New())
	requireRankingReason(t, err, rankingv1.ErrorReason_QUALIFICATION_NOT_FOUND.String())
}

func TestPublicRankingAndDancer(t *testing.T) {
	env := newRankingEnv(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	pub := now
	env.repo.boards[env.boardID].PublishedAt = &pub

	// 三个选手：P1 可见化名，P2 隐藏，P3 可见
	env.players.items[env.playerIDs[0]].AvatarPath = strPtr("avatars/aaa/a.jpg")
	point1 := &PlayerPoint{ID: uuid.New(), SeasonID: env.seasonID, BoardID: env.boardID, PlayerID: env.playerIDs[0], TotalPoints: 150, Rank: intPtr(1), DisplayName: strPtr("化名张三"), UsedEventIDs: `["` + env.eventID.String() + `"]`, ComputedAt: &now}
	point2 := &PlayerPoint{ID: uuid.New(), SeasonID: env.seasonID, BoardID: env.boardID, PlayerID: env.playerIDs[1], TotalPoints: 120, Hidden: true, UsedEventIDs: `["` + env.eventID.String() + `"]`, ComputedAt: &now}
	point3 := &PlayerPoint{ID: uuid.New(), SeasonID: env.seasonID, BoardID: env.boardID, PlayerID: env.playerIDs[2], TotalPoints: 90, Rank: intPtr(2), UsedEventIDs: `[]`, ComputedAt: &now}
	for _, p := range []*PlayerPoint{point1, point2, point3} {
		cp := *p
		env.repo.points[p.ID] = &cp
	}
	// 资格：P1 直通、P2 直通（隐藏应过滤）、P3 积分
	env.repo.quals[uuid.New()] = &FinalQualification{ID: uuid.New(), SeasonID: env.seasonID, BoardID: env.boardID, PlayerID: env.playerIDs[0], Source: QualSourceAutoDirect, Reason: strPtr("甲级赛第一名直通"), Status: QualStatusValid}
	env.repo.quals[uuid.New()] = &FinalQualification{ID: uuid.New(), SeasonID: env.seasonID, BoardID: env.boardID, PlayerID: env.playerIDs[1], Source: QualSourceManualDirect, Status: QualStatusValid}
	env.repo.quals[uuid.New()] = &FinalQualification{ID: uuid.New(), SeasonID: env.seasonID, BoardID: env.boardID, PlayerID: env.playerIDs[2], Source: QualSourcePoints, Reason: strPtr("积分榜前20晋级"), Status: QualStatusValid}
	// P1 成绩：两场
	event2 := uuid.New()
	env.repo.seasonEvents = append(env.repo.seasonEvents, &SeasonEvent{ID: event2, Name: "2027 超级赛", Level: eventbiz.EventLevelSuper})
	env.repo.results[uuid.New()] = &Result{ID: uuid.New(), EventID: env.eventID, BoardID: env.boardID, PlayerID: env.playerIDs[0], Award: "champion", Points: 120, Status: ResultStatusPublished}
	env.repo.results[uuid.New()] = &Result{ID: uuid.New(), EventID: event2, BoardID: env.boardID, PlayerID: env.playerIDs[0], Award: "runner_up", Points: 30, Status: ResultStatusPublished}
	// 机构榜：4 行验证荣誉
	env.repo.instPoints = []*InstitutionPoint{
		{ID: uuid.New(), SeasonID: env.seasonID, InstitutionName: "机构A", TotalPoints: 500, PlayerCount: 5, Rank: intPtr(1), ComputedAt: &now},
		{ID: uuid.New(), SeasonID: env.seasonID, InstitutionName: "机构D", TotalPoints: 300, PlayerCount: 3, Rank: intPtr(4), ComputedAt: &now},
		{ID: uuid.New(), SeasonID: env.seasonID, InstitutionName: "机构K", TotalPoints: 100, PlayerCount: 1, Rank: intPtr(11), ComputedAt: &now},
	}

	ranking, err := env.uc.PublicRanking(ctx, LevelU13, DanceTypeClassical, &env.seasonID)
	if err != nil {
		t.Fatalf("公开榜单失败: %v", err)
	}
	if ranking.Board.ID != env.boardID || ranking.UpdatedAt == nil {
		t.Fatalf("榜单元信息异常: %+v", ranking)
	}
	if len(ranking.Direct) != 1 || ranking.Direct[0].PlayerID != env.playerIDs[0] || ranking.Direct[0].Name != "化名张三" {
		t.Fatalf("直通榜应只含 P1 且使用展示名: %+v", ranking.Direct)
	}
	if ranking.Direct[0].AvatarURL != "/static/avatars/aaa/a.jpg" {
		t.Fatalf("头像 URL 异常: %q", ranking.Direct[0].AvatarURL)
	}
	if len(ranking.Ranking) != 2 {
		t.Fatalf("积分榜应排除隐藏选手: %+v", ranking.Ranking)
	}
	if ranking.Ranking[0].PlayerID != env.playerIDs[0] || !ranking.Ranking[0].IsDirect || *ranking.Ranking[0].Rank != 1 {
		t.Fatalf("积分榜第一名异常: %+v", ranking.Ranking[0])
	}
	if ranking.Ranking[1].PlayerID != env.playerIDs[2] || ranking.Ranking[1].IsDirect || *ranking.Ranking[1].Rank != 2 {
		t.Fatalf("积分榜第二名异常: %+v", ranking.Ranking[1])
	}

	// 机构年度榜荣誉
	inst, err := env.uc.PublicInstitutionRanking(ctx, &env.seasonID)
	if err != nil || len(inst.Institutions) != 3 {
		t.Fatalf("机构榜失败: %+v err=%v", inst, err)
	}
	if inst.Institutions[0].Honor != "elite_3" || inst.Institutions[1].Honor != "top_10" || inst.Institutions[2].Honor != "" {
		t.Fatalf("机构榜荣誉映射异常: %+v", inst.Institutions)
	}

	// 选手积分详情
	detail, err := env.uc.PublicDancer(ctx, point1.ID)
	if err != nil {
		t.Fatalf("选手积分详情失败: %v", err)
	}
	if detail.Name != "化名张三" || detail.Board == nil || detail.Board.Level != LevelU13 || detail.Rank == nil || *detail.Rank != 1 || detail.TotalPoints != 150 {
		t.Fatalf("选手详情基础字段异常: %+v", detail)
	}
	if len(detail.CountedEvents) != 1 || detail.CountedEvents[0].EventName != "2027 甲级赛" || detail.CountedEvents[0].Award != "champion" || detail.CountedEvents[0].Points != 120 {
		t.Fatalf("计入场次异常: %+v", detail.CountedEvents)
	}
	if len(detail.History) != 2 || detail.History[0].Award != "champion" && detail.History[1].Award != "champion" {
		t.Fatalf("历史成绩异常: %+v", detail.History)
	}
	if len(detail.Honors) != 2 || !containsString(detail.Honors, "冠军") || !containsString(detail.Honors, "亚军") {
		t.Fatalf("荣誉异常: %+v", detail.Honors)
	}
	if detail.Qualification == nil || detail.Qualification.Type != "direct" || detail.Qualification.Source != "甲级赛第一名直通" {
		t.Fatalf("晋级信息异常: %+v", detail.Qualification)
	}
	_, err = env.uc.PublicDancer(ctx, point2.ID)
	requireRankingReason(t, err, rankingv1.ErrorReason_PLAYER_POINT_NOT_FOUND.String())
	_, err = env.uc.PublicDancer(ctx, uuid.New())
	requireRankingReason(t, err, rankingv1.ErrorReason_PLAYER_POINT_NOT_FOUND.String())

	// 未发布榜单 / 未知榜单 / 非法参数
	pub2 := env.repo.boards[env.boardID]
	pub2.PublishedAt = nil
	_, err = env.uc.PublicRanking(ctx, LevelU13, DanceTypeClassical, &env.seasonID)
	requireRankingReason(t, err, rankingv1.ErrorReason_RANKING_BOARD_NOT_PUBLISHED.String())
	pub2.PublishedAt = &pub
	_, err = env.uc.PublicRanking(ctx, LevelU15, DanceTypeClassical, &env.seasonID)
	requireRankingReason(t, err, rankingv1.ErrorReason_RANKING_BOARD_NOT_FOUND.String())
	_, err = env.uc.PublicRanking(ctx, "U99", DanceTypeClassical, &env.seasonID)
	requireRankingReason(t, err, rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String())
}

func intPtr(v int) *int { return &v }

func containsString(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(s, target) {
			return true
		}
	}
	return false
}
