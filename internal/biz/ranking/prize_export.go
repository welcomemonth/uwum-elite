package ranking

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
)

// PrizeExportRow 是奖金发放表导出的单行 DO。
type PrizeExportRow struct {
	Seq             int
	SeasonName      string
	EventName       string
	Level           string
	DanceType       string
	PlayerName      string
	InstitutionName string
	Award           string
	Amount          int64
	Status          string
	GrantedAt       *time.Time
	Note            string
}

// ExportPrizes 查询并组装奖金发放表数据，金额保持分，由传输层换算为元。
func (uc *RankingUsecase) ExportPrizes(ctx context.Context, filter *PrizeFilter) ([]*PrizeExportRow, error) {
	if filter == nil {
		filter = &PrizeFilter{}
	}
	if filter.SeasonID != nil {
		if _, err := uc.seasons.FindByID(ctx, *filter.SeasonID); err != nil {
			return nil, err
		}
	}
	if filter.EventID != nil {
		if _, err := uc.events.FindByID(ctx, *filter.EventID); err != nil {
			return nil, err
		}
	}
	prizes, err := uc.ListPrizes(ctx, filter)
	if err != nil {
		return nil, err
	}
	seasonNames := make(map[uuid.UUID]string)
	eventNames := make(map[uuid.UUID]string)
	boardCache := make(map[uuid.UUID]*Board)
	playerNames := make(map[uuid.UUID]string)
	rows := make([]*PrizeExportRow, 0, len(prizes))
	for _, p := range prizes {
		row := &PrizeExportRow{
			Seq: len(rows) + 1, Award: p.Award, Amount: p.Amount,
			Status: p.Status, GrantedAt: p.GrantedAt, Note: conv.DerefString(p.GranteeNote),
		}
		if p.SeasonID != uuid.Nil {
			name, ok := seasonNames[p.SeasonID]
			if !ok {
				season, serr := uc.seasons.FindByID(ctx, p.SeasonID)
				if serr != nil {
					return nil, serr
				}
				name = season.Name
				seasonNames[p.SeasonID] = name
			}
			row.SeasonName = name
		}
		if p.EventID != nil {
			name, ok := eventNames[*p.EventID]
			if !ok {
				event, eerr := uc.events.FindByID(ctx, *p.EventID)
				if eerr != nil {
					return nil, eerr
				}
				name = event.Name
				eventNames[*p.EventID] = name
			}
			row.EventName = name
		}
		if p.BoardID != nil {
			board, ok := boardCache[*p.BoardID]
			if !ok {
				var berr error
				board, berr = uc.repo.FindBoardByID(ctx, *p.BoardID)
				if berr != nil {
					return nil, berr
				}
				boardCache[*p.BoardID] = board
			}
			row.Level = board.Level
			row.DanceType = board.DanceType
		}
		if p.PlayerID != nil {
			name, ok := playerNames[*p.PlayerID]
			if !ok {
				player, perr := uc.players.FindByID(ctx, *p.PlayerID)
				if perr != nil {
					return nil, perr
				}
				name = player.Name
				playerNames[*p.PlayerID] = name
			}
			row.PlayerName = name
		}
		if p.InstitutionName != nil {
			row.InstitutionName = strings.TrimSpace(*p.InstitutionName)
		}
		rows = append(rows, row)
	}
	return rows, nil
}
