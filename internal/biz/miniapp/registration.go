package miniapp

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	addonbiz "github.com/welcomemonth/uwum-elite/internal/biz/addon"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
)

// DefaultOrderExpireMinutes 是小程序报名订单待支付有效期（分钟）。
// 对应文档 scheduler.order_expire_minutes 默认 15 分钟；T27/T17 可从配置读取覆盖。
const DefaultOrderExpireMinutes = 15

// 报名订单固定快照文案。
const (
	registrationFeeName = "报名费"
	maxPlayerNameLength = 30
	maxRequestIDLength  = 128
	maxidCardLength     = 64
	maxAddOnCount       = 20
)

var (
	phonePattern   = regexp.MustCompile(`^1[3-9]\d{9}$`)
	idCardPattern  = regexp.MustCompile(`^\d{17}[\dX]$`)
	maxOrderNoTry  = 5
	idCardBirthPos = [2]int{6, 14}
)

// SubmitRegistrationInput 是小程序提交报名下单用例输入（纯业务字段，不依赖 proto）。
type SubmitRegistrationInput struct {
	UserID       uuid.UUID
	EventID      uuid.UUID
	GroupID      uuid.UUID
	DanceType    string
	PlayerName   string
	IDType       string
	IDCardNo     string
	Institution  *string
	ContactPhone string
	AddOnIDs     []uuid.UUID
	RequestID    string
}

// RegistrationCheckoutData 是单事务写入报名、订单与明细所需的业务数据。
// RegistrationFee.RefID 由 data 层在报名单落库后回填。
type RegistrationCheckoutData struct {
	Player          *playerbiz.Player
	Registration    *regbiz.Registration
	Order           *orderbiz.Order
	RegistrationFee *orderbiz.OrderItem
	AddOnItems      []*orderbiz.OrderItem
	Now             time.Time
}

// RegistrationCheckoutSnapshot 是事务结果快照（包含已落库的报名单、订单与选手）。
type RegistrationCheckoutSnapshot struct {
	Registration        *regbiz.Registration
	Order               *orderbiz.Order
	Player              *playerbiz.Player
	ConvertedWaitlistID *uuid.UUID
	// Created 为 false 表示命中 request_id 幂等返回已有数据。
	Created bool
}

// RegistrationCheckoutRepo 是小程序报名下单的事务仓储接口，由 data 层在 ent 事务内实现：
// 选手匹配/建档、重复校验、原子占名额、报名单、订单及明细与候补转换在同一事务完成。
type RegistrationCheckoutRepo interface {
	// FindByRequest 按用户与 request_id 查询已有下单结果；
	// 不存在返回 orderbiz.ErrOrderNotFound，订单已结束返回 ErrRegistrationRequestConflict。
	FindByRequest(ctx context.Context, userID uuid.UUID, requestID string) (*RegistrationCheckoutSnapshot, error)
	// CreateCheckout 在单个事务内完成报名下单全部写操作，任一步失败整体回滚。
	CreateCheckout(ctx context.Context, data *RegistrationCheckoutData) (*RegistrationCheckoutSnapshot, error)
}

// RegistrationCheckoutResult 是提交报名成功后的业务结果，供 service 转换为 DTO。
type RegistrationCheckoutResult struct {
	Registration        *regbiz.Registration
	Order               *orderbiz.Order
	Player              *playerbiz.Player
	ExpireAt            *time.Time
	MaterialDeadline    *time.Time
	ConvertedWaitlistID *uuid.UUID
	Reused              bool
	Created             bool
}

// RegistrationUsecase 负责小程序报名下单事务用例。
type RegistrationUsecase struct {
	events   eventbiz.EventRepo
	groups   eventbiz.EventGroupRepo
	players  *playerbiz.PlayerUsecase
	addons   addonbiz.AddOnServiceRepo
	users    userbiz.UserRepo
	checkout RegistrationCheckoutRepo
	logger   *slog.Logger
	now      func() time.Time
}

// NewRegistrationUsecase 创建小程序报名下单用例。
func NewRegistrationUsecase(
	events eventbiz.EventRepo,
	groups eventbiz.EventGroupRepo,
	players *playerbiz.PlayerUsecase,
	addons addonbiz.AddOnServiceRepo,
	users userbiz.UserRepo,
	checkout RegistrationCheckoutRepo,
	logger *slog.Logger,
) *RegistrationUsecase {
	if logger == nil {
		logger = slog.Default()
	}
	return &RegistrationUsecase{
		events: events, groups: groups, players: players, addons: addons,
		users: users, checkout: checkout, logger: logger, now: time.Now,
	}
}

// Submit 校验请求并在单个事务内创建报名单、订单与明细。
// 金额、状态、有效期均由服务端计算；同用户同 request_id 幂等返回已有待支付结果。
func (uc *RegistrationUsecase) Submit(ctx context.Context, in *SubmitRegistrationInput) (*RegistrationCheckoutResult, error) {
	if in == nil {
		return nil, invalidRegistrationParam("报名信息不能为空")
	}
	if in.UserID == uuid.Nil {
		return nil, invalidRegistrationParam("user_id 不能为空")
	}
	if in.EventID == uuid.Nil || in.GroupID == uuid.Nil {
		return nil, invalidRegistrationParam("event_id、group_id 不能为空")
	}
	requestID := strings.TrimSpace(in.RequestID)
	if requestID == "" {
		return nil, invalidRegistrationParam("request_id 不能为空")
	}
	if utf8.RuneCountInString(requestID) > maxRequestIDLength {
		return nil, invalidRegistrationParam("request_id 不能超过 %d 个字符", maxRequestIDLength)
	}

	name := strings.TrimSpace(in.PlayerName)
	if name == "" {
		return nil, invalidRegistrationParam("选手姓名不能为空")
	}
	if utf8.RuneCountInString(name) > maxPlayerNameLength {
		return nil, invalidRegistrationParam("选手姓名不能超过 %d 个字符", maxPlayerNameLength)
	}

	idType := strings.TrimSpace(in.IDType)
	if idType == "" {
		idType = playerbiz.IDTypeIDCard
	}
	switch idType {
	case playerbiz.IDTypeIDCard, playerbiz.IDTypePassport, playerbiz.IDTypeHKMacau, playerbiz.IDTypeOther:
	default:
		return nil, invalidRegistrationParam("证件类型必须是 id_card、passport、hk_macau、other 之一")
	}
	idCardNo := strings.TrimSpace(in.IDCardNo)
	if idCardNo == "" {
		return nil, invalidRegistrationParam("证件号不能为空")
	}
	if utf8.RuneCountInString(idCardNo) > maxidCardLength {
		return nil, invalidRegistrationParam("证件号过长")
	}
	normalizedIDCard := playerbiz.NormalizeIDCardText(idCardNo)
	var birthDate *time.Time
	if idType == playerbiz.IDTypeIDCard {
		if !idCardPattern.MatchString(normalizedIDCard) {
			return nil, invalidRegistrationParam("身份证号格式不合法")
		}
		parsed, err := time.Parse("20060102", normalizedIDCard[idCardBirthPos[0]:idCardBirthPos[1]])
		if err != nil {
			return nil, invalidRegistrationParam("身份证号出生日期不合法")
		}
		// 校验与出生日期一致（拦截 2 月 30 日等被 time.Parse 自动进位的情况）
		if parsed.Format("20060102") != normalizedIDCard[idCardBirthPos[0]:idCardBirthPos[1]] {
			return nil, invalidRegistrationParam("身份证号出生日期不合法")
		}
		utc := parsed.UTC()
		birthDate = &utc
	}

	danceType := strings.TrimSpace(in.DanceType)
	if danceType == "" {
		return nil, invalidRegistrationParam("dance_type 不能为空")
	}
	if in.Institution != nil {
		v := strings.TrimSpace(*in.Institution)
		if utf8.RuneCountInString(v) > 100 {
			return nil, invalidRegistrationParam("机构名称不能超过 100 个字符")
		}
	}

	now := uc.now().UTC()

	// 用户状态校验（被禁止用户不可报名）
	user, err := uc.users.FindByID(ctx, in.UserID)
	if err != nil {
		return nil, err
	}
	if user.Status == userbiz.StatusBlocked {
		return nil, userbiz.ErrUserBlocked
	}

	// 幂等快速路径：同用户同 request_id 命中已有结果（先于赛事/组别/名额校验，
	// 避免组别关闭或满员后重试无法取回首次结果）。订单已结束由仓储返回冲突。
	existing, err := uc.checkout.FindByRequest(ctx, in.UserID, requestID)
	if err == nil {
		if existing == nil || existing.Order == nil || existing.Registration == nil || existing.Player == nil {
			return nil, errors.InternalServer(miniappv1.ErrorReason_ERROR_REASON_UNSPECIFIED.String(), "幂等记录数据异常")
		}
		result := checkoutResultFromSnapshot(existing)
		result.Reused = true
		// 尽力补齐赛事资料截止时间；赛事不可查时不影响幂等返回
		if event, ferr := uc.events.FindByID(ctx, existing.Registration.EventID); ferr == nil && event != nil {
			result.MaterialDeadline = cloneTimePtr(event.Timeline.MaterialCheckAt)
		}
		return result, nil
	}
	if !errors.Is(err, orderbiz.ErrOrderNotFound) {
		return nil, err
	}

	// 赛事状态与报名期校验
	event, err := uc.events.FindByID(ctx, in.EventID)
	if err != nil {
		return nil, err
	}
	if event.Status != eventbiz.EventStatusRegistering {
		return nil, errors.BadRequest(
			eventv1.ErrorReason_INVALID_EVENT_STATUS.String(),
			"赛事当前状态不允许报名："+string(event.Status),
		)
	}
	if event.Timeline.RegStartAt != nil && now.Before(*event.Timeline.RegStartAt) {
		return nil, errors.BadRequest(eventv1.ErrorReason_INVALID_EVENT_STATUS.String(), "赛事报名尚未开始")
	}
	if event.Timeline.RegEndAt != nil && now.After(*event.Timeline.RegEndAt) {
		return nil, errors.BadRequest(eventv1.ErrorReason_INVALID_EVENT_STATUS.String(), "赛事报名已截止")
	}

	// 组别归属/舞种/启用状态/出生年份级别校验
	group, err := uc.groups.FindEventGroupByID(ctx, in.GroupID)
	if err != nil {
		return nil, err
	}
	if group.EventID != in.EventID {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	if danceType != group.DanceType {
		return nil, invalidRegistrationParam("舞种与所选组别不匹配")
	}
	if !group.Enabled {
		return nil, eventbiz.ErrEventGroupDisabled
	}
	if birthDate != nil {
		year := birthDate.Year()
		if (group.BirthYearFrom > 0 && year < group.BirthYearFrom) ||
			(group.BirthYearTo > 0 && year > group.BirthYearTo) {
			return nil, ErrGroupLevelMismatch
		}
	}

	// 联系电话：显式传参优先，否则回退用户绑定手机号
	phone := strings.TrimSpace(in.ContactPhone)
	if phone == "" && user.Phone != nil {
		phone = strings.TrimSpace(*user.Phone)
	}
	if phone == "" {
		return nil, invalidRegistrationParam("联系电话不能为空")
	}
	if !phonePattern.MatchString(phone) {
		return nil, invalidRegistrationParam("联系电话格式不合法")
	}

	// 增值服务：校验存在且启用，按目录单价快照（禁止客户端传价）
	if len(in.AddOnIDs) > maxAddOnCount {
		return nil, invalidRegistrationParam("增值服务选择数量不能超过 %d 项", maxAddOnCount)
	}
	seenAddons := make(map[uuid.UUID]bool, len(in.AddOnIDs))
	addOnItems := make([]*orderbiz.OrderItem, 0, len(in.AddOnIDs))
	total := event.Fee
	for _, addonID := range in.AddOnIDs {
		if addonID == uuid.Nil {
			return nil, invalidRegistrationParam("增值服务 ID 不合法")
		}
		if seenAddons[addonID] {
			continue
		}
		seenAddons[addonID] = true
		addon, err := uc.addons.FindByID(ctx, addonID)
		if err != nil {
			if errors.Is(err, addonbiz.ErrAddOnServiceNotFound) {
				return nil, invalidRegistrationParam("增值服务不存在：%s", addonID.String())
			}
			return nil, err
		}
		if !addon.Enabled {
			return nil, invalidRegistrationParam("增值服务已停用：%s", addon.Name)
		}
		refID := addon.ID
		addOnItems = append(addOnItems, &orderbiz.OrderItem{
			ItemType:     orderbiz.ItemTypeAddOn,
			RefID:        &refID,
			NameSnapshot: addon.Name,
			UnitPrice:    addon.Price,
			Quantity:     1,
			Amount:       addon.Price,
		})
		total += addon.Price
	}

	// 证件号 HMAC 摘要由 PlayerUsecase 统一计算（与选手模块同一密钥与归一化规则）
	hash := uc.players.HashIDCard(idType, idCardNo)
	playerCandidate := &playerbiz.Player{
		Name:       name,
		IDType:     idType,
		IDCardHash: &hash,
		BirthDate:  birthDate,
	}

	expireAt := now.Add(DefaultOrderExpireMinutes * time.Minute)
	phoneCopy := phone
	userID := in.UserID
	requestIDCopy := requestID
	reg := &regbiz.Registration{
		EventID:      in.EventID,
		GroupID:      in.GroupID,
		UserID:       &userID,
		Level:        group.Level,
		DanceType:    group.DanceType,
		ContactPhone: &phoneCopy,
		Status:       regbiz.StatusPendingPayment,
		Source:       regbiz.SourceMiniapp,
		SubmittedAt:  now,
	}
	feeItem := &orderbiz.OrderItem{
		ItemType:     orderbiz.ItemTypeRegistrationFee,
		NameSnapshot: registrationFeeName,
		UnitPrice:    event.Fee,
		Quantity:     1,
		Amount:       event.Fee,
	}

	var snap *RegistrationCheckoutSnapshot
	for i := 0; i < maxOrderNoTry; i++ {
		orderNo, err := orderbiz.GenerateOrderNo()
		if err != nil {
			return nil, err
		}
		order := &orderbiz.Order{
			OrderNo:   orderNo,
			UserID:    &userID,
			Source:    orderbiz.SourceMiniapp,
			Status:    orderbiz.StatusPendingPayment,
			Amount:    total,
			RequestID: &requestIDCopy,
			ExpireAt:  &expireAt,
		}
		snap, err = uc.checkout.CreateCheckout(ctx, &RegistrationCheckoutData{
			Player:          playerCandidate,
			Registration:    reg,
			Order:           order,
			RegistrationFee: feeItem,
			AddOnItems:      addOnItems,
			Now:             now,
		})
		if err == nil {
			break
		}
		if errors.Is(err, orderbiz.ErrOrderNoConflict) {
			continue
		}
		return nil, err
	}
	if snap == nil {
		return nil, orderbiz.ErrOrderNoConflict
	}

	result := checkoutResultFromSnapshot(snap)
	result.MaterialDeadline = cloneTimePtr(event.Timeline.MaterialCheckAt)
	if result.ExpireAt == nil {
		expire := expireAt
		result.ExpireAt = &expire
	}

	// 事务提交后输出结构化业务事件日志（脱敏：不含证件号、手机号明文）
	if !result.Reused {
		attrs := []any{
			slog.String("event", "registration.created"),
			slog.String("event_id", result.Registration.EventID.String()),
			slog.String("registration_id", result.Registration.ID.String()),
			slog.String("order_id", result.Order.ID.String()),
			slog.String("order_no", result.Order.OrderNo),
			slog.String("group_id", result.Registration.GroupID.String()),
			slog.String("level", result.Registration.Level),
			slog.String("dance_type", result.Registration.DanceType),
			slog.Int64("amount", result.Order.Amount),
			slog.String("user_id", in.UserID.String()),
		}
		if result.Player != nil {
			attrs = append(attrs, slog.String("player_id", result.Player.ID.String()))
		}
		if result.ConvertedWaitlistID != nil {
			attrs = append(attrs, slog.String("waitlist_id", result.ConvertedWaitlistID.String()))
		}
		if result.ExpireAt != nil {
			attrs = append(attrs, slog.String("expire_at", result.ExpireAt.Format(time.RFC3339)))
		}
		uc.logger.InfoContext(ctx, "小程序报名下单成功", attrs...)
	}
	return result, nil
}

// checkoutResultFromSnapshot 将仓储快照转换为用例结果。
func checkoutResultFromSnapshot(snap *RegistrationCheckoutSnapshot) *RegistrationCheckoutResult {
	res := &RegistrationCheckoutResult{
		Registration:        snap.Registration,
		Order:               snap.Order,
		Player:              snap.Player,
		ConvertedWaitlistID: snap.ConvertedWaitlistID,
		Reused:              !snap.Created,
		Created:             snap.Created,
	}
	if snap.Order != nil && snap.Order.ExpireAt != nil {
		res.ExpireAt = cloneTimePtr(snap.Order.ExpireAt)
	}
	return res
}

// cloneTimePtr 复制可空时间指针，避免调用方修改共享值。
func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}
