package service

import (
	"context"
	"strings"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	rankingv1 "github.com/welcomemonth/uwum-elite/api/ranking/v1"
	rankingbiz "github.com/welcomemonth/uwum-elite/internal/biz/ranking"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func invalidRankingServiceParam(msg string) error {
	return errors.BadRequest(rankingv1.ErrorReason_INVALID_RANKING_PARAMETER.String(), msg)
}

func parseRankingID(raw, field string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return uuid.Nil, invalidRankingServiceParam(field + " 不是合法 UUID")
	}
	return parsed, nil
}

func parseOptionalRankingID(raw, field string) (*uuid.UUID, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parsed, err := parseRankingID(raw, field)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func optionalDouble(v *float64) *float64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func optionalInt32(v *int) *int32 {
	if v == nil {
		return nil
	}
	cp := int32(*v)
	return &cp
}

func convertBoard(b *rankingbiz.Board) *rankingv1.Board {
	if b == nil {
		return nil
	}
	return &rankingv1.Board{
		Id: b.ID.String(), SeasonId: b.SeasonID.String(), Level: b.Level, DanceType: b.DanceType,
		Status: b.Status, PublishedAt: conv.TimestampOrNil(b.PublishedAt),
		CreatedAt: timestamppb.New(b.CreatedAt), UpdatedAt: timestamppb.New(b.UpdatedAt),
	}
}

func convertResultScore(sc *rankingbiz.ResultScore) *rankingv1.ResultScore {
	if sc == nil {
		return nil
	}
	return &rankingv1.ResultScore{
		Id: sc.ID.String(), Round: sc.Round, JudgeNo: int32(sc.JudgeNo),
		Score: sc.Score, CreatedAt: timestamppb.New(sc.CreatedAt),
	}
}

func convertResult(r *rankingbiz.Result) *rankingv1.Result {
	if r == nil {
		return nil
	}
	out := &rankingv1.Result{
		Id:                      r.ID.String(),
		EventId:                 r.EventID.String(),
		BoardId:                 r.BoardID.String(),
		PlayerId:                r.PlayerID.String(),
		InstitutionNameSnapshot: conv.DerefString(r.InstitutionNameSnapshot),
		Award:                   r.Award,
		RegularTotal:            optionalDouble(r.RegularTotal),
		FinalTotal:              optionalDouble(r.FinalTotal),
		Points:                  int32(r.Points),
		PrizeAmount:             r.PrizeAmount,
		AdvancedToFinal:         r.AdvancedToFinal,
		Remark:                  conv.DerefString(r.Remark),
		Status:                  r.Status,
		ImportBatch:             conv.DerefString(r.ImportBatch),
		CreatedByAdminId:        derefUUIDString(r.CreatedByAdminID),
		Scores:                  make([]*rankingv1.ResultScore, 0, len(r.Scores)),
		CreatedAt:               timestamppb.New(r.CreatedAt),
		UpdatedAt:               timestamppb.New(r.UpdatedAt),
	}
	if r.InstitutionID != nil {
		out.InstitutionId = r.InstitutionID.String()
	}
	for _, sc := range r.Scores {
		out.Scores = append(out.Scores, convertResultScore(sc))
	}
	return out
}

func derefUUIDString(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func convertPlayerPoint(p *rankingbiz.PlayerPoint) *rankingv1.PlayerPoint {
	if p == nil {
		return nil
	}
	return &rankingv1.PlayerPoint{
		Id: p.ID.String(), SeasonId: p.SeasonID.String(), BoardId: p.BoardID.String(),
		PlayerId: p.PlayerID.String(), TotalPoints: int32(p.TotalPoints), UsedEventIds: p.UsedEventIDs,
		Rank: optionalInt32(p.Rank), DisplayName: conv.DerefString(p.DisplayName), Hidden: p.Hidden,
		ComputedAt: conv.TimestampOrNil(p.ComputedAt),
		CreatedAt:  timestamppb.New(p.CreatedAt), UpdatedAt: timestamppb.New(p.UpdatedAt),
	}
}

func convertPlayerPointView(v *rankingbiz.PlayerPointView) *rankingv1.PlayerPointView {
	if v == nil || v.Point == nil {
		return nil
	}
	p := v.Point
	return &rankingv1.PlayerPointView{
		Id: p.ID.String(), SeasonId: p.SeasonID.String(), BoardId: p.BoardID.String(),
		PlayerId: p.PlayerID.String(), PlayerName: v.PlayerName, PlayerNo: v.PlayerNo,
		AvatarPath: conv.DerefString(v.AvatarPath), TotalPoints: int32(p.TotalPoints),
		UsedEventIds: p.UsedEventIDs, Rank: optionalInt32(p.Rank),
		DisplayName: conv.DerefString(p.DisplayName), Hidden: p.Hidden,
		ComputedAt: conv.TimestampOrNil(p.ComputedAt),
	}
}

func convertQualification(q *rankingbiz.FinalQualification) *rankingv1.FinalQualification {
	if q == nil {
		return nil
	}
	return &rankingv1.FinalQualification{
		Id: q.ID.String(), SeasonId: q.SeasonID.String(), BoardId: q.BoardID.String(),
		PlayerId: q.PlayerID.String(), Source: q.Source, Reason: conv.DerefString(q.Reason),
		Status: q.Status, CreatedByAdminId: derefUUIDString(q.CreatedByAdminID),
		CreatedAt: timestamppb.New(q.CreatedAt), UpdatedAt: timestamppb.New(q.UpdatedAt),
	}
}

func convertInstitutionPoint(p *rankingbiz.InstitutionPoint) *rankingv1.InstitutionPoint {
	if p == nil {
		return nil
	}
	return &rankingv1.InstitutionPoint{
		Id: p.ID.String(), SeasonId: p.SeasonID.String(), InstitutionName: p.InstitutionName,
		TotalPoints: int32(p.TotalPoints), PlayerCount: int32(p.PlayerCount),
		Rank: optionalInt32(p.Rank), ComputedAt: conv.TimestampOrNil(p.ComputedAt),
	}
}

func convertPrize(p *rankingbiz.Prize) *rankingv1.Prize {
	if p == nil {
		return nil
	}
	return &rankingv1.Prize{
		Id: p.ID.String(), SeasonId: p.SeasonID.String(),
		EventId: derefUUIDString(p.EventID), BoardId: derefUUIDString(p.BoardID),
		PlayerId: derefUUIDString(p.PlayerID), InstitutionName: conv.DerefString(p.InstitutionName),
		Award: p.Award, Amount: p.Amount, Status: p.Status,
		GrantedAt: conv.TimestampOrNil(p.GrantedAt), GranteeNote: conv.DerefString(p.GranteeNote),
		CreatedAt: timestamppb.New(p.CreatedAt), UpdatedAt: timestamppb.New(p.UpdatedAt),
	}
}

func convertScoreInputs(inputs []*rankingv1.ScoreInput) []*rankingbiz.ScoreInput {
	out := make([]*rankingbiz.ScoreInput, 0, len(inputs))
	for _, in := range inputs {
		if in == nil {
			continue
		}
		out = append(out, &rankingbiz.ScoreInput{Round: in.Round, JudgeNo: int(in.JudgeNo), Score: in.Score})
	}
	return out
}

// RankingService 是榜单中心管理端与公开榜单的传输层适配器。
type RankingService struct {
	adminv1.UnimplementedRankingServiceServer

	uc *rankingbiz.RankingUsecase
}

// NewRankingService 构造榜单服务。
func NewRankingService(uc *rankingbiz.RankingUsecase) *RankingService {
	return &RankingService{uc: uc}
}

// CreateBoard 创建赛季榜单。
func (s *RankingService) CreateBoard(ctx context.Context, req *rankingv1.CreateBoardRequest) (*rankingv1.Board, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseRankingID(req.SeasonId, "season_id")
	if err != nil {
		return nil, err
	}
	board, err := s.uc.CreateBoard(ctx, &rankingbiz.Board{
		SeasonID: seasonID, Level: req.Level, DanceType: req.DanceType,
	})
	if err != nil {
		return nil, err
	}
	return convertBoard(board), nil
}

// ListBoards 查询榜单列表。
func (s *RankingService) ListBoards(ctx context.Context, req *rankingv1.ListBoardsRequest) (*rankingv1.BoardSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseOptionalRankingID(req.SeasonId, "season_id")
	if err != nil {
		return nil, err
	}
	boards, err := s.uc.ListBoards(ctx, &rankingbiz.BoardFilter{
		SeasonID: seasonID, Level: req.Level, DanceType: req.DanceType, Status: req.Status,
	})
	if err != nil {
		return nil, err
	}
	set := &rankingv1.BoardSet{Boards: make([]*rankingv1.Board, 0, len(boards))}
	for _, b := range boards {
		set.Boards = append(set.Boards, convertBoard(b))
	}
	return set, nil
}

// PublishBoard 发布榜单。
func (s *RankingService) PublishBoard(ctx context.Context, req *rankingv1.PublishBoardRequest) (*rankingv1.Board, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRankingID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	board, err := s.uc.PublishBoard(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertBoard(board), nil
}

// ListResults 查询成绩列表。
func (s *RankingService) ListResults(ctx context.Context, req *rankingv1.ListResultsRequest) (*rankingv1.ResultSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseOptionalRankingID(req.EventId, "event_id")
	if err != nil {
		return nil, err
	}
	boardID, err := parseOptionalRankingID(req.BoardId, "board_id")
	if err != nil {
		return nil, err
	}
	seasonID, err := parseOptionalRankingID(req.SeasonId, "season_id")
	if err != nil {
		return nil, err
	}
	results, err := s.uc.ListResults(ctx, &rankingbiz.ResultFilter{
		EventID: eventID, BoardID: boardID, SeasonID: seasonID,
		Level: req.Level, DanceType: req.DanceType, Status: req.Status,
	})
	if err != nil {
		return nil, err
	}
	set := &rankingv1.ResultSet{Results: make([]*rankingv1.Result, 0, len(results))}
	for _, r := range results {
		set.Results = append(set.Results, convertResult(r))
	}
	return set, nil
}

// PublishEventScores 发布赛事榜单成绩。
func (s *RankingService) PublishEventScores(ctx context.Context, req *rankingv1.PublishEventScoresRequest) (*rankingv1.PublishEventScoresResponse, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	eventID, err := parseRankingID(req.EventId, "event_id")
	if err != nil {
		return nil, err
	}
	boardID, err := parseRankingID(req.BoardId, "board_id")
	if err != nil {
		return nil, err
	}
	rows := make([]*rankingbiz.ScorePublishRow, 0, len(req.Rows))
	for _, row := range req.Rows {
		if row == nil {
			continue
		}
		playerID, err := parseRankingID(row.PlayerId, "player_id")
		if err != nil {
			return nil, err
		}
		rows = append(rows, &rankingbiz.ScorePublishRow{
			PlayerID:                playerID,
			Award:                   row.Award,
			AdvancedToFinal:         row.AdvancedToFinal,
			Remark:                  conv.StringPtrOrNil(row.Remark),
			InstitutionNameSnapshot: conv.StringPtrOrNil(row.InstitutionName),
			RegularTotal:            optionalDouble(row.RegularTotal),
			FinalTotal:              optionalDouble(row.FinalTotal),
			Scores:                  convertScoreInputs(row.Scores),
		})
	}
	results, err := s.uc.PublishEventScores(ctx, eventID, boardID, rows, conv.StringPtrOrNil(req.ImportBatch), auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	resp := &rankingv1.PublishEventScoresResponse{Results: make([]*rankingv1.Result, 0, len(results))}
	for _, r := range results {
		resp.Results = append(resp.Results, convertResult(r))
	}
	return resp, nil
}

// CorrectResult 成绩纠错。
func (s *RankingService) CorrectResult(ctx context.Context, req *rankingv1.CorrectResultRequest) (*rankingv1.Result, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRankingID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.CorrectResult(ctx, id, &rankingbiz.ResultCorrection{
		Award:           req.Award,
		AdvancedToFinal: req.AdvancedToFinal,
		Remark:          conv.StringPtrOrNil(req.Remark),
		RegularTotal:    optionalDouble(req.RegularTotal),
		FinalTotal:      optionalDouble(req.FinalTotal),
		Scores:          convertScoreInputs(req.Scores),
	}, auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertResult(updated), nil
}

// ListBoardPoints 查询后台榜单积分快照。
func (s *RankingService) ListBoardPoints(ctx context.Context, req *rankingv1.ListBoardPointsRequest) (*rankingv1.PlayerPointSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	boardID, err := parseRankingID(req.BoardId, "board_id")
	if err != nil {
		return nil, err
	}
	views, err := s.uc.ListBoardPoints(ctx, boardID, req.IncludeHidden)
	if err != nil {
		return nil, err
	}
	set := &rankingv1.PlayerPointSet{Points: make([]*rankingv1.PlayerPointView, 0, len(views))}
	for _, v := range views {
		set.Points = append(set.Points, convertPlayerPointView(v))
	}
	return set, nil
}

// UpdatePointVisibility 设置榜单展示名或隐藏。
func (s *RankingService) UpdatePointVisibility(ctx context.Context, req *rankingv1.UpdatePointVisibilityRequest) (*rankingv1.PlayerPoint, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRankingID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	setDisplayName := req.DisplayName != nil
	updated, err := s.uc.UpdatePointVisibility(ctx, id, req.DisplayName, setDisplayName, req.Hidden)
	if err != nil {
		return nil, err
	}
	return convertPlayerPoint(updated), nil
}

// ListQualifications 查询总决赛资格名单。
func (s *RankingService) ListQualifications(ctx context.Context, req *rankingv1.ListQualificationsRequest) (*rankingv1.QualificationSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseRankingID(req.SeasonId, "season_id")
	if err != nil {
		return nil, err
	}
	boardID, err := parseOptionalRankingID(req.BoardId, "board_id")
	if err != nil {
		return nil, err
	}
	quals, err := s.uc.ListQualifications(ctx, seasonID, boardID, req.Status)
	if err != nil {
		return nil, err
	}
	set := &rankingv1.QualificationSet{Qualifications: make([]*rankingv1.FinalQualification, 0, len(quals))}
	for _, q := range quals {
		set.Qualifications = append(set.Qualifications, convertQualification(q))
	}
	return set, nil
}

// CreateQualification 手动增补总决赛资格。
func (s *RankingService) CreateQualification(ctx context.Context, req *rankingv1.CreateQualificationRequest) (*rankingv1.FinalQualification, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseRankingID(req.SeasonId, "season_id")
	if err != nil {
		return nil, err
	}
	boardID, err := parseRankingID(req.BoardId, "board_id")
	if err != nil {
		return nil, err
	}
	playerID, err := parseRankingID(req.PlayerId, "player_id")
	if err != nil {
		return nil, err
	}
	created, err := s.uc.AddManualQualification(ctx, seasonID, boardID, playerID, req.Reason, auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertQualification(created), nil
}

// CancelQualification 取消资格记录。
func (s *RankingService) CancelQualification(ctx context.Context, req *rankingv1.CancelQualificationRequest) (*rankingv1.FinalQualification, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRankingID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.CancelQualification(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertQualification(updated), nil
}

// ListInstitutionPoints 查询后台机构年度榜。
func (s *RankingService) ListInstitutionPoints(ctx context.Context, req *rankingv1.ListInstitutionPointsRequest) (*rankingv1.InstitutionPointSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseRankingID(req.SeasonId, "season_id")
	if err != nil {
		return nil, err
	}
	rows, err := s.uc.ListInstitutionPoints(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	set := &rankingv1.InstitutionPointSet{Institutions: make([]*rankingv1.InstitutionPoint, 0, len(rows))}
	for _, row := range rows {
		set.Institutions = append(set.Institutions, convertInstitutionPoint(row))
	}
	return set, nil
}

// ListPrizes 查询奖金明细。
func (s *RankingService) ListPrizes(ctx context.Context, req *rankingv1.ListPrizesRequest) (*rankingv1.PrizeSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	seasonID, err := parseOptionalRankingID(req.SeasonId, "season_id")
	if err != nil {
		return nil, err
	}
	eventID, err := parseOptionalRankingID(req.EventId, "event_id")
	if err != nil {
		return nil, err
	}
	prizes, err := s.uc.ListPrizes(ctx, &rankingbiz.PrizeFilter{SeasonID: seasonID, EventID: eventID, Status: req.Status})
	if err != nil {
		return nil, err
	}
	set := &rankingv1.PrizeSet{Prizes: make([]*rankingv1.Prize, 0, len(prizes))}
	for _, p := range prizes {
		set.Prizes = append(set.Prizes, convertPrize(p))
	}
	return set, nil
}

// UpdatePrize 调整未发放奖金金额。
func (s *RankingService) UpdatePrize(ctx context.Context, req *rankingv1.UpdatePrizeRequest) (*rankingv1.Prize, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRankingID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.UpdatePrizeAmount(ctx, id, req.Amount, req.Note)
	if err != nil {
		return nil, err
	}
	return convertPrize(updated), nil
}

// GrantPrize 登记奖金发放。
func (s *RankingService) GrantPrize(ctx context.Context, req *rankingv1.GrantPrizeRequest) (*rankingv1.Prize, error) {
	if err := requireAdminWrite(ctx); err != nil {
		return nil, err
	}
	id, err := parseRankingID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.GrantPrize(ctx, id, conv.StringPtrOrNil(req.Note))
	if err != nil {
		return nil, err
	}
	return convertPrize(updated), nil
}

// PublicRanking 公开榜单（免登录）。
func (s *RankingService) PublicRanking(ctx context.Context, req *rankingv1.PublicRankingRequest) (*rankingv1.PublicRankingResponse, error) {
	seasonID, err := parseOptionalRankingID(req.SeasonId, "season_id")
	if err != nil {
		return nil, err
	}
	res, err := s.uc.PublicRanking(ctx, req.Level, req.DanceType, seasonID)
	if err != nil {
		return nil, err
	}
	resp := &rankingv1.PublicRankingResponse{
		BoardId:   res.Board.ID.String(),
		UpdatedAt: conv.TimestampOrNil(res.UpdatedAt),
		Direct:    make([]*rankingv1.PublicRankingEntry, 0, len(res.Direct)),
		Ranking:   make([]*rankingv1.PublicRankingEntry, 0, len(res.Ranking)),
	}
	for _, e := range res.Direct {
		resp.Direct = append(resp.Direct, convertPublicEntry(e))
	}
	for _, e := range res.Ranking {
		resp.Ranking = append(resp.Ranking, convertPublicEntry(e))
	}
	return resp, nil
}

func convertPublicEntry(e *rankingbiz.PublicRankingEntry) *rankingv1.PublicRankingEntry {
	if e == nil {
		return nil
	}
	return &rankingv1.PublicRankingEntry{
		PointId: e.PointID.String(), PlayerId: e.PlayerID.String(), Rank: optionalInt32(e.Rank),
		Name: e.Name, AvatarUrl: e.AvatarURL, TotalPoints: int32(e.TotalPoints), IsDirect: e.IsDirect,
	}
}

// PublicInstitutionRanking 公开机构年度榜（免登录）。
func (s *RankingService) PublicInstitutionRanking(ctx context.Context, req *rankingv1.PublicInstitutionRankingRequest) (*rankingv1.PublicInstitutionRankingResponse, error) {
	seasonID, err := parseOptionalRankingID(req.SeasonId, "season_id")
	if err != nil {
		return nil, err
	}
	res, err := s.uc.PublicInstitutionRanking(ctx, seasonID)
	if err != nil {
		return nil, err
	}
	resp := &rankingv1.PublicInstitutionRankingResponse{
		UpdatedAt:    conv.TimestampOrNil(res.UpdatedAt),
		Institutions: make([]*rankingv1.PublicInstitutionRow, 0, len(res.Institutions)),
	}
	for _, row := range res.Institutions {
		resp.Institutions = append(resp.Institutions, &rankingv1.PublicInstitutionRow{
			Rank: int32(row.Rank), Name: row.Name, TotalPoints: int32(row.TotalPoints),
			PlayerCount: int32(row.PlayerCount), Honor: row.Honor,
		})
	}
	return resp, nil
}

// PublicDancer 公开选手积分详情（免登录）。
func (s *RankingService) PublicDancer(ctx context.Context, req *rankingv1.PublicDancerRequest) (*rankingv1.PublicDancerResponse, error) {
	entryID, err := parseRankingID(req.EntryId, "entry_id")
	if err != nil {
		return nil, err
	}
	detail, err := s.uc.PublicDancer(ctx, entryID)
	if err != nil {
		return nil, err
	}
	resp := &rankingv1.PublicDancerResponse{
		Id:            detail.Point.ID.String(),
		PlayerId:      detail.PlayerID.String(),
		Name:          detail.Name,
		AvatarUrl:     detail.AvatarURL,
		Board:         &rankingv1.DancerBoardRef{Level: detail.Board.Level, DanceType: detail.Board.DanceType},
		Rank:          optionalInt32(detail.Rank),
		TotalPoints:   int32(detail.TotalPoints),
		CountedEvents: make([]*rankingv1.DancerEvent, 0, len(detail.CountedEvents)),
		History:       make([]*rankingv1.DancerEvent, 0, len(detail.History)),
		Honors:        append([]string(nil), detail.Honors...),
	}
	for _, ev := range detail.CountedEvents {
		resp.CountedEvents = append(resp.CountedEvents, convertDancerEvent(ev))
	}
	for _, ev := range detail.History {
		resp.History = append(resp.History, convertDancerEvent(ev))
	}
	if detail.Qualification != nil {
		resp.Qualification = &rankingv1.DancerQualification{
			Type: detail.Qualification.Type, Source: detail.Qualification.Source,
		}
	}
	return resp, nil
}

func convertDancerEvent(ev *rankingbiz.DancerEvent) *rankingv1.DancerEvent {
	if ev == nil {
		return nil
	}
	return &rankingv1.DancerEvent{
		EventName: ev.EventName, EventDate: conv.TimestampOrNil(ev.EventDate),
		Level: ev.Level, Award: ev.Award, Points: int32(ev.Points),
	}
}
