package data

import (
	"context"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	rankingbiz "github.com/welcomemonth/uwum-elite/internal/biz/ranking"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	entboard "github.com/welcomemonth/uwum-elite/internal/data/ent/board"
	entevent "github.com/welcomemonth/uwum-elite/internal/data/ent/event"
	entfinalqual "github.com/welcomemonth/uwum-elite/internal/data/ent/finalqualification"
	entinstitutionpoint "github.com/welcomemonth/uwum-elite/internal/data/ent/institutionpoint"
	entplayerpoint "github.com/welcomemonth/uwum-elite/internal/data/ent/playerpoint"
	entprize "github.com/welcomemonth/uwum-elite/internal/data/ent/prize"
	entresult "github.com/welcomemonth/uwum-elite/internal/data/ent/result"
	entresultscore "github.com/welcomemonth/uwum-elite/internal/data/ent/resultscore"
	entseason "github.com/welcomemonth/uwum-elite/internal/data/ent/season"
)

func toBizBoard(po *ent.Board) *rankingbiz.Board {
	if po == nil {
		return nil
	}
	return &rankingbiz.Board{
		ID: po.ID, SeasonID: po.SeasonID, Level: po.Level, DanceType: po.DanceType,
		Status: po.Status, PublishedAt: po.PublishedAt, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}
}

func toBizResultScore(po *ent.ResultScore) *rankingbiz.ResultScore {
	if po == nil {
		return nil
	}
	return &rankingbiz.ResultScore{
		ID: po.ID, ResultID: po.ResultID, Round: po.Round, JudgeNo: po.JudgeNo,
		Score: po.Score, CreatedAt: po.CreatedAt,
	}
}

func toBizResult(po *ent.Result, scores []*ent.ResultScore) *rankingbiz.Result {
	if po == nil {
		return nil
	}
	out := &rankingbiz.Result{
		ID: po.ID, EventID: po.EventID, BoardID: po.BoardID, PlayerID: po.PlayerID,
		InstitutionID: po.InstitutionID, InstitutionNameSnapshot: po.InstitutionNameSnapshot,
		Award: po.Award, RegularTotal: po.RegularTotal, FinalTotal: po.FinalTotal,
		Points: po.Points, PrizeAmount: po.PrizeAmount, AdvancedToFinal: po.AdvancedToFinal,
		Remark: po.Remark, Status: po.Status, ImportBatch: po.ImportBatch,
		CreatedByAdminID: po.CreatedByAdminID, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}
	out.Scores = make([]*rankingbiz.ResultScore, 0, len(scores))
	for _, sc := range scores {
		out.Scores = append(out.Scores, toBizResultScore(sc))
	}
	return out
}

func toBizPlayerPoint(po *ent.PlayerPoint) *rankingbiz.PlayerPoint {
	if po == nil {
		return nil
	}
	return &rankingbiz.PlayerPoint{
		ID: po.ID, SeasonID: po.SeasonID, BoardID: po.BoardID, PlayerID: po.PlayerID,
		TotalPoints: po.TotalPoints, UsedEventIDs: po.UsedEventIds, Rank: po.Rank,
		DisplayName: po.DisplayName, Hidden: po.Hidden, ComputedAt: po.ComputedAt,
		CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}
}

func toBizInstitutionPoint(po *ent.InstitutionPoint) *rankingbiz.InstitutionPoint {
	if po == nil {
		return nil
	}
	return &rankingbiz.InstitutionPoint{
		ID: po.ID, SeasonID: po.SeasonID, InstitutionName: po.InstitutionName,
		TotalPoints: po.TotalPoints, PlayerCount: po.PlayerCount, Rank: po.Rank,
		ComputedAt: po.ComputedAt, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}
}

func toBizQualification(po *ent.FinalQualification) *rankingbiz.FinalQualification {
	if po == nil {
		return nil
	}
	return &rankingbiz.FinalQualification{
		ID: po.ID, SeasonID: po.SeasonID, BoardID: po.BoardID, PlayerID: po.PlayerID,
		Source: po.Source, Reason: po.Reason, Status: po.Status,
		CreatedByAdminID: po.CreatedByAdminID, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}
}

func toBizPrize(po *ent.Prize) *rankingbiz.Prize {
	if po == nil {
		return nil
	}
	return &rankingbiz.Prize{
		ID: po.ID, SeasonID: po.SeasonID, EventID: po.EventID, BoardID: po.BoardID,
		PlayerID: po.PlayerID, InstitutionName: po.InstitutionName, Award: po.Award,
		Amount: po.Amount, Status: po.Status, GrantedAt: po.GrantedAt,
		GranteeNote: po.GranteeNote, CreatedAt: po.CreatedAt, UpdatedAt: po.UpdatedAt,
	}
}

func mapBoardConstraintError(err error) error {
	if ent.IsConstraintError(err) {
		return rankingbiz.ErrBoardAlreadyExists
	}
	return err
}

func mapResultConstraintError(err error) error {
	if !ent.IsConstraintError(err) {
		return err
	}
	if strings.Contains(err.Error(), "result_scores") || strings.Contains(err.Error(), "judge_no") {
		return err
	}
	if strings.Contains(err.Error(), "results") || strings.Contains(err.Error(), "published") {
		return rankingbiz.ErrResultAlreadyPublished
	}
	return err
}

func mapQualificationConstraintError(err error) error {
	if ent.IsConstraintError(err) {
		return rankingbiz.ErrQualificationAlreadyExists
	}
	return err
}

// rankingRepo 实现 rankingbiz.RankingRepo。
type rankingRepo struct {
	data *Data
}

// NewRankingRepo 创建榜单仓储，返回接口类型以保持依赖倒置。
func NewRankingRepo(data *Data) rankingbiz.RankingRepo {
	return &rankingRepo{data: data}
}

// ---- 榜单 ----

func (r *rankingRepo) FindBoardByID(ctx context.Context, id uuid.UUID) (*rankingbiz.Board, error) {
	po, err := r.data.db.Board.Query().Where(entboard.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrBoardNotFound
		}
		return nil, err
	}
	return toBizBoard(po), nil
}

func (r *rankingRepo) FindBoardByKey(ctx context.Context, seasonID uuid.UUID, level, danceType string) (*rankingbiz.Board, error) {
	po, err := r.data.db.Board.Query().
		Where(entboard.SeasonIDEQ(seasonID), entboard.LevelEQ(level), entboard.DanceTypeEQ(danceType)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrBoardNotFound
		}
		return nil, err
	}
	return toBizBoard(po), nil
}

func (r *rankingRepo) ListBoards(ctx context.Context, filter *rankingbiz.BoardFilter) ([]*rankingbiz.Board, error) {
	query := r.data.db.Board.Query()
	if filter != nil {
		if filter.SeasonID != nil {
			query = query.Where(entboard.SeasonIDEQ(*filter.SeasonID))
		}
		if filter.Level != "" {
			query = query.Where(entboard.LevelEQ(filter.Level))
		}
		if filter.DanceType != "" {
			query = query.Where(entboard.DanceTypeEQ(filter.DanceType))
		}
		if filter.Status != "" {
			query = query.Where(entboard.StatusEQ(filter.Status))
		}
	}
	pos, err := query.Order(entboard.ByCreatedAt(sql.OrderAsc()), entboard.ByID(sql.OrderAsc())).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*rankingbiz.Board, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizBoard(po))
	}
	return out, nil
}

func (r *rankingRepo) CreateBoard(ctx context.Context, b *rankingbiz.Board) (*rankingbiz.Board, error) {
	po, err := r.data.db.Board.Create().
		SetSeasonID(b.SeasonID).
		SetLevel(b.Level).
		SetDanceType(b.DanceType).
		SetStatus(b.Status).
		SetNillablePublishedAt(b.PublishedAt).
		Save(ctx)
	if err != nil {
		return nil, mapBoardConstraintError(err)
	}
	return toBizBoard(po), nil
}

func (r *rankingRepo) PublishBoard(ctx context.Context, id uuid.UUID, now time.Time) (*rankingbiz.Board, error) {
	po, err := r.data.db.Board.Query().Where(entboard.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrBoardNotFound
		}
		return nil, err
	}
	if po.PublishedAt == nil {
		po, err = r.data.db.Board.UpdateOneID(id).SetPublishedAt(now).SetUpdatedAt(now).Save(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, rankingbiz.ErrBoardNotFound
			}
			return nil, err
		}
	}
	return toBizBoard(po), nil
}

// ---- 成绩与评委分 ----

func (r *rankingRepo) scoresByResultIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]*ent.ResultScore, error) {
	out := make(map[uuid.UUID][]*ent.ResultScore, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	pos, err := r.data.db.ResultScore.Query().
		Where(entresultscore.ResultIDIn(ids...)).
		Order(entresultscore.ByCreatedAt(sql.OrderAsc()), entresultscore.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	for _, po := range pos {
		out[po.ResultID] = append(out[po.ResultID], po)
	}
	return out, nil
}

func (r *rankingRepo) ListResults(ctx context.Context, filter *rankingbiz.ResultFilter) ([]*rankingbiz.Result, error) {
	query := r.data.db.Result.Query()
	if filter != nil {
		if filter.EventID != nil {
			query = query.Where(entresult.EventIDEQ(*filter.EventID))
		}
		if filter.BoardID != nil {
			query = query.Where(entresult.BoardIDEQ(*filter.BoardID))
		}
		if filter.PlayerID != nil {
			query = query.Where(entresult.PlayerIDEQ(*filter.PlayerID))
		}
		if filter.Status != "" {
			query = query.Where(entresult.StatusEQ(filter.Status))
		}
		if filter.SeasonID != nil {
			eventIDs, err := r.eventIDsBySeason(ctx, *filter.SeasonID)
			if err != nil {
				return nil, err
			}
			if len(eventIDs) == 0 {
				return []*rankingbiz.Result{}, nil
			}
			query = query.Where(entresult.EventIDIn(eventIDs...))
		}
		if filter.Level != "" || filter.DanceType != "" {
			boardQuery := r.data.db.Board.Query()
			if filter.Level != "" {
				boardQuery = boardQuery.Where(entboard.LevelEQ(filter.Level))
			}
			if filter.DanceType != "" {
				boardQuery = boardQuery.Where(entboard.DanceTypeEQ(filter.DanceType))
			}
			boards, err := boardQuery.All(ctx)
			if err != nil {
				return nil, err
			}
			if len(boards) == 0 {
				return []*rankingbiz.Result{}, nil
			}
			boardIDs := make([]uuid.UUID, 0, len(boards))
			for _, b := range boards {
				boardIDs = append(boardIDs, b.ID)
			}
			query = query.Where(entresult.BoardIDIn(boardIDs...))
		}
	}
	pos, err := query.Order(entresult.ByCreatedAt(sql.OrderAsc()), entresult.ByID(sql.OrderAsc())).All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(pos))
	for _, po := range pos {
		ids = append(ids, po.ID)
	}
	scores, err := r.scoresByResultIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*rankingbiz.Result, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizResult(po, scores[po.ID]))
	}
	return out, nil
}

func (r *rankingRepo) eventIDsBySeason(ctx context.Context, seasonID uuid.UUID) ([]uuid.UUID, error) {
	events, err := r.data.db.Event.Query().Where(entevent.SeasonIDEQ(seasonID)).All(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(events))
	for _, ev := range events {
		ids = append(ids, ev.ID)
	}
	return ids, nil
}

func (r *rankingRepo) FindResultByID(ctx context.Context, id uuid.UUID) (*rankingbiz.Result, error) {
	po, err := r.data.db.Result.Query().Where(entresult.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrResultNotFound
		}
		return nil, err
	}
	scores, err := r.scoresByResultIDs(ctx, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	return toBizResult(po, scores[id]), nil
}

func (r *rankingRepo) PublishResults(ctx context.Context, eventID, boardID uuid.UUID, results []*rankingbiz.Result, now time.Time) ([]*rankingbiz.Result, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }
	out := make([]*rankingbiz.Result, 0, len(results))
	for _, res := range results {
		create := tx.Result.Create().
			SetEventID(eventID).
			SetBoardID(boardID).
			SetPlayerID(res.PlayerID).
			SetNillableInstitutionID(res.InstitutionID).
			SetNillableInstitutionNameSnapshot(res.InstitutionNameSnapshot).
			SetAward(res.Award).
			SetNillableRegularTotal(res.RegularTotal).
			SetNillableFinalTotal(res.FinalTotal).
			SetPoints(res.Points).
			SetPrizeAmount(res.PrizeAmount).
			SetAdvancedToFinal(res.AdvancedToFinal).
			SetNillableRemark(res.Remark).
			SetStatus(res.Status).
			SetNillableImportBatch(res.ImportBatch).
			SetNillableCreatedByAdminID(res.CreatedByAdminID).
			SetCreatedAt(now).
			SetUpdatedAt(now)
		po, err := create.Save(ctx)
		if err != nil {
			rollback()
			return nil, mapResultConstraintError(err)
		}
		savedScores := make([]*ent.ResultScore, 0, len(res.Scores))
		for _, sc := range res.Scores {
			scorePO, err := tx.ResultScore.Create().
				SetResultID(po.ID).
				SetRound(sc.Round).
				SetJudgeNo(sc.JudgeNo).
				SetScore(sc.Score).
				SetCreatedAt(now).
				Save(ctx)
			if err != nil {
				rollback()
				return nil, mapResultConstraintError(err)
			}
			savedScores = append(savedScores, scorePO)
		}
		out = append(out, toBizResult(po, savedScores))
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *rankingRepo) CorrectResult(ctx context.Context, oldID uuid.UUID, replacement *rankingbiz.Result, scores []*rankingbiz.ResultScore, now time.Time) (*rankingbiz.Result, error) {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return nil, err
	}
	rollback := func() { _ = tx.Rollback() }
	old, err := tx.Result.Query().Where(entresult.IDEQ(oldID)).Only(ctx)
	if err != nil {
		rollback()
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrResultNotFound
		}
		return nil, err
	}
	if _, err := tx.Result.UpdateOneID(old.ID).
		SetStatus(rankingbiz.ResultStatusCorrected).
		SetUpdatedAt(now).
		Save(ctx); err != nil {
		rollback()
		return nil, err
	}
	create := tx.Result.Create().
		SetEventID(old.EventID).
		SetBoardID(old.BoardID).
		SetPlayerID(old.PlayerID).
		SetNillableInstitutionID(replacement.InstitutionID).
		SetNillableInstitutionNameSnapshot(replacement.InstitutionNameSnapshot).
		SetAward(replacement.Award).
		SetNillableRegularTotal(replacement.RegularTotal).
		SetNillableFinalTotal(replacement.FinalTotal).
		SetPoints(replacement.Points).
		SetPrizeAmount(replacement.PrizeAmount).
		SetAdvancedToFinal(replacement.AdvancedToFinal).
		SetNillableRemark(replacement.Remark).
		SetStatus(rankingbiz.ResultStatusPublished).
		SetNillableImportBatch(replacement.ImportBatch).
		SetNillableCreatedByAdminID(replacement.CreatedByAdminID).
		SetCreatedAt(now).
		SetUpdatedAt(now)
	po, err := create.Save(ctx)
	if err != nil {
		rollback()
		return nil, mapResultConstraintError(err)
	}
	savedScores := make([]*ent.ResultScore, 0, len(scores))
	for _, sc := range scores {
		scorePO, err := tx.ResultScore.Create().
			SetResultID(po.ID).
			SetRound(sc.Round).
			SetJudgeNo(sc.JudgeNo).
			SetScore(sc.Score).
			SetCreatedAt(now).
			Save(ctx)
		if err != nil {
			rollback()
			return nil, mapResultConstraintError(err)
		}
		savedScores = append(savedScores, scorePO)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return toBizResult(po, savedScores), nil
}

// ---- 选手积分快照 ----

func (r *rankingRepo) ListPlayerPoints(ctx context.Context, filter *rankingbiz.PlayerPointFilter) ([]*rankingbiz.PlayerPoint, error) {
	query := r.data.db.PlayerPoint.Query()
	if filter != nil {
		if filter.SeasonID != nil {
			query = query.Where(entplayerpoint.SeasonIDEQ(*filter.SeasonID))
		}
		if filter.BoardID != nil {
			query = query.Where(entplayerpoint.BoardIDEQ(*filter.BoardID))
		}
		if !filter.IncludeHidden {
			query = query.Where(entplayerpoint.HiddenEQ(false))
		}
	}
	pos, err := query.
		Order(entplayerpoint.ByTotalPoints(sql.OrderDesc()), entplayerpoint.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*rankingbiz.PlayerPoint, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizPlayerPoint(po))
	}
	return out, nil
}

func (r *rankingRepo) FindPlayerPoint(ctx context.Context, id uuid.UUID) (*rankingbiz.PlayerPoint, error) {
	po, err := r.data.db.PlayerPoint.Query().Where(entplayerpoint.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrPlayerPointNotFound
		}
		return nil, err
	}
	return toBizPlayerPoint(po), nil
}

func (r *rankingRepo) UpdatePlayerPointVisibility(ctx context.Context, id uuid.UUID, displayName *string, setDisplayName bool, hidden *bool) (*rankingbiz.PlayerPoint, error) {
	update := r.data.db.PlayerPoint.UpdateOneID(id)
	if setDisplayName {
		if displayName != nil {
			update.SetDisplayName(*displayName)
		} else {
			update.ClearDisplayName()
		}
	}
	if hidden != nil {
		update.SetHidden(*hidden)
	}
	update.SetUpdatedAt(time.Now())
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrPlayerPointNotFound
		}
		return nil, err
	}
	return toBizPlayerPoint(po), nil
}

func (r *rankingRepo) SavePlayerPointsSnapshot(ctx context.Context, seasonID, boardID uuid.UUID, points []*rankingbiz.PlayerPoint) error {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	rollback := func() { _ = tx.Rollback() }
	existing, err := tx.PlayerPoint.Query().
		Where(entplayerpoint.SeasonIDEQ(seasonID), entplayerpoint.BoardIDEQ(boardID)).
		All(ctx)
	if err != nil {
		rollback()
		return err
	}
	existingByPlayer := make(map[uuid.UUID]*ent.PlayerPoint, len(existing))
	for _, po := range existing {
		existingByPlayer[po.PlayerID] = po
	}
	desired := make(map[uuid.UUID]bool, len(points))
	now := time.Now()
	for _, p := range points {
		desired[p.PlayerID] = true
		if po, ok := existingByPlayer[p.PlayerID]; ok {
			update := tx.PlayerPoint.UpdateOneID(po.ID).
				SetTotalPoints(p.TotalPoints).
				SetUsedEventIds(p.UsedEventIDs).
				SetHidden(p.Hidden).
				SetNillableComputedAt(p.ComputedAt).
				SetUpdatedAt(now)
			if p.Rank != nil {
				update.SetRank(*p.Rank)
			} else {
				update.ClearRank()
			}
			if p.DisplayName != nil {
				update.SetDisplayName(*p.DisplayName)
			} else {
				update.ClearDisplayName()
			}
			if _, err := update.Save(ctx); err != nil {
				rollback()
				return err
			}
			continue
		}
		create := tx.PlayerPoint.Create().
			SetSeasonID(seasonID).
			SetBoardID(boardID).
			SetPlayerID(p.PlayerID).
			SetTotalPoints(p.TotalPoints).
			SetUsedEventIds(p.UsedEventIDs).
			SetHidden(p.Hidden).
			SetNillableComputedAt(p.ComputedAt)
		if p.Rank != nil {
			create.SetRank(*p.Rank)
		}
		if p.DisplayName != nil {
			create.SetDisplayName(*p.DisplayName)
		}
		if _, err := create.Save(ctx); err != nil {
			rollback()
			return err
		}
	}
	stale := make([]uuid.UUID, 0)
	for playerID, po := range existingByPlayer {
		if !desired[playerID] {
			stale = append(stale, po.ID)
		}
	}
	if len(stale) > 0 {
		if _, err := tx.PlayerPoint.Delete().Where(entplayerpoint.IDIn(stale...)).Exec(ctx); err != nil {
			rollback()
			return err
		}
	}
	return tx.Commit()
}

// ---- 总决赛资格 ----

func (r *rankingRepo) ListQualifications(ctx context.Context, filter *rankingbiz.QualificationFilter) ([]*rankingbiz.FinalQualification, error) {
	query := r.data.db.FinalQualification.Query()
	if filter != nil {
		if filter.SeasonID != nil {
			query = query.Where(entfinalqual.SeasonIDEQ(*filter.SeasonID))
		}
		if filter.BoardID != nil {
			query = query.Where(entfinalqual.BoardIDEQ(*filter.BoardID))
		}
		if filter.PlayerID != nil {
			query = query.Where(entfinalqual.PlayerIDEQ(*filter.PlayerID))
		}
		if filter.Status != "" {
			query = query.Where(entfinalqual.StatusEQ(filter.Status))
		}
	}
	pos, err := query.
		Order(entfinalqual.ByCreatedAt(sql.OrderAsc()), entfinalqual.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*rankingbiz.FinalQualification, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizQualification(po))
	}
	return out, nil
}

func (r *rankingRepo) ReconcileQualifications(ctx context.Context, seasonID, boardID uuid.UUID, autoDirect, points []*rankingbiz.QualificationCandidate, now time.Time) error {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	rollback := func() { _ = tx.Rollback() }
	existing, err := tx.FinalQualification.Query().
		Where(
			entfinalqual.SeasonIDEQ(seasonID),
			entfinalqual.BoardIDEQ(boardID),
			entfinalqual.StatusEQ(rankingbiz.QualStatusValid),
		).
		All(ctx)
	if err != nil {
		rollback()
		return err
	}
	validByPlayer := make(map[uuid.UUID]*ent.FinalQualification, len(existing))
	for _, po := range existing {
		validByPlayer[po.PlayerID] = po
	}
	autoSet := make(map[uuid.UUID]bool, len(autoDirect))
	pointsSet := make(map[uuid.UUID]bool, len(points))

	// 1. 自动直通：已有 points 升级为 auto_direct；手动资格保留
	for _, c := range autoDirect {
		autoSet[c.PlayerID] = true
		reason := c.Reason
		if ex, ok := validByPlayer[c.PlayerID]; ok {
			if ex.Source == rankingbiz.QualSourcePoints || ex.Source == rankingbiz.QualSourceAutoDirect {
				updated, err := tx.FinalQualification.UpdateOneID(ex.ID).
					SetSource(rankingbiz.QualSourceAutoDirect).
					SetNillableReason(&reason).
					SetUpdatedAt(now).
					Save(ctx)
				if err != nil {
					rollback()
					return err
				}
				validByPlayer[c.PlayerID] = updated
			}
			continue
		}
		created, err := tx.FinalQualification.Create().
			SetSeasonID(seasonID).
			SetBoardID(boardID).
			SetPlayerID(c.PlayerID).
			SetSource(rankingbiz.QualSourceAutoDirect).
			SetNillableReason(&reason).
			SetStatus(rankingbiz.QualStatusValid).
			SetCreatedAt(now).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			rollback()
			return mapQualificationConstraintError(err)
		}
		validByPlayer[c.PlayerID] = created
	}
	// 取消不再满足条件的自动直通
	for playerID, po := range validByPlayer {
		if po.Source != rankingbiz.QualSourceAutoDirect || autoSet[playerID] {
			continue
		}
		updated, err := tx.FinalQualification.UpdateOneID(po.ID).
			SetStatus(rankingbiz.QualStatusCanceled).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			rollback()
			return err
		}
		validByPlayer[playerID] = updated
	}

	// 2. 积分晋级：已有任意有效资格（直通/手动）则跳过
	for _, c := range points {
		pointsSet[c.PlayerID] = true
		if ex, ok := validByPlayer[c.PlayerID]; ok && ex.Status == rankingbiz.QualStatusValid {
			continue
		}
		reason := c.Reason
		created, err := tx.FinalQualification.Create().
			SetSeasonID(seasonID).
			SetBoardID(boardID).
			SetPlayerID(c.PlayerID).
			SetSource(rankingbiz.QualSourcePoints).
			SetNillableReason(&reason).
			SetStatus(rankingbiz.QualStatusValid).
			SetCreatedAt(now).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			rollback()
			return mapQualificationConstraintError(err)
		}
		validByPlayer[c.PlayerID] = created
	}
	// 取消不再在积分前 20 的积分资格（不影响已升级的 auto_direct / 手动资格）
	for playerID, po := range validByPlayer {
		if po.Source != rankingbiz.QualSourcePoints || pointsSet[playerID] {
			continue
		}
		if _, err := tx.FinalQualification.UpdateOneID(po.ID).
			SetStatus(rankingbiz.QualStatusCanceled).
			SetUpdatedAt(now).
			Save(ctx); err != nil {
			rollback()
			return err
		}
	}
	return tx.Commit()
}

func (r *rankingRepo) CreateQualification(ctx context.Context, q *rankingbiz.FinalQualification) (*rankingbiz.FinalQualification, error) {
	now := time.Now()
	po, err := r.data.db.FinalQualification.Create().
		SetSeasonID(q.SeasonID).
		SetBoardID(q.BoardID).
		SetPlayerID(q.PlayerID).
		SetSource(q.Source).
		SetNillableReason(q.Reason).
		SetStatus(q.Status).
		SetNillableCreatedByAdminID(q.CreatedByAdminID).
		SetCreatedAt(now).
		SetUpdatedAt(now).
		Save(ctx)
	if err != nil {
		return nil, mapQualificationConstraintError(err)
	}
	return toBizQualification(po), nil
}

func (r *rankingRepo) CancelQualification(ctx context.Context, id uuid.UUID, now time.Time) (*rankingbiz.FinalQualification, error) {
	po, err := r.data.db.FinalQualification.Query().Where(entfinalqual.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrQualificationNotFound
		}
		return nil, err
	}
	if po.Status != rankingbiz.QualStatusCanceled {
		po, err = r.data.db.FinalQualification.UpdateOneID(id).
			SetStatus(rankingbiz.QualStatusCanceled).
			SetUpdatedAt(now).
			Save(ctx)
		if err != nil {
			if ent.IsNotFound(err) {
				return nil, rankingbiz.ErrQualificationNotFound
			}
			return nil, err
		}
	}
	return toBizQualification(po), nil
}

// ---- 机构积分 ----

func (r *rankingRepo) SaveInstitutionPoints(ctx context.Context, seasonID uuid.UUID, points []*rankingbiz.InstitutionPoint) error {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	rollback := func() { _ = tx.Rollback() }
	existing, err := tx.InstitutionPoint.Query().Where(entinstitutionpoint.SeasonIDEQ(seasonID)).All(ctx)
	if err != nil {
		rollback()
		return err
	}
	existingByName := make(map[string]*ent.InstitutionPoint, len(existing))
	for _, po := range existing {
		existingByName[po.InstitutionName] = po
	}
	desired := make(map[string]bool, len(points))
	now := time.Now()
	for _, p := range points {
		desired[p.InstitutionName] = true
		if po, ok := existingByName[p.InstitutionName]; ok {
			update := tx.InstitutionPoint.UpdateOneID(po.ID).
				SetTotalPoints(p.TotalPoints).
				SetPlayerCount(p.PlayerCount).
				SetNillableComputedAt(p.ComputedAt).
				SetUpdatedAt(now)
			if p.Rank != nil {
				update.SetRank(*p.Rank)
			} else {
				update.ClearRank()
			}
			if _, err := update.Save(ctx); err != nil {
				rollback()
				return err
			}
			continue
		}
		create := tx.InstitutionPoint.Create().
			SetSeasonID(seasonID).
			SetInstitutionName(p.InstitutionName).
			SetTotalPoints(p.TotalPoints).
			SetPlayerCount(p.PlayerCount).
			SetNillableComputedAt(p.ComputedAt)
		if p.Rank != nil {
			create.SetRank(*p.Rank)
		}
		if _, err := create.Save(ctx); err != nil {
			rollback()
			return err
		}
	}
	stale := make([]uuid.UUID, 0)
	for name, po := range existingByName {
		if !desired[name] {
			stale = append(stale, po.ID)
		}
	}
	if len(stale) > 0 {
		if _, err := tx.InstitutionPoint.Delete().Where(entinstitutionpoint.IDIn(stale...)).Exec(ctx); err != nil {
			rollback()
			return err
		}
	}
	return tx.Commit()
}

func (r *rankingRepo) ListInstitutionPoints(ctx context.Context, seasonID uuid.UUID) ([]*rankingbiz.InstitutionPoint, error) {
	pos, err := r.data.db.InstitutionPoint.Query().
		Where(entinstitutionpoint.SeasonIDEQ(seasonID)).
		Order(entinstitutionpoint.ByTotalPoints(sql.OrderDesc()), entinstitutionpoint.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*rankingbiz.InstitutionPoint, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizInstitutionPoint(po))
	}
	return out, nil
}

// ---- 奖金 ----

func (r *rankingRepo) ReconcileEventPrizes(ctx context.Context, seasonID, eventID, boardID uuid.UUID, prizes []*rankingbiz.Prize, now time.Time) error {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	rollback := func() { _ = tx.Rollback() }
	existing, err := tx.Prize.Query().
		Where(entprize.EventIDEQ(eventID), entprize.BoardIDEQ(boardID)).
		All(ctx)
	if err != nil {
		rollback()
		return err
	}
	byPlayer := make(map[uuid.UUID]*ent.Prize, len(existing))
	for _, po := range existing {
		if po.PlayerID != nil {
			byPlayer[*po.PlayerID] = po
		}
	}
	desiredPlayers := make(map[uuid.UUID]bool, len(prizes))
	for _, p := range prizes {
		if p.PlayerID == nil {
			continue
		}
		pid := *p.PlayerID
		desiredPlayers[pid] = true
		if po, ok := byPlayer[pid]; ok {
			if po.Status != rankingbiz.PrizeStatusPending {
				continue // 已发放/已跳过不修改
			}
			if _, err := tx.Prize.UpdateOneID(po.ID).
				SetAward(p.Award).
				SetAmount(p.Amount).
				SetUpdatedAt(now).
				Save(ctx); err != nil {
				rollback()
				return err
			}
			continue
		}
		if _, err := tx.Prize.Create().
			SetSeasonID(seasonID).
			SetEventID(eventID).
			SetBoardID(boardID).
			SetPlayerID(pid).
			SetAward(p.Award).
			SetAmount(p.Amount).
			SetStatus(rankingbiz.PrizeStatusPending).
			SetCreatedAt(now).
			SetUpdatedAt(now).
			Save(ctx); err != nil {
			rollback()
			return err
		}
	}
	stale := make([]uuid.UUID, 0)
	for pid, po := range byPlayer {
		if !desiredPlayers[pid] && po.Status == rankingbiz.PrizeStatusPending {
			stale = append(stale, po.ID)
		}
	}
	if len(stale) > 0 {
		if _, err := tx.Prize.Delete().Where(entprize.IDIn(stale...)).Exec(ctx); err != nil {
			rollback()
			return err
		}
	}
	return tx.Commit()
}

func (r *rankingRepo) ReconcileInstitutionPrizes(ctx context.Context, seasonID uuid.UUID, prizes []*rankingbiz.Prize, now time.Time) error {
	tx, err := r.data.db.Tx(ctx)
	if err != nil {
		return err
	}
	rollback := func() { _ = tx.Rollback() }
	existing, err := tx.Prize.Query().
		Where(
			entprize.SeasonIDEQ(seasonID),
			entprize.EventIDIsNil(),
			entprize.PlayerIDIsNil(),
		).
		All(ctx)
	if err != nil {
		rollback()
		return err
	}
	byName := make(map[string]*ent.Prize, len(existing))
	for _, po := range existing {
		if po.InstitutionName != nil {
			byName[*po.InstitutionName] = po
		}
	}
	desired := make(map[string]bool, len(prizes))
	for _, p := range prizes {
		if p.InstitutionName == nil {
			continue
		}
		name := *p.InstitutionName
		desired[name] = true
		if po, ok := byName[name]; ok {
			if po.Status != rankingbiz.PrizeStatusPending {
				continue
			}
			if _, err := tx.Prize.UpdateOneID(po.ID).
				SetAward(p.Award).
				SetAmount(p.Amount).
				SetUpdatedAt(now).
				Save(ctx); err != nil {
				rollback()
				return err
			}
			continue
		}
		if _, err := tx.Prize.Create().
			SetSeasonID(seasonID).
			SetInstitutionName(name).
			SetAward(p.Award).
			SetAmount(p.Amount).
			SetStatus(rankingbiz.PrizeStatusPending).
			SetCreatedAt(now).
			SetUpdatedAt(now).
			Save(ctx); err != nil {
			rollback()
			return err
		}
	}
	stale := make([]uuid.UUID, 0)
	for name, po := range byName {
		if !desired[name] && po.Status == rankingbiz.PrizeStatusPending {
			stale = append(stale, po.ID)
		}
	}
	if len(stale) > 0 {
		if _, err := tx.Prize.Delete().Where(entprize.IDIn(stale...)).Exec(ctx); err != nil {
			rollback()
			return err
		}
	}
	return tx.Commit()
}

func (r *rankingRepo) ListPrizes(ctx context.Context, filter *rankingbiz.PrizeFilter) ([]*rankingbiz.Prize, error) {
	query := r.data.db.Prize.Query()
	if filter != nil {
		if filter.SeasonID != nil {
			query = query.Where(entprize.SeasonIDEQ(*filter.SeasonID))
		}
		if filter.EventID != nil {
			query = query.Where(entprize.EventIDEQ(*filter.EventID))
		}
		if filter.Status != "" {
			query = query.Where(entprize.StatusEQ(filter.Status))
		}
	}
	pos, err := query.
		Order(entprize.ByCreatedAt(sql.OrderAsc()), entprize.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*rankingbiz.Prize, 0, len(pos))
	for _, po := range pos {
		out = append(out, toBizPrize(po))
	}
	return out, nil
}

func (r *rankingRepo) FindPrizeByID(ctx context.Context, id uuid.UUID) (*rankingbiz.Prize, error) {
	po, err := r.data.db.Prize.Query().Where(entprize.IDEQ(id)).Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrPrizeNotFound
		}
		return nil, err
	}
	return toBizPrize(po), nil
}

func (r *rankingRepo) UpdatePrizeAmount(ctx context.Context, id uuid.UUID, amount int64, note *string, now time.Time) (*rankingbiz.Prize, error) {
	update := r.data.db.Prize.UpdateOneID(id).SetAmount(amount).SetUpdatedAt(now)
	if note != nil {
		update.SetGranteeNote(*note)
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrPrizeNotFound
		}
		return nil, err
	}
	return toBizPrize(po), nil
}

func (r *rankingRepo) GrantPrize(ctx context.Context, id uuid.UUID, note *string, now time.Time) (*rankingbiz.Prize, error) {
	update := r.data.db.Prize.UpdateOneID(id).
		SetStatus(rankingbiz.PrizeStatusGranted).
		SetGrantedAt(now).
		SetUpdatedAt(now)
	if note != nil {
		update.SetGranteeNote(*note)
	}
	po, err := update.Save(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, rankingbiz.ErrPrizeNotFound
		}
		return nil, err
	}
	return toBizPrize(po), nil
}

// ---- 赛季辅助 ----

func (r *rankingRepo) ListSeasonEvents(ctx context.Context, seasonID uuid.UUID) ([]*rankingbiz.SeasonEvent, error) {
	pos, err := r.data.db.Event.Query().
		Where(entevent.SeasonIDEQ(seasonID)).
		Order(entevent.ByCreatedAt(sql.OrderAsc()), entevent.ByID(sql.OrderAsc())).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*rankingbiz.SeasonEvent, 0, len(pos))
	for _, po := range pos {
		out = append(out, &rankingbiz.SeasonEvent{
			ID: po.ID, Name: po.Name, Level: po.Level, EventDate: po.EventDate,
			ExcludeFromPrize: po.ExcludeFromPrize, ScoreRules: po.ScoreRules, PrizeRules: po.PrizeRules,
		})
	}
	return out, nil
}

func (r *rankingRepo) ResolveCurrentSeason(ctx context.Context) (*rankingbiz.SeasonInfo, error) {
	po, err := r.data.db.Season.Query().
		Where(entseason.StatusEQ(string(seasonbiz.SeasonStatusActive))).
		First(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return nil, err
	}
	if err == nil {
		return &rankingbiz.SeasonInfo{ID: po.ID, Name: po.Name}, nil
	}
	po, err = r.data.db.Season.Query().
		Order(entseason.ByCreatedAt(sql.OrderDesc()), entseason.ByID(sql.OrderDesc())).
		First(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, seasonbiz.ErrSeasonNotFound
		}
		return nil, err
	}
	return &rankingbiz.SeasonInfo{ID: po.ID, Name: po.Name}, nil
}
