package ranking

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
)

// 榜单相关审计摘要构造。
func boardAuditView(b *Board) map[string]any {
	return map[string]any{
		"season_id": b.SeasonID.String(), "level": b.Level, "dance_type": b.DanceType,
		"status": b.Status, "published_at": b.PublishedAt,
	}
}

func resultAuditView(r *Result) map[string]any {
	return map[string]any{
		"event_id": r.EventID.String(), "board_id": r.BoardID.String(), "player_id": r.PlayerID.String(),
		"status": r.Status, "award": r.Award, "points": r.Points, "prize_amount": r.PrizeAmount,
	}
}

func playerPointAuditView(p *PlayerPoint) map[string]any {
	return map[string]any{
		"season_id": p.SeasonID.String(), "board_id": p.BoardID.String(), "player_id": p.PlayerID.String(),
		"total_points": p.TotalPoints, "rank": p.Rank, "display_name": p.DisplayName, "hidden": p.Hidden,
	}
}

func qualificationAuditView(q *FinalQualification) map[string]any {
	return map[string]any{
		"season_id": q.SeasonID.String(), "board_id": q.BoardID.String(), "player_id": q.PlayerID.String(),
		"source": q.Source, "reason": q.Reason, "status": q.Status,
	}
}

func prizeAuditView(p *Prize) map[string]any {
	return map[string]any{
		"season_id": p.SeasonID.String(), "event_id": p.EventID, "board_id": p.BoardID,
		"player_id": p.PlayerID, "institution_name": p.InstitutionName,
		"award": p.Award, "amount": p.Amount, "status": p.Status, "grantee_note": p.GranteeNote,
	}
}

// CreateBoard 创建赛季榜单。
func (uc *RankingUsecase) CreateBoard(ctx context.Context, b *Board) (*Board, error) {
	if b == nil {
		return nil, invalidRankingParam("榜单信息不能为空")
	}
	if _, err := uc.seasons.FindByID(ctx, b.SeasonID); err != nil {
		return nil, err
	}
	switch b.Level {
	case LevelU11, LevelU13, LevelU15:
	default:
		return nil, invalidRankingParam("组别必须是 U11、U13、U15 之一")
	}
	switch b.DanceType {
	case DanceTypeClassical, DanceTypeFolk:
	default:
		return nil, invalidRankingParam("舞种必须是 classical、folk 之一")
	}
	b.Status = BoardStatusActive
	b.PublishedAt = nil
	created, err := uc.repo.CreateBoard(ctx, b)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRankingBoardCreate, "ranking_board", created.ID.String(),
		audit.Change(nil, boardAuditView(created))))
	return created, nil
}

// ListBoards 查询榜单列表。
func (uc *RankingUsecase) ListBoards(ctx context.Context, filter *BoardFilter) ([]*Board, error) {
	if filter == nil {
		filter = &BoardFilter{}
	}
	filter.Level = strings.TrimSpace(filter.Level)
	filter.DanceType = strings.TrimSpace(filter.DanceType)
	filter.Status = strings.TrimSpace(filter.Status)
	return uc.repo.ListBoards(ctx, filter)
}

// PublishBoard 发布榜单（公开榜单仅展示已发布榜单）。
func (uc *RankingUsecase) PublishBoard(ctx context.Context, id uuid.UUID) (*Board, error) {
	before, err := uc.repo.FindBoardByID(ctx, id)
	if err != nil {
		return nil, err
	}
	updated, err := uc.repo.PublishBoard(ctx, id, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRankingBoardPublish, "ranking_board", id.String(),
		audit.Change(
			map[string]any{"published_at": before.PublishedAt},
			map[string]any{"published_at": updated.PublishedAt},
		)))
	return updated, nil
}

// ListResults 查询成绩列表。
func (uc *RankingUsecase) ListResults(ctx context.Context, filter *ResultFilter) ([]*Result, error) {
	if filter == nil {
		filter = &ResultFilter{}
	}
	filter.Level = strings.TrimSpace(filter.Level)
	filter.DanceType = strings.TrimSpace(filter.DanceType)
	filter.Status = strings.TrimSpace(filter.Status)
	return uc.repo.ListResults(ctx, filter)
}

// PublishEventScores 发布赛事榜单成绩：计算积分与奖金、写入评委分、重算榜单与资格。
func (uc *RankingUsecase) PublishEventScores(ctx context.Context, eventID, boardID uuid.UUID, rows []*ScorePublishRow, importBatch *string, adminID *uuid.UUID) ([]*Result, error) {
	event, eventInfo, err := uc.loadEvent(ctx, eventID)
	if err != nil {
		return nil, err
	}
	board, err := uc.repo.FindBoardByID(ctx, boardID)
	if err != nil {
		return nil, err
	}
	if board.SeasonID != event.SeasonID {
		return nil, invalidRankingParam("榜单与赛事不属于同一赛季")
	}
	if len(rows) == 0 {
		return nil, invalidRankingParam("成绩行不能为空")
	}
	scoreRules, err := uc.resolveScoreRules(ctx, event.SeasonID, eventInfo.ScoreRules)
	if err != nil {
		return nil, err
	}
	prizeRules, err := uc.resolvePrizeRules(ctx, event.SeasonID, eventInfo.PrizeRules)
	if err != nil {
		return nil, err
	}

	seenPlayers := make(map[uuid.UUID]bool, len(rows))
	participants := len(rows)
	now := time.Now().UTC()
	results := make([]*Result, 0, len(rows))
	for i, row := range rows {
		if row == nil {
			return nil, invalidRankingParam("第 %d 行成绩不能为空", i+1)
		}
		if row.PlayerID == uuid.Nil {
			return nil, invalidRankingParam("第 %d 行缺少选手 ID", i+1)
		}
		if seenPlayers[row.PlayerID] {
			return nil, invalidRankingParam("同一选手不能重复录入")
		}
		seenPlayers[row.PlayerID] = true
		award, err := normalizeAward(row.Award)
		if err != nil {
			return nil, err
		}
		scores, err := validateScores(row.Scores)
		if err != nil {
			return nil, err
		}
		if _, err := uc.players.FindByID(ctx, row.PlayerID); err != nil {
			return nil, err
		}
		regularTotal, finalTotal := row.RegularTotal, row.FinalTotal
		if len(scores) > 0 {
			regularTotal, finalTotal = sumScoresByRound(scores)
		}
		results = append(results, &Result{
			EventID:                 eventID,
			BoardID:                 boardID,
			PlayerID:                row.PlayerID,
			InstitutionNameSnapshot: conv.TrimStringPtr(row.InstitutionNameSnapshot),
			Award:                   award,
			RegularTotal:            regularTotal,
			FinalTotal:              finalTotal,
			Points:                  computePoints(scoreRules, event.Level, award, participants),
			PrizeAmount:             computePrize(prizeRules, eventInfo, award, participants),
			AdvancedToFinal:         row.AdvancedToFinal,
			Remark:                  conv.TrimStringPtr(row.Remark),
			Status:                  ResultStatusPublished,
			ImportBatch:             conv.TrimStringPtr(importBatch),
			CreatedByAdminID:        adminID,
			Scores:                  scores,
		})
	}

	// 已发布过该赛事榜单则拒绝重复发布
	existing, err := uc.repo.ListResults(ctx, &ResultFilter{
		EventID: &eventID, BoardID: &boardID, Status: ResultStatusPublished,
	})
	if err != nil {
		return nil, err
	}
	if len(existing) > 0 {
		return nil, ErrResultAlreadyPublished
	}

	created, err := uc.repo.PublishResults(ctx, eventID, boardID, results, now)
	if err != nil {
		return nil, err
	}
	if err := uc.reconcileEventPrizes(ctx, event.ID, event.SeasonID, boardID, now); err != nil {
		return nil, err
	}
	if err := uc.recalculateBoard(ctx, event.SeasonID, boardID, now); err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: audit.ActionRankingScoresPublish,
		TargetType: "event", TargetID: eventID.String(),
		Detail: audit.Change(nil, map[string]any{
			"event_id": eventID.String(), "board_id": boardID.String(),
			"result_count": len(created), "import_batch": importBatch,
		}),
	})
	return created, nil
}

// CorrectResult 成绩纠错：旧记录置 corrected，写入新发布记录并重算积分、资格与奖金。
func (uc *RankingUsecase) CorrectResult(ctx context.Context, resultID uuid.UUID, update *ResultCorrection, adminID *uuid.UUID) (*Result, error) {
	if update == nil {
		return nil, invalidRankingParam("纠错信息不能为空")
	}
	old, err := uc.repo.FindResultByID(ctx, resultID)
	if err != nil {
		return nil, err
	}
	if old.Status != ResultStatusPublished {
		return nil, ErrInvalidResultStatus
	}
	event, eventInfo, err := uc.loadEvent(ctx, old.EventID)
	if err != nil {
		return nil, err
	}
	board, err := uc.repo.FindBoardByID(ctx, old.BoardID)
	if err != nil {
		return nil, err
	}
	award, err := normalizeAward(update.Award)
	if err != nil {
		return nil, err
	}
	scoreInputs := make([]*ScoreInput, 0, len(update.Scores))
	for _, sc := range update.Scores {
		if sc == nil {
			continue
		}
		scoreInputs = append(scoreInputs, &ScoreInput{Round: sc.Round, JudgeNo: sc.JudgeNo, Score: sc.Score})
	}
	scores, err := validateScores(scoreInputs)
	if err != nil {
		return nil, err
	}
	// 未提供新评委分时沿用旧记录评委分与总分
	if len(scores) == 0 && len(old.Scores) > 0 {
		for _, sc := range old.Scores {
			cp := *sc
			cp.ID = uuid.Nil
			cp.ResultID = uuid.Nil
			scores = append(scores, &cp)
		}
	}
	regularTotal, finalTotal := update.RegularTotal, update.FinalTotal
	if len(scores) > 0 && len(update.Scores) > 0 {
		regularTotal, finalTotal = sumScoresByRound(scores)
	} else {
		if regularTotal == nil {
			regularTotal = old.RegularTotal
		}
		if finalTotal == nil {
			finalTotal = old.FinalTotal
		}
	}

	scoreRules, err := uc.resolveScoreRules(ctx, board.SeasonID, eventInfo.ScoreRules)
	if err != nil {
		return nil, err
	}
	prizeRules, err := uc.resolvePrizeRules(ctx, board.SeasonID, eventInfo.PrizeRules)
	if err != nil {
		return nil, err
	}
	currentPublished, err := uc.repo.ListResults(ctx, &ResultFilter{
		EventID: &old.EventID, BoardID: &old.BoardID, Status: ResultStatusPublished,
	})
	if err != nil {
		return nil, err
	}
	participants := len(currentPublished)
	if participants == 0 {
		participants = 1
	}
	now := time.Now().UTC()
	replacement := &Result{
		EventID:                 old.EventID,
		BoardID:                 old.BoardID,
		PlayerID:                old.PlayerID,
		InstitutionID:           old.InstitutionID,
		InstitutionNameSnapshot: old.InstitutionNameSnapshot,
		Award:                   award,
		RegularTotal:            regularTotal,
		FinalTotal:              finalTotal,
		Points:                  computePoints(scoreRules, event.Level, award, participants),
		PrizeAmount:             computePrize(prizeRules, eventInfo, award, participants),
		AdvancedToFinal:         update.AdvancedToFinal,
		Remark:                  conv.TrimStringPtr(update.Remark),
		Status:                  ResultStatusPublished,
		ImportBatch:             old.ImportBatch,
		CreatedByAdminID:        adminID,
	}
	created, err := uc.repo.CorrectResult(ctx, old.ID, replacement, scores, now)
	if err != nil {
		return nil, err
	}
	if err := uc.reconcileEventPrizes(ctx, board.SeasonID, old.EventID, old.BoardID, now); err != nil {
		return nil, err
	}
	if err := uc.recalculateBoard(ctx, board.SeasonID, old.BoardID, now); err != nil {
		return nil, err
	}
	after := resultAuditView(created)
	after["new_result_id"] = created.ID.String()
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: audit.ActionRankingResultCorrect,
		TargetType: "ranking_result", TargetID: resultID.String(),
		Detail: audit.Change(resultAuditView(old), after),
	})
	return created, nil
}

// loadEvent 同时返回领域赛事与榜单计算所需的赛事摘要。
func (uc *RankingUsecase) loadEvent(ctx context.Context, eventID uuid.UUID) (*eventbiz.Event, *SeasonEvent, error) {
	event, err := uc.events.FindByID(ctx, eventID)
	if err != nil {
		return nil, nil, err
	}
	info := &SeasonEvent{
		ID:               event.ID,
		Name:             event.Name,
		Level:            event.Level,
		EventDate:        event.EventDate,
		ExcludeFromPrize: event.ExcludeFromPrize,
		ScoreRules:       event.ScoreRules,
		PrizeRules:       event.PrizeRules,
	}
	return event, info, nil
}

// reconcileEventPrizes 按赛事榜单当前已发布成绩重算奖金明细单。
func (uc *RankingUsecase) reconcileEventPrizes(ctx context.Context, eventID, seasonID, boardID uuid.UUID, now time.Time) error {
	results, err := uc.repo.ListResults(ctx, &ResultFilter{
		EventID: &eventID, BoardID: &boardID, Status: ResultStatusPublished,
	})
	if err != nil {
		return err
	}
	prizes := make([]*Prize, 0)
	for _, r := range results {
		if r.PrizeAmount <= 0 {
			continue
		}
		pid := r.PlayerID
		prizes = append(prizes, &Prize{
			SeasonID: seasonID,
			EventID:  &eventID,
			BoardID:  &boardID,
			PlayerID: &pid,
			Award:    r.Award,
			Amount:   r.PrizeAmount,
		})
	}
	return uc.repo.ReconcileEventPrizes(ctx, seasonID, eventID, boardID, prizes, now)
}

// recalculateBoard 重算指定榜单的选手积分排名、总决赛资格、机构积分与机构奖金。
func (uc *RankingUsecase) recalculateBoard(ctx context.Context, seasonID, boardID uuid.UUID, now time.Time) error {
	events, err := uc.repo.ListSeasonEvents(ctx, seasonID)
	if err != nil {
		return err
	}
	eventByID := make(map[uuid.UUID]*SeasonEvent, len(events))
	for _, ev := range events {
		eventByID[ev.ID] = ev
	}

	results, err := uc.repo.ListResults(ctx, &ResultFilter{
		SeasonID: &seasonID, BoardID: &boardID, Status: ResultStatusPublished,
	})
	if err != nil {
		return err
	}
	existingPoints, err := uc.repo.ListPlayerPoints(ctx, &PlayerPointFilter{
		SeasonID: &seasonID, BoardID: &boardID, IncludeHidden: true,
	})
	if err != nil {
		return err
	}
	existingByPlayer := make(map[uuid.UUID]*PlayerPoint, len(existingPoints))
	for _, p := range existingPoints {
		existingByPlayer[p.PlayerID] = p
	}

	// 1. 选手积分：取最高 3 场之和
	byPlayer := make(map[uuid.UUID][]*Result)
	for _, r := range results {
		byPlayer[r.PlayerID] = append(byPlayer[r.PlayerID], r)
	}
	snapshots := make([]*PlayerPoint, 0, len(byPlayer))
	for playerID, list := range byPlayer {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Points != list[j].Points {
				return list[i].Points > list[j].Points
			}
			return list[i].EventID.String() < list[j].EventID.String()
		})
		n := len(list)
		if n > maxCountedEvents {
			n = maxCountedEvents
		}
		total := 0
		usedIDs := make([]string, 0, n)
		for _, r := range list[:n] {
			total += r.Points
			usedIDs = append(usedIDs, r.EventID.String())
		}
		usedJSON, _ := json.Marshal(usedIDs)
		snap := &PlayerPoint{
			SeasonID:     seasonID,
			BoardID:      boardID,
			PlayerID:     playerID,
			TotalPoints:  total,
			UsedEventIDs: string(usedJSON),
			ComputedAt:   &now,
		}
		if ex, ok := existingByPlayer[playerID]; ok {
			snap.ID = ex.ID
			snap.DisplayName = ex.DisplayName
			snap.Hidden = ex.Hidden
			snap.CreatedAt = ex.CreatedAt
		}
		snapshots = append(snapshots, snap)
	}

	// 排名：按总积分降序，同分按 player_id 升序；隐藏选手不占排名
	visible := make([]*PlayerPoint, 0, len(snapshots))
	for _, s := range snapshots {
		if s.Hidden {
			s.Rank = nil
			continue
		}
		visible = append(visible, s)
	}
	sort.SliceStable(visible, func(i, j int) bool {
		if visible[i].TotalPoints != visible[j].TotalPoints {
			return visible[i].TotalPoints > visible[j].TotalPoints
		}
		return visible[i].PlayerID.String() < visible[j].PlayerID.String()
	})
	for i, s := range visible {
		rank := i + 1
		s.Rank = &rank
	}
	sort.SliceStable(snapshots, func(i, j int) bool {
		return snapshots[i].PlayerID.String() < snapshots[j].PlayerID.String()
	})
	if err := uc.repo.SavePlayerPointsSnapshot(ctx, seasonID, boardID, snapshots); err != nil {
		return err
	}

	// 2. 总决赛资格：直通卡 + 积分前 20
	existingQuals, err := uc.repo.ListQualifications(ctx, &QualificationFilter{
		SeasonID: &seasonID, BoardID: &boardID, Status: QualStatusValid,
	})
	if err != nil {
		return err
	}
	manualPlayers := make(map[uuid.UUID]bool)
	for _, q := range existingQuals {
		if q.Source == QualSourceManual || q.Source == QualSourceManualDirect {
			manualPlayers[q.PlayerID] = true
		}
	}
	autoReasons := make(map[uuid.UUID]string)
	for _, r := range results {
		ev := eventByID[r.EventID]
		if ev == nil {
			continue
		}
		var reason string
		switch {
		case ev.Level == eventbiz.EventLevelGradeA && r.Award == AwardChampion:
			reason = "甲级赛第一名直通"
		case ev.Level == eventbiz.EventLevelSuper && r.Award == AwardChampion:
			reason = "超级赛第一名直通"
		case ev.Level == eventbiz.EventLevelSuper && r.Award == AwardRunnerUp:
			reason = "超级赛第二名直通"
		}
		if reason == "" {
			continue
		}
		if existing, ok := autoReasons[r.PlayerID]; !ok || reason < existing {
			autoReasons[r.PlayerID] = reason
		}
	}
	autoCandidates := make([]*QualificationCandidate, 0, len(autoReasons))
	for playerID, reason := range autoReasons {
		autoCandidates = append(autoCandidates, &QualificationCandidate{PlayerID: playerID, Reason: reason})
	}
	sort.SliceStable(autoCandidates, func(i, j int) bool {
		return autoCandidates[i].PlayerID.String() < autoCandidates[j].PlayerID.String()
	})
	skip := make(map[uuid.UUID]bool)
	for playerID := range autoReasons {
		skip[playerID] = true
	}
	for playerID := range manualPlayers {
		skip[playerID] = true
	}
	pointsCandidates := make([]*QualificationCandidate, 0, advanceQuota)
	for _, s := range visible {
		if s.Rank == nil || skip[s.PlayerID] {
			continue
		}
		pointsCandidates = append(pointsCandidates, &QualificationCandidate{
			PlayerID: s.PlayerID, Reason: "积分榜前20晋级",
		})
		if len(pointsCandidates) >= advanceQuota {
			break
		}
	}
	if err := uc.repo.ReconcileQualifications(ctx, seasonID, boardID, autoCandidates, pointsCandidates, now); err != nil {
		return err
	}

	// 3. 机构年度积分：每位选手取各榜单最高总积分，按所属机构求和
	allPoints, err := uc.repo.ListPlayerPoints(ctx, &PlayerPointFilter{SeasonID: &seasonID, IncludeHidden: true})
	if err != nil {
		return err
	}
	bestByPlayer := make(map[uuid.UUID]*PlayerPoint)
	for _, p := range allPoints {
		cur, ok := bestByPlayer[p.PlayerID]
		if !ok || p.TotalPoints > cur.TotalPoints ||
			(p.TotalPoints == cur.TotalPoints && p.BoardID.String() < cur.BoardID.String()) {
			bestByPlayer[p.PlayerID] = p
		}
	}
	seasonResults, err := uc.repo.ListResults(ctx, &ResultFilter{
		SeasonID: &seasonID, Status: ResultStatusPublished,
	})
	if err != nil {
		return err
	}
	// 每个 (player, board) 取最近一场有效机构名称快照
	type instKey struct {
		playerID uuid.UUID
		boardID  uuid.UUID
	}
	instName := make(map[instKey]string)
	instDate := make(map[instKey]time.Time)
	for _, r := range seasonResults {
		if !conv.NonEmptyString(r.InstitutionNameSnapshot) {
			continue
		}
		key := instKey{playerID: r.PlayerID, boardID: r.BoardID}
		var dt time.Time
		if ev := eventByID[r.EventID]; ev != nil && ev.EventDate != nil {
			dt = *ev.EventDate
		}
		if _, ok := instName[key]; !ok || dt.After(instDate[key]) {
			instName[key] = strings.TrimSpace(*r.InstitutionNameSnapshot)
			instDate[key] = dt
		}
	}
	totals := make(map[string]*InstitutionPoint)
	for playerID, best := range bestByPlayer {
		name, ok := instName[instKey{playerID: playerID, boardID: best.BoardID}]
		if !ok || name == "" {
			continue
		}
		row, ok := totals[name]
		if !ok {
			row = &InstitutionPoint{SeasonID: seasonID, InstitutionName: name, ComputedAt: &now}
			totals[name] = row
		}
		row.TotalPoints += best.TotalPoints
		row.PlayerCount++
	}
	instRows := make([]*InstitutionPoint, 0, len(totals))
	for _, row := range totals {
		instRows = append(instRows, row)
	}
	sort.SliceStable(instRows, func(i, j int) bool {
		if instRows[i].TotalPoints != instRows[j].TotalPoints {
			return instRows[i].TotalPoints > instRows[j].TotalPoints
		}
		return instRows[i].InstitutionName < instRows[j].InstitutionName
	})
	for i, row := range instRows {
		rank := i + 1
		row.Rank = &rank
	}
	if err := uc.repo.SaveInstitutionPoints(ctx, seasonID, instRows); err != nil {
		return err
	}

	// 4. 机构年度奖金：前 3 名（规则优先级同样为 events > season(settings) > 内置默认）
	instEventRaw := ""
	for _, ev := range events {
		if strings.TrimSpace(ev.PrizeRules) != "" {
			instEventRaw = ev.PrizeRules
			break
		}
	}
	top3Amount := int64(1000000)
	if rules, err := uc.resolvePrizeRules(ctx, seasonID, instEventRaw); err == nil &&
		rules.Institution != nil && rules.Institution.Top3 > 0 {
		top3Amount = rules.Institution.Top3
	}
	instPrizes := make([]*Prize, 0, 3)
	for i, row := range instRows {
		if i >= 3 || top3Amount <= 0 {
			break
		}
		name := row.InstitutionName
		instPrizes = append(instPrizes, &Prize{
			SeasonID:        seasonID,
			InstitutionName: &name,
			Award:           "elite_institution",
			Amount:          top3Amount,
		})
	}
	return uc.repo.ReconcileInstitutionPrizes(ctx, seasonID, instPrizes, now)
}

// ListBoardPoints 查询后台榜单积分快照（含选手信息）。
func (uc *RankingUsecase) ListBoardPoints(ctx context.Context, boardID uuid.UUID, includeHidden bool) ([]*PlayerPointView, error) {
	board, err := uc.repo.FindBoardByID(ctx, boardID)
	if err != nil {
		return nil, err
	}
	points, err := uc.repo.ListPlayerPoints(ctx, &PlayerPointFilter{
		SeasonID: &board.SeasonID, BoardID: &boardID, IncludeHidden: includeHidden,
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(points, func(i, j int) bool {
		if points[i].Hidden != points[j].Hidden {
			return !points[i].Hidden
		}
		if points[i].Rank != nil && points[j].Rank != nil {
			return *points[i].Rank < *points[j].Rank
		}
		if points[i].TotalPoints != points[j].TotalPoints {
			return points[i].TotalPoints > points[j].TotalPoints
		}
		return points[i].PlayerID.String() < points[j].PlayerID.String()
	})
	views := make([]*PlayerPointView, 0, len(points))
	for _, p := range points {
		player, err := uc.players.FindByID(ctx, p.PlayerID)
		if err != nil {
			return nil, err
		}
		views = append(views, &PlayerPointView{
			Point:      p,
			PlayerName: player.Name,
			PlayerNo:   player.PlayerNo,
			AvatarPath: player.AvatarPath,
		})
	}
	return views, nil
}

// UpdatePointVisibility 设置展示名/隐藏并重新计算排名（隐藏不占排名）。
func (uc *RankingUsecase) UpdatePointVisibility(ctx context.Context, pointID uuid.UUID, displayName *string, setDisplayName bool, hidden *bool) (*PlayerPoint, error) {
	point, err := uc.repo.FindPlayerPoint(ctx, pointID)
	if err != nil {
		return nil, err
	}
	var normalizedName *string
	if setDisplayName {
		normalizedName = conv.TrimStringPtr(displayName)
	}
	if _, err := uc.repo.UpdatePlayerPointVisibility(ctx, pointID, normalizedName, setDisplayName, hidden); err != nil {
		return nil, err
	}
	// 重新排序并写回排名
	points, err := uc.repo.ListPlayerPoints(ctx, &PlayerPointFilter{
		SeasonID: &point.SeasonID, BoardID: &point.BoardID, IncludeHidden: true,
	})
	if err != nil {
		return nil, err
	}
	visible := make([]*PlayerPoint, 0, len(points))
	for _, p := range points {
		if p.Hidden {
			p.Rank = nil
			continue
		}
		visible = append(visible, p)
	}
	sort.SliceStable(visible, func(i, j int) bool {
		if visible[i].TotalPoints != visible[j].TotalPoints {
			return visible[i].TotalPoints > visible[j].TotalPoints
		}
		return visible[i].PlayerID.String() < visible[j].PlayerID.String()
	})
	for i, p := range visible {
		rank := i + 1
		p.Rank = &rank
	}
	if err := uc.repo.SavePlayerPointsSnapshot(ctx, point.SeasonID, point.BoardID, points); err != nil {
		return nil, err
	}
	updated, err := uc.repo.FindPlayerPoint(ctx, pointID)
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRankingPointUpdate, "player_point", pointID.String(),
		audit.Change(playerPointAuditView(point), playerPointAuditView(updated))))
	return updated, nil
}

// ListQualifications 查询总决赛资格名单。
func (uc *RankingUsecase) ListQualifications(ctx context.Context, seasonID uuid.UUID, boardID *uuid.UUID, status string) ([]*FinalQualification, error) {
	if _, err := uc.seasons.FindByID(ctx, seasonID); err != nil {
		return nil, err
	}
	status = strings.TrimSpace(status)
	switch status {
	case "", QualStatusValid, QualStatusCanceled:
	default:
		return nil, invalidRankingParam("status 必须是 valid、canceled 之一")
	}
	return uc.repo.ListQualifications(ctx, &QualificationFilter{
		SeasonID: &seasonID, BoardID: boardID, Status: status,
	})
}

// AddManualQualification 手动增补总决赛资格（必须填写原因）。
func (uc *RankingUsecase) AddManualQualification(ctx context.Context, seasonID, boardID, playerID uuid.UUID, reason string, adminID *uuid.UUID) (*FinalQualification, error) {
	if _, err := uc.seasons.FindByID(ctx, seasonID); err != nil {
		return nil, err
	}
	board, err := uc.repo.FindBoardByID(ctx, boardID)
	if err != nil {
		return nil, err
	}
	if board.SeasonID != seasonID {
		return nil, invalidRankingParam("榜单与赛季不匹配")
	}
	if _, err := uc.players.FindByID(ctx, playerID); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(reason)
	if trimmed == "" {
		return nil, invalidRankingParam("手动增补必须填写原因")
	}
	created, err := uc.repo.CreateQualification(ctx, &FinalQualification{
		SeasonID:         seasonID,
		BoardID:          boardID,
		PlayerID:         playerID,
		Source:           QualSourceManual,
		Reason:           &trimmed,
		Status:           QualStatusValid,
		CreatedByAdminID: adminID,
	})
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.Entry{
		AdminID: adminID, Action: audit.ActionRankingQualificationCreate,
		TargetType: "qualification", TargetID: created.ID.String(),
		Detail: audit.Change(nil, qualificationAuditView(created)),
	})
	return created, nil
}

// CancelQualification 取消（作废）资格记录。
func (uc *RankingUsecase) CancelQualification(ctx context.Context, id uuid.UUID) (*FinalQualification, error) {
	updated, err := uc.repo.CancelQualification(ctx, id, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRankingQualificationCancel, "qualification", id.String(),
		audit.Change(nil, qualificationAuditView(updated))))
	return updated, nil
}

// ListInstitutionPoints 查询后台机构年度榜。
func (uc *RankingUsecase) ListInstitutionPoints(ctx context.Context, seasonID uuid.UUID) ([]*InstitutionPoint, error) {
	if _, err := uc.seasons.FindByID(ctx, seasonID); err != nil {
		return nil, err
	}
	return uc.repo.ListInstitutionPoints(ctx, seasonID)
}

// ListPrizes 查询奖金明细单。
func (uc *RankingUsecase) ListPrizes(ctx context.Context, filter *PrizeFilter) ([]*Prize, error) {
	if filter == nil {
		filter = &PrizeFilter{}
	}
	filter.Status = strings.TrimSpace(filter.Status)
	switch filter.Status {
	case "", PrizeStatusPending, PrizeStatusGranted, PrizeStatusSkipped:
	default:
		return nil, invalidRankingParam("status 必须是 pending、granted、skipped 之一")
	}
	return uc.repo.ListPrizes(ctx, filter)
}

// UpdatePrizeAmount 调整未发放奖金金额。
func (uc *RankingUsecase) UpdatePrizeAmount(ctx context.Context, id uuid.UUID, amount int64, note *string) (*Prize, error) {
	if amount < 0 {
		return nil, invalidRankingParam("奖金金额不能为负数")
	}
	prize, err := uc.repo.FindPrizeByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if prize.Status != PrizeStatusPending {
		return nil, ErrInvalidPrizeStatus
	}
	updated, err := uc.repo.UpdatePrizeAmount(ctx, id, amount, conv.TrimStringPtr(note), time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRankingPrizeUpdate, "prize", id.String(),
		audit.Change(prizeAuditView(prize), prizeAuditView(updated))))
	return updated, nil
}

// GrantPrize 登记奖金发放。
func (uc *RankingUsecase) GrantPrize(ctx context.Context, id uuid.UUID, note *string) (*Prize, error) {
	prize, err := uc.repo.FindPrizeByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if prize.Status != PrizeStatusPending {
		return nil, ErrInvalidPrizeStatus
	}
	updated, err := uc.repo.GrantPrize(ctx, id, conv.TrimStringPtr(note), time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionRankingPrizeGrant, "prize", id.String(),
		audit.Change(prizeAuditView(prize), prizeAuditView(updated))))
	return updated, nil
}

// PublicRanking 公开榜单查询（只读已发布榜单，排除隐藏选手）。
func (uc *RankingUsecase) PublicRanking(ctx context.Context, level, danceType string, seasonID *uuid.UUID) (*PublicRanking, error) {
	level = strings.TrimSpace(level)
	danceType = strings.TrimSpace(danceType)
	switch level {
	case LevelU11, LevelU13, LevelU15:
	default:
		return nil, invalidRankingParam("组别必须是 U11、U13、U15 之一")
	}
	switch danceType {
	case DanceTypeClassical, DanceTypeFolk:
	default:
		return nil, invalidRankingParam("舞种必须是 classical、folk 之一")
	}
	resolvedSeason, err := uc.resolveSeason(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	board, err := uc.repo.FindBoardByKey(ctx, resolvedSeason, level, danceType)
	if err != nil {
		return nil, err
	}
	if board.PublishedAt == nil {
		return nil, ErrBoardNotPublished
	}
	allPoints, err := uc.repo.ListPlayerPoints(ctx, &PlayerPointFilter{
		SeasonID: &resolvedSeason, BoardID: &board.ID, IncludeHidden: true,
	})
	if err != nil {
		return nil, err
	}
	pointByPlayer := make(map[uuid.UUID]*PlayerPoint, len(allPoints))
	var latest *time.Time
	for _, p := range allPoints {
		pointByPlayer[p.PlayerID] = p
		if p.ComputedAt != nil && (latest == nil || p.ComputedAt.After(*latest)) {
			v := *p.ComputedAt
			latest = &v
		}
	}
	if latest == nil {
		latest = board.PublishedAt
	}
	quals, err := uc.repo.ListQualifications(ctx, &QualificationFilter{
		SeasonID: &resolvedSeason, BoardID: &board.ID, Status: QualStatusValid,
	})
	if err != nil {
		return nil, err
	}
	directMap := make(map[uuid.UUID]bool)
	for _, q := range quals {
		if q.Source == QualSourceAutoDirect || q.Source == QualSourceManualDirect {
			directMap[q.PlayerID] = true
		}
	}
	entryFor := func(playerID uuid.UUID, point *PlayerPoint, isDirect bool) (*PublicRankingEntry, error) {
		player, err := uc.players.FindByID(ctx, playerID)
		if err != nil {
			return nil, err
		}
		name := player.Name
		if point != nil && conv.NonEmptyString(point.DisplayName) {
			name = strings.TrimSpace(*point.DisplayName)
		}
		avatar := ""
		if conv.NonEmptyString(player.AvatarPath) {
			avatar = "/static/" + strings.TrimSpace(*player.AvatarPath)
		}
		entry := &PublicRankingEntry{
			PlayerID:  playerID,
			Name:      name,
			AvatarURL: avatar,
			IsDirect:  isDirect,
		}
		if point != nil {
			entry.PointID = point.ID
			entry.TotalPoints = point.TotalPoints
			if point.Rank != nil {
				v := *point.Rank
				entry.Rank = &v
			}
		}
		return entry, nil
	}

	directEntries := make([]*PublicRankingEntry, 0)
	for playerID := range directMap {
		point := pointByPlayer[playerID]
		if point != nil && point.Hidden {
			continue
		}
		entry, err := entryFor(playerID, point, true)
		if err != nil {
			return nil, err
		}
		directEntries = append(directEntries, entry)
	}
	sort.SliceStable(directEntries, func(i, j int) bool {
		if directEntries[i].Rank != nil && directEntries[j].Rank != nil {
			return *directEntries[i].Rank < *directEntries[j].Rank
		}
		return directEntries[i].Name < directEntries[j].Name
	})

	rankingEntries := make([]*PublicRankingEntry, 0)
	for _, point := range allPoints {
		if point.Hidden || point.Rank == nil {
			continue
		}
		entry, err := entryFor(point.PlayerID, point, directMap[point.PlayerID])
		if err != nil {
			return nil, err
		}
		rankingEntries = append(rankingEntries, entry)
	}
	sort.SliceStable(rankingEntries, func(i, j int) bool {
		return *rankingEntries[i].Rank < *rankingEntries[j].Rank
	})
	return &PublicRanking{
		Board:     board,
		UpdatedAt: latest,
		Direct:    directEntries,
		Ranking:   rankingEntries,
	}, nil
}

// PublicInstitutionRanking 公开机构年度榜。
func (uc *RankingUsecase) PublicInstitutionRanking(ctx context.Context, seasonID *uuid.UUID) (*PublicInstitutionRanking, error) {
	resolvedSeason, err := uc.resolveSeason(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	rows, err := uc.repo.ListInstitutionPoints(ctx, resolvedSeason)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Rank != nil && rows[j].Rank != nil {
			return *rows[i].Rank < *rows[j].Rank
		}
		if rows[i].TotalPoints != rows[j].TotalPoints {
			return rows[i].TotalPoints > rows[j].TotalPoints
		}
		return rows[i].InstitutionName < rows[j].InstitutionName
	})
	var latest *time.Time
	out := make([]*PublicInstitutionRow, 0, len(rows))
	for i, row := range rows {
		if row.ComputedAt != nil && (latest == nil || row.ComputedAt.After(*latest)) {
			v := *row.ComputedAt
			latest = &v
		}
		rank := i + 1
		if row.Rank != nil {
			rank = *row.Rank
		}
		honor := ""
		switch {
		case rank >= 1 && rank <= 3:
			honor = "elite_3"
		case rank >= 4 && rank <= 10:
			honor = "top_10"
		}
		out = append(out, &PublicInstitutionRow{
			Rank:        rank,
			Name:        row.InstitutionName,
			TotalPoints: row.TotalPoints,
			PlayerCount: row.PlayerCount,
			Honor:       honor,
		})
	}
	return &PublicInstitutionRanking{UpdatedAt: latest, Institutions: out}, nil
}

// PublicDancer 公开选手积分详情。
func (uc *RankingUsecase) PublicDancer(ctx context.Context, pointID uuid.UUID) (*PublicDancerDetail, error) {
	point, err := uc.repo.FindPlayerPoint(ctx, pointID)
	if err != nil {
		if errors.Is(err, ErrPlayerPointNotFound) {
			return nil, ErrPlayerPointNotFound
		}
		return nil, err
	}
	if point.Hidden {
		return nil, ErrPlayerPointNotFound
	}
	board, err := uc.repo.FindBoardByID(ctx, point.BoardID)
	if err != nil {
		return nil, err
	}
	player, err := uc.players.FindByID(ctx, point.PlayerID)
	if err != nil {
		return nil, err
	}
	name := player.Name
	if conv.NonEmptyString(point.DisplayName) {
		name = strings.TrimSpace(*point.DisplayName)
	}
	avatar := ""
	if conv.NonEmptyString(player.AvatarPath) {
		avatar = "/static/" + strings.TrimSpace(*player.AvatarPath)
	}
	events, err := uc.repo.ListSeasonEvents(ctx, point.SeasonID)
	if err != nil {
		return nil, err
	}
	eventByID := make(map[uuid.UUID]*SeasonEvent, len(events))
	for _, ev := range events {
		eventByID[ev.ID] = ev
	}
	results, err := uc.repo.ListResults(ctx, &ResultFilter{
		SeasonID: &point.SeasonID, BoardID: &point.BoardID, PlayerID: &point.PlayerID, Status: ResultStatusPublished,
	})
	if err != nil {
		return nil, err
	}
	resultByEvent := make(map[string]*Result, len(results))
	history := make([]*DancerEvent, 0, len(results))
	honorSet := make(map[string]bool)
	honors := make([]string, 0)
	for _, r := range results {
		resultByEvent[r.EventID.String()] = r
		var ev *SeasonEvent
		if e := eventByID[r.EventID]; e != nil {
			ev = e
		}
		item := &DancerEvent{Award: r.Award, Points: r.Points}
		if ev != nil {
			item.EventName = ev.Name
			item.EventDate = ev.EventDate
			item.Level = ev.Level
		}
		history = append(history, item)
		label := awardLabel(r.Award)
		if !honorSet[label] {
			honorSet[label] = true
			honors = append(honors, label)
		}
	}
	var usedIDs []string
	if err := json.Unmarshal([]byte(point.UsedEventIDs), &usedIDs); err != nil {
		usedIDs = nil
	}
	counted := make([]*DancerEvent, 0, len(usedIDs))
	for _, eventID := range usedIDs {
		r, ok := resultByEvent[eventID]
		if !ok {
			continue
		}
		item := &DancerEvent{Award: r.Award, Points: r.Points}
		if ev := eventByID[r.EventID]; ev != nil {
			item.EventName = ev.Name
			item.EventDate = ev.EventDate
			item.Level = ev.Level
		}
		counted = append(counted, item)
	}

	var qualification *DancerQualification
	quals, err := uc.repo.ListQualifications(ctx, &QualificationFilter{
		SeasonID: &point.SeasonID, BoardID: &point.BoardID, PlayerID: &point.PlayerID, Status: QualStatusValid,
	})
	if err != nil {
		return nil, err
	}
	if len(quals) > 0 {
		q := quals[0]
		qType := "points"
		if q.Source == QualSourceAutoDirect || q.Source == QualSourceManualDirect || q.Source == QualSourceManual {
			qType = "direct"
		}
		source := strings.TrimSpace(conv.DerefString(q.Reason))
		if source == "" {
			if qType == "direct" {
				source = "总决赛直通"
			} else {
				source = "积分榜前20晋级"
			}
		}
		qualification = &DancerQualification{Type: qType, Source: source}
	}
	return &PublicDancerDetail{
		Point:         point,
		PlayerID:      point.PlayerID,
		Rank:          point.Rank,
		TotalPoints:   point.TotalPoints,
		Name:          name,
		AvatarURL:     avatar,
		Board:         board,
		CountedEvents: counted,
		History:       history,
		Honors:        honors,
		Qualification: qualification,
	}, nil
}

// resolveSeason 解析赛季：参数为空时取当前 active 赛季（无则最新赛季）。
func (uc *RankingUsecase) resolveSeason(ctx context.Context, seasonID *uuid.UUID) (uuid.UUID, error) {
	if seasonID != nil {
		if _, err := uc.seasons.FindByID(ctx, *seasonID); err != nil {
			return uuid.Nil, err
		}
		return *seasonID, nil
	}
	current, err := uc.repo.ResolveCurrentSeason(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	return current.ID, nil
}
