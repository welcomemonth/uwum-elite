package lottery

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	linkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	wechatofficialbiz "github.com/welcomemonth/uwum-elite/internal/biz/wechatofficial"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
)

// 抽签 H5 状态与结果枚举。
const (
	H5StatusNotStarted = "not_started"
	H5StatusOngoing    = "ongoing"
	H5StatusEnded      = "ended"

	H5DrawStatusDrawn        = "drawn"
	H5DrawStatusAlreadyDrawn = "already_drawn"
	H5DrawStatusChooseGenre  = "choose_genre"
)

// OfficialIdentityResolver 解析公众号网页授权身份并映射到统一用户。
type OfficialIdentityResolver interface {
	ResolveOfficialAccountIdentity(ctx context.Context, input *userbiz.WechatIdentityInput) (*userbiz.ResolveResult, error)
}

// H5Genre 是抽签 H5 展示舞种。
type H5Genre struct {
	Key   string
	Label string
}

// H5Meta 是抽签 H5 页面元信息。
type H5Meta struct {
	EventName        string
	Genres           []*H5Genre
	StartAt          *time.Time
	EndAt            *time.Time
	ServerTime       time.Time
	Status           string
	Disabled         bool
	CompetitionTime  string
	CompetitionVenue string
	Authorized       bool
}

// H5Slot 是抽签槽位。
type H5Slot struct {
	Letter string
	No     int
}

// H5Entry 是 H5 返回的选手抽签条目（仅含安全字段，不包含证件号/手机号/内部 ID）。
type H5Entry struct {
	Name        string
	Genre       string
	GenreLabel  string
	AgeGroup    string
	Program     string
	Institution string
	Slot        *H5Slot
	DrawnAt     *time.Time
	AutoDrawn   bool
	Drawn       bool
}

// H5Choice 是抽签需选择舞种时的选项。
type H5Choice struct {
	Key   string
	Label string
}

// H5DrawResult 是 H5 抽签结果。
type H5DrawResult struct {
	Status  string
	Entries []*H5Entry
	Choices []*H5Choice
}

// LotteryH5Usecase 负责抽签 H5 免登录查询与抽签流程（公众号网页授权、截止后查询自动分配）。
type LotteryH5Usecase struct {
	repo     LotterySessionRepo
	players  playerbiz.PlayerRepo
	events   eventbiz.EventRepo
	official wechatofficialbiz.Provider
	users    OfficialIdentityResolver
	options  H5Options
	recorder audit.Recorder
}

// NewLotteryH5Usecase 创建抽签 H5 用例。
func NewLotteryH5Usecase(
	repo LotterySessionRepo,
	players playerbiz.PlayerRepo,
	events eventbiz.EventRepo,
	official wechatofficialbiz.Provider,
	users OfficialIdentityResolver,
	options H5Options,
	recorder audit.Recorder,
) *LotteryH5Usecase {
	options.BaseURL = strings.TrimRight(strings.TrimSpace(options.BaseURL), "/")
	options.AuthMode = strings.ToLower(strings.TrimSpace(options.AuthMode))
	if options.AuthMode != H5AuthModeOpen {
		options.AuthMode = H5AuthModeWechat
	}
	return &LotteryH5Usecase{
		repo: repo, players: players, events: events,
		official: official, users: users, options: options, recorder: recorder,
	}
}

func (uc *LotteryH5Usecase) resolveSession(ctx context.Context, token string) (*LotterySession, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrLotterySessionNotFound
	}
	return uc.repo.FindSessionByToken(ctx, token)
}

func sessionDisabled(session *LotterySession) bool {
	return session != nil && session.LinkStatus != "" && session.LinkStatus != linkbiz.StatusActive
}

func h5StatusOf(session *LotterySession, now time.Time) string {
	if session.StartAt != nil && now.Before(*session.StartAt) {
		return H5StatusNotStarted
	}
	if session.EndAt != nil && !now.Before(*session.EndAt) {
		return H5StatusEnded
	}
	return H5StatusOngoing
}

func sessionGenres(session *LotterySession) []*H5Genre {
	seen := make(map[string]bool)
	for _, g := range session.Groups {
		if g != nil {
			seen[g.Genre] = true
		}
	}
	for _, e := range session.Entries {
		if e != nil {
			seen[e.Genre] = true
		}
	}
	out := make([]*H5Genre, 0, 2)
	if seen["classical"] {
		out = append(out, &H5Genre{Key: "classical", Label: genreLabel("classical")})
	}
	if seen["folk"] {
		out = append(out, &H5Genre{Key: "folk", Label: genreLabel("folk")})
	}
	// 兜底：未知舞种也按出现顺序去重展示（正常数据不会出现）
	emitted := map[string]bool{"classical": true, "folk": true}
	for _, e := range session.Entries {
		if e == nil || emitted[e.Genre] {
			continue
		}
		emitted[e.Genre] = true
		out = append(out, &H5Genre{Key: e.Genre, Label: genreLabel(e.Genre)})
	}
	return out
}

func (uc *LotteryH5Usecase) competitionInfo(ctx context.Context, session *LotterySession) (string, string) {
	competitionTime := conv.DerefString(session.CompetitionTime)
	competitionVenue := conv.DerefString(session.CompetitionVenue)
	if session.EventID == nil || uc.events == nil {
		return competitionTime, competitionVenue
	}
	event, err := uc.events.FindByID(ctx, *session.EventID)
	if err != nil || event == nil {
		return competitionTime, competitionVenue
	}
	if v := strings.TrimSpace(event.Venue); v != "" {
		competitionVenue = v
	}
	if event.EventDate != nil {
		date := event.EventDate.In(time.Local).Format("2006-01-02")
		if event.Timeline.StartAt != nil {
			competitionTime = date + " " + event.Timeline.StartAt.In(time.Local).Format("15:04")
		} else {
			competitionTime = date
		}
	} else if event.Timeline.StartAt != nil && competitionTime == "" {
		competitionTime = event.Timeline.StartAt.In(time.Local).Format("2006-01-02 15:04")
	}
	return competitionTime, competitionVenue
}

// GetH5Meta 返回抽签 H5 页面元信息（停用链接也返回元信息并置 disabled=true）。
func (uc *LotteryH5Usecase) GetH5Meta(ctx context.Context, token string, authorized bool) (*H5Meta, error) {
	session, err := uc.resolveSession(ctx, token)
	if err != nil {
		return nil, err
	}
	now := uc.nowTime()
	competitionTime, competitionVenue := uc.competitionInfo(ctx, session)
	return &H5Meta{
		EventName:        session.EventName,
		Genres:           sessionGenres(session),
		StartAt:          session.StartAt,
		EndAt:            session.EndAt,
		ServerTime:       now,
		Status:           h5StatusOf(session, now),
		Disabled:         sessionDisabled(session),
		CompetitionTime:  competitionTime,
		CompetitionVenue: competitionVenue,
		Authorized:       authorized,
	}, nil
}

func h5Entries(entries []*LotteryEntry) []*H5Entry {
	out := make([]*H5Entry, 0, len(entries))
	for _, e := range entries {
		if e == nil {
			continue
		}
		item := &H5Entry{
			Name:        e.NameSnapshot,
			Genre:       e.Genre,
			GenreLabel:  genreLabel(e.Genre),
			AgeGroup:    e.AgeGroup,
			Program:     conv.DerefString(e.ProgramSnapshot),
			Institution: conv.DerefString(e.InstitutionSnapshot),
			DrawnAt:     e.DrawnAt,
			AutoDrawn:   e.AutoDrawn,
		}
		if e.GroupLetter != nil && e.SlotNo != nil {
			item.Slot = &H5Slot{Letter: *e.GroupLetter, No: *e.SlotNo}
			item.Drawn = true
		}
		out = append(out, item)
	}
	return out
}

func normalizeH5Name(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}

func (uc *LotteryH5Usecase) findMatchedEntries(ctx context.Context, session *LotterySession, idCard, name string) ([]*LotteryEntry, error) {
	idCard = strings.TrimSpace(idCard)
	if idCard == "" {
		return nil, invalidLotteryParam("证件号不能为空")
	}
	normalized := playerbiz.NormalizeIDCardText(idCard)
	if normalized == "" {
		return nil, invalidLotteryParam("证件号不能为空")
	}
	hash := playerbiz.HashIDCard(normalized)
	player, err := uc.players.FindByIDCardHash(ctx, hash)
	if err != nil {
		if errors.Is(err, playerbiz.ErrPlayerNotFound) {
			return nil, ErrLotteryH5NotMatched
		}
		return nil, err
	}
	matched := make([]*LotteryEntry, 0)
	for _, e := range session.Entries {
		if e != nil && e.PlayerID == player.ID {
			matched = append(matched, e)
		}
	}
	if len(matched) == 0 {
		return nil, ErrLotteryH5NotMatched
	}
	wantName := normalizeH5Name(name)
	if wantName != "" {
		found := false
		for _, e := range matched {
			if normalizeH5Name(e.NameSnapshot) == wantName {
				found = true
				break
			}
		}
		if !found {
			return nil, ErrLotteryH5NotMatched
		}
	}
	return matched, nil
}

// maybeAutoDraw 在已过截止时间且仍有未抽条目时触发自动分配（查询/抽签共用）。
func (uc *LotteryH5Usecase) maybeAutoDraw(ctx context.Context, session *LotterySession, now time.Time) (*LotterySession, error) {
	if session.EndAt == nil || now.Before(*session.EndAt) {
		return session, nil
	}
	pending := countUndrawnEntries(session.Entries)
	if pending == 0 {
		return session, nil
	}
	entries, err := uc.repo.AutoDraw(ctx, session.ID, now)
	if err != nil {
		if errors.Is(err, ErrLotteryNoSlot) {
			slog.Default().WarnContext(ctx, "抽签截止自动分配槽位不足",
				slog.String("event", "lottery.auto_drawn_short"),
				slog.String("session_id", session.ID.String()),
				slog.String("event_name", session.EventName),
				slog.Int("skipped", pending),
			)
			return session, nil
		}
		return nil, err
	}
	slog.Default().InfoContext(ctx, "抽签截止自动分配完成",
		slog.String("event", "lottery.auto_drawn"),
		slog.String("session_id", session.ID.String()),
		slog.String("event_name", session.EventName),
		slog.Int("drawn", pending),
		slog.Int("skipped", 0),
		slog.String("source", "h5_query"),
	)
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionLotteryAutoDraw, "lottery_session", session.ID.String(),
		audit.Change(nil, map[string]any{
			"session_id": session.ID.String(), "drawn_count": pending, "auto_drawn": true, "source": "h5_query",
		})))
	updated := *session
	updated.Entries = entries
	return &updated, nil
}

func (uc *LotteryH5Usecase) queryEntries(ctx context.Context, token, idCard, name string) ([]*LotteryEntry, error) {
	session, err := uc.resolveSession(ctx, token)
	if err != nil {
		return nil, err
	}
	if sessionDisabled(session) {
		return nil, ErrLotteryH5LinkDisabled
	}
	if strings.TrimSpace(idCard) == "" {
		return nil, invalidLotteryParam("证件号不能为空")
	}
	session, err = uc.maybeAutoDraw(ctx, session, uc.nowTime())
	if err != nil {
		return nil, err
	}
	return uc.findMatchedEntries(ctx, session, idCard, name)
}

// H5Lookup 按证件号（可选姓名二次核对）查询该选手全部记录；截止后顺带触发自动分配。
func (uc *LotteryH5Usecase) H5Lookup(ctx context.Context, token, idCard, name string) ([]*H5Entry, error) {
	matched, err := uc.queryEntries(ctx, token, idCard, name)
	if err != nil {
		return nil, err
	}
	return h5Entries(matched), nil
}

// H5Query 仅按证件号查询抽签结果；截止后顺带触发自动分配。
func (uc *LotteryH5Usecase) H5Query(ctx context.Context, token, idCard string) ([]*H5Entry, error) {
	matched, err := uc.queryEntries(ctx, token, idCard, "")
	if err != nil {
		return nil, err
	}
	return h5Entries(matched), nil
}

// H5Draw 执行 H5 抽签：
//   - 未到开始时间拒绝；到达截止时间先自动分配剩余槽位；
//   - 单条待抽记录直接抽取；多条待抽记录返回 choose_genre 让前端选择舞种；
//   - 已全部抽完返回 already_drawn（幂等，不重抽）；
//   - 成功手动抽签记录 drawn_by_user_id / drawn_by_identity_id 并写 lottery.drawn 事件日志。
func (uc *LotteryH5Usecase) H5Draw(
	ctx context.Context,
	token, name, idCard, genre string,
	auth *H5AuthPayload,
) (*H5DrawResult, error) {
	session, err := uc.resolveSession(ctx, token)
	if err != nil {
		return nil, err
	}
	if sessionDisabled(session) {
		return nil, ErrLotteryH5LinkDisabled
	}
	now := uc.nowTime()
	if session.StartAt != nil && now.Before(*session.StartAt) {
		return nil, lotteryH5NotStartedErr(*session.StartAt)
	}
	if wantName := normalizeH5Name(name); wantName == "" {
		return nil, invalidLotteryParam("姓名不能为空")
	}
	if strings.TrimSpace(idCard) == "" {
		return nil, invalidLotteryParam("证件号不能为空")
	}
	if session.EndAt != nil && !now.Before(*session.EndAt) {
		session, err = uc.maybeAutoDraw(ctx, session, now)
		if err != nil {
			return nil, err
		}
	}
	matched, err := uc.findMatchedEntries(ctx, session, idCard, name)
	if err != nil {
		return nil, err
	}
	allEntries := h5Entries(matched)
	pending := make([]*LotteryEntry, 0)
	for _, e := range matched {
		if e.SlotNo == nil {
			pending = append(pending, e)
		}
	}
	if len(pending) == 0 {
		return &H5DrawResult{Status: H5DrawStatusAlreadyDrawn, Entries: allEntries}, nil
	}

	genre = strings.ToLower(strings.TrimSpace(genre))
	var target *LotteryEntry
	if genre != "" {
		if genre != eventbiz.DanceTypeClassical && genre != eventbiz.DanceTypeFolk {
			return nil, invalidLotteryParam("舞种不合法：%s", genre)
		}
		for _, e := range matched {
			if e.Genre == genre {
				target = e
				break
			}
		}
		if target == nil {
			return nil, ErrLotteryH5NotMatched
		}
		if target.SlotNo != nil {
			return &H5DrawResult{Status: H5DrawStatusAlreadyDrawn, Entries: allEntries}, nil
		}
	} else if len(pending) > 1 {
		choices := make([]*H5Choice, 0, len(pending))
		seen := make(map[string]bool)
		for _, e := range pending {
			if seen[e.Genre] {
				continue
			}
			seen[e.Genre] = true
			choices = append(choices, &H5Choice{Key: e.Genre, Label: genreLabel(e.Genre)})
		}
		return &H5DrawResult{Status: H5DrawStatusChooseGenre, Entries: allEntries, Choices: choices}, nil
	} else {
		target = pending[0]
	}

	var drawnByUserID, drawnByIDentityID *uuid.UUID
	if auth != nil {
		if auth.UserID != uuid.Nil {
			v := auth.UserID
			drawnByUserID = &v
		}
		if auth.IdentityID != uuid.Nil {
			v := auth.IdentityID
			drawnByIDentityID = &v
		}
	}
	drawn, err := uc.repo.DrawEntry(ctx, session.ID, target.ID, nil, drawnByUserID, drawnByIDentityID, now)
	if err != nil {
		switch {
		case errors.Is(err, ErrLotteryEntryAlreadyDrawn):
			refreshed, ferr := uc.repo.FindSessionByID(ctx, session.ID)
			if ferr != nil {
				return nil, ferr
			}
			matched, ferr = uc.findMatchedEntries(ctx, refreshed, idCard, name)
			if ferr != nil {
				return nil, ferr
			}
			return &H5DrawResult{Status: H5DrawStatusAlreadyDrawn, Entries: h5Entries(matched)}, nil
		case errors.Is(err, ErrLotteryNoSlot), errors.Is(err, ErrLotteryGroupNotFound):
			return nil, ErrLotteryNoSlot
		default:
			return nil, err
		}
	}

	refreshed, err := uc.repo.FindSessionByID(ctx, session.ID)
	if err != nil {
		return nil, err
	}
	matched, err = uc.findMatchedEntries(ctx, refreshed, idCard, name)
	if err != nil {
		return nil, err
	}
	slot := ""
	if drawn.GroupLetter != nil && drawn.SlotNo != nil {
		slot = fmt.Sprintf("%s%d", *drawn.GroupLetter, *drawn.SlotNo)
	}
	slog.Default().InfoContext(ctx, "抽签完成",
		slog.String("event", "lottery.drawn"),
		slog.String("session_id", session.ID.String()),
		slog.String("genre", drawn.Genre),
		slog.String("age_group", drawn.AgeGroup),
		slog.String("slot", slot),
		slog.Bool("auto", false),
	)
	return &H5DrawResult{Status: H5DrawStatusDrawn, Entries: h5Entries(matched)}, nil
}
