package judge

import (
	"context"
	"fmt"
	"sort"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/excel"
)

// ScoreBoard 返回后台评分矩阵：按抽签顺序展示选手及各评委分数。
func (uc *Usecase) ScoreBoard(ctx context.Context, linkID uuid.UUID, level, danceType, round string) (*ScoreBoard, error) {
	if err := validateScope(level, danceType, round); err != nil {
		return nil, err
	}
	if linkID == uuid.Nil {
		return nil, ErrInvalidScoringLinkID
	}
	link, err := uc.repo.FindLinkByID(ctx, linkID)
	if err != nil {
		return nil, err
	}
	now := uc.nowUTC()
	board := &ScoreBoard{
		Link: link, Level: level, DanceType: danceType, Round: round, ServerTime: now,
	}
	entries, ready, err := uc.repo.Performers(ctx, link.EventID, level, danceType)
	if err != nil {
		return nil, err
	}
	performers, sortedOK := sortPerformers(entries)
	if !ready {
		board.Message = "抽签尚未完成"
	} else if len(entries) == 0 {
		board.Message = "该组别/舞种暂无出场名单"
	} else if !sortedOK {
		board.Message = "出场顺序尚未生成"
	} else {
		board.LotteryReady = true
	}
	if board.LotteryReady {
		scores, err := uc.repo.ListScores(ctx, link.EventID, level, danceType, round)
		if err != nil {
			return nil, err
		}
		byPlayer := make(map[uuid.UUID]map[int]*JudgeScore, len(scores))
		for _, sc := range scores {
			if sc == nil {
				continue
			}
			if byPlayer[sc.PlayerID] == nil {
				byPlayer[sc.PlayerID] = make(map[int]*JudgeScore)
			}
			byPlayer[sc.PlayerID][sc.JudgeNo] = sc
		}
		for _, p := range performers {
			row := &BoardRow{Performer: p}
			for _, sc := range byPlayer[p.PlayerID] {
				row.Scores = append(row.Scores, sc)
				row.TotalScore += sc.Score
			}
			sort.SliceStable(row.Scores, func(i, j int) bool {
				return row.Scores[i].JudgeNo < row.Scores[j].JudgeNo
			})
			board.Rows = append(board.Rows, row)
		}
	}
	devices, err := uc.repo.ListActiveDevices(ctx, link.EventID, now.Add(-HeartbeatTTL))
	if err != nil {
		return nil, err
	}
	board.Devices = devices
	return board, nil
}

// BuildScoreBoardExcel 将评分矩阵导出为 xlsx。
func BuildScoreBoardExcel(board *ScoreBoard) ([]byte, error) {
	if board == nil {
		return nil, invalidJudgeParam("评分矩阵不能为空")
	}
	eventName := ""
	if board.Link != nil {
		eventName = board.Link.EventName
	}
	rows := make([][]any, 0, len(board.Rows))
	for _, row := range board.Rows {
		p := row.Performer
		scoreByJudge := make(map[int]float64, 3)
		for _, sc := range row.Scores {
			scoreByJudge[sc.JudgeNo] = sc.Score
		}
		var j1, j2, j3, total any = "", "", "", ""
		hasScore := false
		if v, ok := scoreByJudge[1]; ok {
			j1 = v
			hasScore = true
		}
		if v, ok := scoreByJudge[2]; ok {
			j2 = v
			hasScore = true
		}
		if v, ok := scoreByJudge[3]; ok {
			j3 = v
			hasScore = true
		}
		if hasScore {
			total = row.TotalScore
		}
		orderNo := ""
		if p != nil {
			orderNo = fmt.Sprintf("%s-%d", p.GroupLetter, p.SlotNo)
		}
		name, institution, program := "", "", ""
		if p != nil {
			name, institution, program = p.Name, p.Institution, p.Program
		}
		rows = append(rows, []any{orderNo, name, institution, program, j1, j2, j3, total})
	}
	return excel.WriteWorkbook(
		excel.Sheet{
			Name: "评委评分",
			Columns: []excel.Column{
				{Header: "出场号", Width: 12},
				{Header: "姓名", Width: 16},
				{Header: "机构", Width: 24},
				{Header: "节目", Width: 24},
				{Header: "评委1", Width: 10},
				{Header: "评委2", Width: 10},
				{Header: "评委3", Width: 10},
				{Header: "合计", Width: 10},
			},
			Rows: rows,
		},
		excel.Sheet{
			Name: "场次信息",
			Columns: []excel.Column{
				{Header: "项目", Width: 16},
				{Header: "内容", Width: 48},
			},
			Rows: [][]any{
				{"赛事", eventName},
				{"组别", board.Level},
				{"舞种", board.DanceType},
				{"轮次", board.Round},
				{"导出时间", board.ServerTime.In(excel.DefaultLocation).Format(excel.TimeLayout)},
			},
		},
	)
}
