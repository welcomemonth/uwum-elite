package miniapp

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
)

var waitlistPhonePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)

const (
	maxWaitlistNameLen = 30
	maxWaitlistReqID   = 128
)

// WaitlistCreateInput 是小程序候补仓储创建输入。
type WaitlistCreateInput struct {
	Waitlist *waitbiz.Waitlist
}

// WaitlistRepo 是小程序候补的持久化接口，由 data 层实现。
type WaitlistRepo interface {
	FindByID(context.Context, uuid.UUID) (*waitbiz.Waitlist, error)
	FindByUserAndRequest(context.Context, uuid.UUID, string) (*waitbiz.Waitlist, error)
	FindActiveByUnit(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*waitbiz.Waitlist, error)
	ListByUser(context.Context, uuid.UUID, int, int) ([]*waitbiz.Waitlist, int64, error)
	CreateWaitlist(context.Context, *WaitlistCreateInput) (*waitbiz.Waitlist, error)
	UpdateWaitlist(context.Context, *waitbiz.Waitlist) (*waitbiz.Waitlist, error)
}

// SubmitWaitlistInput 是小程序提交候补用例输入。
type SubmitWaitlistInput struct {
	UserID      uuid.UUID
	EventID     uuid.UUID
	GroupID     uuid.UUID
	Name        string
	Institution *string
	Phone       string
	IDCardNo    string
	RequestID   string
}

// SubmitWaitlistResult 是小程序提交候补结果。
type SubmitWaitlistResult struct {
	Waitlist  *waitbiz.Waitlist
	EventName string
	Level     string
	Reused    bool
}

// WaitlistItem 是候补列表条目（附赛事/组别展示信息）。
type WaitlistItem struct {
	Waitlist  *waitbiz.Waitlist
	EventName string
	Level     string
}

// WaitlistListResult 是"我的候补"分页结果。
type WaitlistListResult struct {
	List     []*WaitlistItem
	Total    int64
	Page     int
	PageSize int
}

// WaitlistUsecase 负责小程序候补提交、查询与取消。
type WaitlistUsecase struct {
	repo    WaitlistRepo
	events  eventbiz.EventRepo
	groups  eventbiz.EventGroupRepo
	players *playerbiz.PlayerUsecase
	users   userbiz.UserRepo
	now     func() time.Time
}

// NewWaitlistUsecase 创建小程序候补用例。
func NewWaitlistUsecase(
	repo WaitlistRepo,
	events eventbiz.EventRepo,
	groups eventbiz.EventGroupRepo,
	players *playerbiz.PlayerUsecase,
	users userbiz.UserRepo,
) *WaitlistUsecase {
	return &WaitlistUsecase{
		repo: repo, events: events, groups: groups,
		players: players, users: users, now: time.Now,
	}
}

// Submit 提交候补：校验赛事/组别/满员/手机号/证件号，匹配或建档选手并幂等入队。
func (uc *WaitlistUsecase) Submit(ctx context.Context, in *SubmitWaitlistInput) (*SubmitWaitlistResult, error) {
	if in == nil {
		return nil, invalidWaitlistParam("候补信息不能为空")
	}
	if in.UserID == uuid.Nil || in.EventID == uuid.Nil || in.GroupID == uuid.Nil {
		return nil, invalidWaitlistParam("user_id、event_id、group_id 不能为空")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, invalidWaitlistParam("选手姓名不能为空")
	}
	if utf8.RuneCountInString(name) > maxWaitlistNameLen {
		return nil, invalidWaitlistParam("选手姓名不能超过 %d 个字符", maxWaitlistNameLen)
	}
	requestID := strings.TrimSpace(in.RequestID)
	if utf8.RuneCountInString(requestID) > maxWaitlistReqID {
		return nil, invalidWaitlistParam("request_id 不能超过 %d 个字符", maxWaitlistReqID)
	}

	// 手机号：显式传参优先，否则回退用户绑定手机号
	phone := strings.TrimSpace(in.Phone)
	if phone == "" {
		user, err := uc.users.FindByID(ctx, in.UserID)
		if err != nil {
			return nil, err
		}
		if user != nil && user.Phone != nil {
			phone = strings.TrimSpace(*user.Phone)
		}
	}
	if phone == "" {
		return nil, invalidWaitlistParam("手机号不能为空")
	}
	if !waitlistPhonePattern.MatchString(phone) {
		return nil, invalidWaitlistParam("手机号格式不合法")
	}

	event, err := uc.events.FindByID(ctx, in.EventID)
	if err != nil {
		return nil, err
	}
	if event.Status != eventbiz.EventStatusRegistering {
		return nil, errors.BadRequest(
			eventv1.ErrorReason_INVALID_EVENT_STATUS.String(),
			"赛事当前状态不允许候补："+string(event.Status),
		)
	}
	group, err := uc.groups.FindEventGroupByID(ctx, in.GroupID)
	if err != nil {
		return nil, err
	}
	if group.EventID != in.EventID {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	if !group.Enabled {
		return nil, eventbiz.ErrEventGroupDisabled
	}
	if group.Taken < group.Quota {
		return nil, ErrWaitlistGroupNotFull
	}

	// request_id 幂等：同用户同 request_id 返回已有候补
	if requestID != "" {
		existing, err := uc.repo.FindByUserAndRequest(ctx, in.UserID, requestID)
		if err == nil && existing != nil {
			return &SubmitWaitlistResult{
				Waitlist: existing, EventName: event.Name, Level: group.Level, Reused: true,
			}, nil
		}
		if err != nil && !errors.Is(err, waitbiz.ErrWaitlistNotFound) {
			return nil, err
		}
	}

	// 证件号：标准化校验、解析出生年份、匹配或建档选手
	var playerID *uuid.UUID
	idCardNo := strings.TrimSpace(in.IDCardNo)
	if idCardNo != "" {
		normalized := playerbiz.NormalizeIDCardText(idCardNo)
		if !idCardPattern.MatchString(normalized) {
			return nil, invalidWaitlistParam("身份证号格式不合法")
		}
		parsed, err := time.Parse("20060102", normalized[idCardBirthPos[0]:idCardBirthPos[1]])
		if err != nil || parsed.Format("20060102") != normalized[idCardBirthPos[0]:idCardBirthPos[1]] {
			return nil, invalidWaitlistParam("身份证号出生日期不合法")
		}
		year := parsed.Year()
		if (group.BirthYearFrom > 0 && year < group.BirthYearFrom) ||
			(group.BirthYearTo > 0 && year > group.BirthYearTo) {
			return nil, ErrGroupLevelMismatch
		}
		player, err := uc.players.FindPlayerByIdCard(ctx, normalized, playerbiz.IDTypeIDCard)
		if err != nil {
			if !errors.Is(err, playerbiz.ErrPlayerNotFound) {
				return nil, err
			}
			created, createErr := uc.players.CreatePlayer(ctx, &playerbiz.Player{
				Name: name, IDType: playerbiz.IDTypeIDCard,
			}, normalized)
			if createErr != nil {
				if errors.Is(createErr, playerbiz.ErrPlayerIDCardExists) {
					player, err = uc.players.FindPlayerByIdCard(ctx, normalized, playerbiz.IDTypeIDCard)
					if err != nil {
						return nil, err
					}
				} else {
					return nil, createErr
				}
			} else {
				player = created
			}
		}
		id := player.ID
		playerID = &id
		if _, err := uc.repo.FindActiveByUnit(ctx, in.EventID, in.GroupID, *playerID); err == nil {
			return nil, waitbiz.ErrWaitlistAlreadyExists
		} else if !errors.Is(err, waitbiz.ErrWaitlistNotFound) {
			return nil, err
		}
	}

	var reqPtr *string
	if requestID != "" {
		v := requestID
		reqPtr = &v
	}
	var institution *string
	if in.Institution != nil {
		if v := strings.TrimSpace(*in.Institution); v != "" {
			institution = &v
		}
	}
	userID := in.UserID
	created, err := uc.repo.CreateWaitlist(ctx, &WaitlistCreateInput{
		Waitlist: &waitbiz.Waitlist{
			EventID:     in.EventID,
			GroupID:     in.GroupID,
			UserID:      &userID,
			PlayerID:    playerID,
			DanceType:   group.DanceType,
			Name:        name,
			Institution: institution,
			Phone:       phone,
			Status:      waitbiz.StatusWaiting,
			RequestID:   reqPtr,
		},
	})
	if err != nil {
		return nil, err
	}
	return &SubmitWaitlistResult{Waitlist: created, EventName: event.Name, Level: group.Level}, nil
}

// ListMine 分页查询当前用户的候补记录（仅本人）。
func (uc *WaitlistUsecase) ListMine(ctx context.Context, userID uuid.UUID, page, pageSize int) (*WaitlistListResult, error) {
	if page <= 0 || pageSize <= 0 || pageSize > 100 {
		return nil, ErrInvalidMiniappListParam
	}
	offset := (page - 1) * pageSize
	rows, total, err := uc.repo.ListByUser(ctx, userID, offset, pageSize)
	if err != nil {
		return nil, err
	}
	res := &WaitlistListResult{
		List: make([]*WaitlistItem, 0, len(rows)), Total: total, Page: page, PageSize: pageSize,
	}
	eventNames := make(map[uuid.UUID]string)
	groupLevels := make(map[uuid.UUID]string)
	for _, w := range rows {
		if w == nil || w.UserID == nil || *w.UserID != userID {
			continue
		}
		item := &WaitlistItem{Waitlist: w}
		if name, ok := eventNames[w.EventID]; ok {
			item.EventName = name
		} else if ev, err := uc.events.FindByID(ctx, w.EventID); err == nil && ev != nil {
			eventNames[w.EventID] = ev.Name
			item.EventName = ev.Name
		}
		if level, ok := groupLevels[w.GroupID]; ok {
			item.Level = level
		} else if g, err := uc.groups.FindEventGroupByID(ctx, w.GroupID); err == nil && g != nil {
			groupLevels[w.GroupID] = g.Level
			item.Level = g.Level
		}
		res.List = append(res.List, item)
	}
	return res, nil
}

// Cancel 取消本人候补：仅 waiting 可取消为 given_up；notified/converted 不可取消。
func (uc *WaitlistUsecase) Cancel(ctx context.Context, userID, waitlistID uuid.UUID) (*waitbiz.Waitlist, error) {
	if waitlistID == uuid.Nil {
		return nil, waitbiz.ErrWaitlistNotFound
	}
	w, err := uc.repo.FindByID(ctx, waitlistID)
	if err != nil {
		return nil, err
	}
	if w.UserID == nil || *w.UserID != userID {
		return nil, waitbiz.ErrWaitlistNotFound
	}
	switch w.Status {
	case waitbiz.StatusWaiting:
		now := uc.now().UTC()
		w.Status = waitbiz.StatusGivenUp
		w.HandledAt = &now
		return uc.repo.UpdateWaitlist(ctx, w)
	case waitbiz.StatusNotified, waitbiz.StatusConverted:
		return nil, ErrWaitlistCannotCancel
	default:
		return nil, waitbiz.ErrInvalidWaitlistStatus
	}
}
