package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-kratos/kratos/v3/errors"
	httpk "github.com/go-kratos/kratos/v3/transport/http"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	judgev1 "github.com/welcomemonth/uwum-elite/api/judge/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	judgebiz "github.com/welcomemonth/uwum-elite/internal/biz/judge"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// parseJudgeLinkID 解析评分链接 ID。
func parseJudgeLinkID(raw string) (uuid.UUID, error) {
	return conv.ParseUUIDOrErr(raw, judgebiz.ErrInvalidScoringLinkID)
}

// convertJudgeLink 将评分链接 DO 转换为 DTO。
func convertJudgeLink(l *judgebiz.ScoringLink) *judgev1.JudgeScoringLink {
	if l == nil {
		return nil
	}
	h5Path := ""
	if l.LinkToken != "" {
		h5Path = "/judge/" + l.LinkToken
	}
	return &judgev1.JudgeScoringLink{
		Id:            l.ID.String(),
		EventId:       l.EventID.String(),
		EventName:     l.EventName,
		EventStatus:   l.EventStatus,
		EventDate:     conv.TimestampOrNil(l.EventDate),
		LinkId:        l.LinkID.String(),
		Token:         l.LinkToken,
		Status:        l.LinkStatus,
		H5Path:        h5Path,
		OnlineDevices: int32(l.OnlineDevices),
		CreatedAt:     timestamppb.New(l.CreatedAt),
		UpdatedAt:     timestamppb.New(l.UpdatedAt),
	}
}

// convertJudgeDevices 将在线设备 DO 转换为后台只读 DTO。
func convertJudgeDevices(devices []*judgebiz.Device) []*judgev1.JudgeOnlineDevice {
	out := make([]*judgev1.JudgeOnlineDevice, 0, len(devices))
	for _, d := range devices {
		if d == nil {
			continue
		}
		item := &judgev1.JudgeOnlineDevice{
			JudgeNo:      int32(d.SlotNo),
			CurrentIndex: int32(d.CurrentIndex),
			Pending:      d.Pending,
			LastSeenAt:   timestamppb.New(d.LastSeenAt),
		}
		if d.CurrentLevel != nil {
			item.Level = *d.CurrentLevel
		}
		if d.CurrentDanceType != nil {
			item.DanceType = *d.CurrentDanceType
		}
		if d.CurrentRound != nil {
			item.Round = *d.CurrentRound
		}
		out = append(out, item)
	}
	return out
}

// convertJudgeScoreBoard 将评分矩阵 DO 转换为 DTO。
func convertJudgeScoreBoard(board *judgebiz.ScoreBoard) *judgev1.JudgeScoreBoardResponse {
	if board == nil {
		return nil
	}
	out := &judgev1.JudgeScoreBoardResponse{
		Link:         convertJudgeLink(board.Link),
		Level:        board.Level,
		DanceType:    board.DanceType,
		Round:        board.Round,
		LotteryReady: board.LotteryReady,
		Message:      board.Message,
		Rows:         make([]*judgev1.JudgePerformerRow, 0, len(board.Rows)),
		Devices:      convertJudgeDevices(board.Devices),
	}
	for _, row := range board.Rows {
		if row == nil || row.Performer == nil {
			continue
		}
		p := row.Performer
		item := &judgev1.JudgePerformerRow{
			OrderNo:     int32(p.OrderNo),
			PlayerId:    p.PlayerID.String(),
			Name:        p.Name,
			Institution: p.Institution,
			Program:     p.Program,
			GroupLetter: p.GroupLetter,
			SlotNo:      int32(p.SlotNo),
			TotalScore:  row.TotalScore,
			Scores:      make([]*judgev1.JudgeScoreEntry, 0, len(row.Scores)),
		}
		for _, sc := range row.Scores {
			item.Scores = append(item.Scores, &judgev1.JudgeScoreEntry{
				JudgeNo:   int32(sc.JudgeNo),
				Score:     sc.Score,
				CreatedAt: timestamppb.New(sc.CreatedAt),
			})
		}
		out.Rows = append(out.Rows, item)
	}
	return out
}

// convertH5JudgeState 将 H5 状态 DO 转换为 DTO。
func convertH5JudgeState(st *judgebiz.H5State) *judgev1.H5JudgeState {
	if st == nil {
		return nil
	}
	out := &judgev1.H5JudgeState{
		EventName:     st.EventName,
		Status:        st.Status,
		JudgeNo:       int32(st.JudgeNo),
		OnlineDevices: int32(st.OnlineDevices),
		MaxDevices:    int32(st.MaxDevices),
		InScope:       st.InScope,
		Level:         st.Level,
		DanceType:     st.DanceType,
		Round:         st.Round,
		LotteryReady:  st.LotteryReady,
		WaitingReason: st.WaitingReason,
		CanScore:      st.CanScore,
		CurrentIndex:  int32(st.CurrentIndex),
		Total:         int32(st.Total),
		Pending:       st.Pending,
		Completed:     st.Completed,
		ServerTime:    timestamppb.New(st.ServerTime),
	}
	if st.Current != nil {
		avatarURL := ""
		if p := strings.TrimSpace(st.Current.AvatarPath); p != "" {
			avatarURL = "/static/" + strings.TrimPrefix(p, "/")
		}
		out.Current = &judgev1.H5JudgePerformer{
			OrderNo:     int32(st.Current.OrderNo),
			PlayerId:    st.Current.PlayerID.String(),
			Name:        st.Current.Name,
			Program:     st.Current.Program,
			GroupLetter: st.Current.GroupLetter,
			SlotNo:      int32(st.Current.SlotNo),
			AvatarUrl:   avatarURL,
		}
	}
	return out
}

// JudgeService 是评委评分管理端与 H5 的传输层适配器。
type JudgeService struct {
	adminv1.UnimplementedJudgeServiceServer

	uc *judgebiz.Usecase
}

// NewJudgeService 构造评委评分服务。
func NewJudgeService(uc *judgebiz.Usecase) *JudgeService {
	return &JudgeService{uc: uc}
}

// ListJudgeScoringLinks 查询评委评分链接列表。
func (s *JudgeService) ListJudgeScoringLinks(ctx context.Context, req *judgev1.ListJudgeScoringLinksRequest) (*judgev1.JudgeScoringLinkSet, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	filter := &judgebiz.LinkFilter{}
	if raw := strings.TrimSpace(req.EventId); raw != "" {
		eventID, err := conv.ParseUUIDOrErr(raw, eventbiz.ErrInvalidEventID)
		if err != nil {
			return nil, err
		}
		filter.EventID = &eventID
	}
	links, err := s.uc.ListLinks(ctx, filter,
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &judgev1.JudgeScoringLinkSet{
		JudgeScoringLinks: make([]*judgev1.JudgeScoringLink, 0, len(links)),
	}
	if len(links) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, l := range links {
		set.JudgeScoringLinks = append(set.JudgeScoringLinks, convertJudgeLink(l))
	}
	return set, nil
}

// GetJudgeScoringLink 查询单个评委评分链接。
func (s *JudgeService) GetJudgeScoringLink(ctx context.Context, req *judgev1.GetJudgeScoringLinkRequest) (*judgev1.JudgeScoringLink, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	id, err := parseJudgeLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	link, err := s.uc.GetLink(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertJudgeLink(link), nil
}

// CreateJudgeScoringLink 为赛事生成唯一的评委评分链接（幂等）。
func (s *JudgeService) CreateJudgeScoringLink(ctx context.Context, req *judgev1.CreateJudgeScoringLinkRequest) (*judgev1.JudgeScoringLink, error) {
	if err := requireStaffWrite(ctx); err != nil {
		return nil, err
	}
	eventID, err := conv.ParseUUIDOrErr(strings.TrimSpace(req.EventId), eventbiz.ErrInvalidEventID)
	if err != nil {
		return nil, err
	}
	link, err := s.uc.CreateLink(ctx, eventID, auth.AdminID(ctx))
	if err != nil {
		return nil, err
	}
	return convertJudgeLink(link), nil
}

// GetJudgeScoreBoard 查询评分矩阵。
func (s *JudgeService) GetJudgeScoreBoard(ctx context.Context, req *judgev1.GetJudgeScoreBoardRequest) (*judgev1.JudgeScoreBoardResponse, error) {
	if err := requireStaffRead(ctx); err != nil {
		return nil, err
	}
	id, err := parseJudgeLinkID(req.Id)
	if err != nil {
		return nil, err
	}
	board, err := s.uc.ScoreBoard(ctx, id, strings.TrimSpace(req.Level), strings.TrimSpace(req.DanceType), strings.TrimSpace(req.Round))
	if err != nil {
		return nil, err
	}
	return convertJudgeScoreBoard(board), nil
}

// ExportJudgeScoresHTTP 处理 GET /v1/judge-scoring-links/{id}/scores/export。
func (s *JudgeService) ExportJudgeScoresHTTP(ctx httpk.Context) error {
	if err := requireStaffRead(ctx); err != nil {
		return err
	}
	id, err := parseJudgeLinkID(ctx.Vars().Get("id"))
	if err != nil {
		return err
	}
	q := ctx.Query()
	board, err := s.uc.ScoreBoard(ctx, id, strings.TrimSpace(q.Get("level")), strings.TrimSpace(q.Get("dance_type")), strings.TrimSpace(q.Get("round")))
	if err != nil {
		return err
	}
	data, err := judgebiz.BuildScoreBoardExcel(board)
	if err != nil {
		return err
	}
	filename := fmt.Sprintf("judge_scores_%s_%s_%s_%s.xlsx", board.Link.EventID.String(), board.Level, board.DanceType, board.Round)
	w := ctx.Response()
	w.Header().Set("Content-Type", xlsxContentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, err = w.Write(data)
	return err
}

// GetH5JudgeMeta 返回 H5 页面元信息（免登录）。
func (s *JudgeService) GetH5JudgeMeta(ctx context.Context, req *judgev1.H5JudgeMetaRequest) (*judgev1.H5JudgeMetaResponse, error) {
	meta, err := s.uc.Meta(ctx, req.Token)
	if err != nil {
		return nil, err
	}
	return &judgev1.H5JudgeMetaResponse{
		EventName:     meta.EventName,
		EventDate:     conv.TimestampOrNil(meta.EventDate),
		Status:        meta.Status,
		ServerTime:    timestamppb.New(meta.ServerTime),
		OnlineDevices: int32(meta.OnlineDevices),
		MaxDevices:    int32(meta.MaxDevices),
	}, nil
}

// RegisterH5JudgeDevice 注册或恢复评分设备。
func (s *JudgeService) RegisterH5JudgeDevice(ctx context.Context, req *judgev1.RegisterH5JudgeDeviceRequest) (*judgev1.H5JudgeState, error) {
	st, err := s.uc.RegisterH5Device(ctx, req.Token, req.DeviceId)
	if err != nil {
		return nil, err
	}
	return convertH5JudgeState(st), nil
}

// GetH5JudgeState 刷新心跳并返回当前评分状态。
func (s *JudgeService) GetH5JudgeState(ctx context.Context, req *judgev1.H5JudgeStateRequest) (*judgev1.H5JudgeState, error) {
	st, err := s.uc.GetH5State(ctx, req.Token, req.DeviceId)
	if err != nil {
		return nil, err
	}
	return convertH5JudgeState(st), nil
}

// EnterH5JudgeScope 进入指定舞种/组别/轮次。
func (s *JudgeService) EnterH5JudgeScope(ctx context.Context, req *judgev1.EnterH5JudgeScopeRequest) (*judgev1.H5JudgeState, error) {
	st, err := s.uc.EnterH5Scope(ctx, req.Token, req.DeviceId, strings.TrimSpace(req.Level), strings.TrimSpace(req.DanceType), strings.TrimSpace(req.Round))
	if err != nil {
		return nil, err
	}
	return convertH5JudgeState(st), nil
}

// LeaveH5JudgeScope 退出当前评分组合。
func (s *JudgeService) LeaveH5JudgeScope(ctx context.Context, req *judgev1.LeaveH5JudgeScopeRequest) (*emptypb.Empty, error) {
	if err := s.uc.LeaveH5Scope(ctx, req.Token, req.DeviceId); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// SubmitH5JudgeScore 提交当前选手评分。
func (s *JudgeService) SubmitH5JudgeScore(ctx context.Context, req *judgev1.SubmitH5JudgeScoreRequest) (*judgev1.H5JudgeState, error) {
	playerID, err := uuid.Parse(strings.TrimSpace(req.PlayerId))
	if err != nil {
		return nil, errors.BadRequest(judgev1.ErrorReason_INVALID_JUDGE_PARAMETER.String(), "选手 ID 不合法")
	}
	st, err := s.uc.SubmitH5Score(ctx, req.Token, req.DeviceId, playerID, req.Score)
	if err != nil {
		return nil, err
	}
	return convertH5JudgeState(st), nil
}
