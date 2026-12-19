package miniapp

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	eventv1 "github.com/welcomemonth/uwum-elite/api/event/v1"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	addonbiz "github.com/welcomemonth/uwum-elite/internal/biz/addon"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
)

// ---- 小程序报名下单测试替身 ----

// fakeRegistrationPlayerRepo 仅供 PlayerUsecase 构造使用（测算 HMAC 哈希）。
type fakeRegistrationPlayerRepo struct{}

func (r *fakeRegistrationPlayerRepo) FindByID(context.Context, uuid.UUID) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakeRegistrationPlayerRepo) FindByPlayerNo(context.Context, string) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakeRegistrationPlayerRepo) FindByIDCardHash(context.Context, string) (*playerbiz.Player, error) {
	return nil, playerbiz.ErrPlayerNotFound
}
func (r *fakeRegistrationPlayerRepo) ListPlayers(context.Context, ...biz.ListOption) ([]*playerbiz.Player, error) {
	return nil, nil
}
func (r *fakeRegistrationPlayerRepo) CreatePlayer(_ context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	return p, nil
}
func (r *fakeRegistrationPlayerRepo) UpdatePlayer(_ context.Context, p *playerbiz.Player) (*playerbiz.Player, error) {
	return p, nil
}

type fakeAddonRepo struct {
	items map[uuid.UUID]*addonbiz.AddOnService
}

func (r *fakeAddonRepo) FindByID(_ context.Context, id uuid.UUID) (*addonbiz.AddOnService, error) {
	item, ok := r.items[id]
	if !ok {
		return nil, addonbiz.ErrAddOnServiceNotFound
	}
	cp := *item
	return &cp, nil
}
func (r *fakeAddonRepo) ListAddOnServices(context.Context, ...biz.ListOption) ([]*addonbiz.AddOnService, error) {
	return nil, nil
}
func (r *fakeAddonRepo) CreateAddOnService(context.Context, *addonbiz.AddOnService) (*addonbiz.AddOnService, error) {
	return nil, nil
}
func (r *fakeAddonRepo) UpdateAddOnService(context.Context, *addonbiz.AddOnService) (*addonbiz.AddOnService, error) {
	return nil, nil
}
func (r *fakeAddonRepo) DeleteAddOnService(context.Context, uuid.UUID) error { return nil }

type fakeRegUserRepo struct {
	items map[uuid.UUID]*userbiz.User
}

func (r *fakeRegUserRepo) FindByID(_ context.Context, id uuid.UUID) (*userbiz.User, error) {
	u, ok := r.items[id]
	if !ok {
		return nil, userbiz.ErrUserNotFound
	}
	cp := *u
	return &cp, nil
}
func (r *fakeRegUserRepo) ListUsers(context.Context, *userbiz.ListUsersQuery) ([]*userbiz.User, error) {
	return nil, nil
}
func (r *fakeRegUserRepo) ListIdentities(context.Context, uuid.UUID) ([]*userbiz.WechatIdentity, error) {
	return nil, nil
}
func (r *fakeRegUserRepo) UpdateStatus(context.Context, uuid.UUID, string) (*userbiz.User, error) {
	return nil, nil
}
func (r *fakeRegUserRepo) UpdatePhone(context.Context, uuid.UUID, *string) (*userbiz.User, error) {
	return nil, nil
}
func (r *fakeRegUserRepo) ResolveWechatIdentity(context.Context, *userbiz.WechatIdentityInput, time.Time) (*userbiz.ResolveResult, error) {
	return nil, nil
}

// fakeCheckoutRepo 在内存中模拟单事务：匹配/建档选手、原子占名额、落库报名单/订单/明细与候补转换，
// 并支持注入失败以验证回滚后无部分写入。
type fakeCheckoutRepo struct {
	groups          map[uuid.UUID]*eventbiz.EventGroup
	playersByHash   map[string]*playerbiz.Player
	registrations   map[uuid.UUID]*regbiz.Registration
	orders          map[uuid.UUID]*orderbiz.Order
	ordersByRequest map[string]*orderbiz.Order
	waitlists       []*waitbiz.Waitlist
	createCalls     int
	playerCreates   int
	lastData        *RegistrationCheckoutData
	// failAfterReserve 非空时在占名额/建档后返回该错误并回滚全部内存状态。
	failAfterReserve error
	playerSeq        int
}

func newFakeCheckoutRepo(groups []*eventbiz.EventGroup) *fakeCheckoutRepo {
	r := &fakeCheckoutRepo{
		groups:          make(map[uuid.UUID]*eventbiz.EventGroup),
		playersByHash:   make(map[string]*playerbiz.Player),
		registrations:   make(map[uuid.UUID]*regbiz.Registration),
		orders:          make(map[uuid.UUID]*orderbiz.Order),
		ordersByRequest: make(map[string]*orderbiz.Order),
	}
	for _, g := range groups {
		r.groups[g.ID] = g
	}
	return r
}

func requestKey(userID uuid.UUID, requestID string) string {
	return userID.String() + "|" + requestID
}

func (r *fakeCheckoutRepo) snapshotLocked(order *orderbiz.Order) (*RegistrationCheckoutSnapshot, error) {
	cpOrder := *order
	cpOrder.Items = append([]*orderbiz.OrderItem(nil), order.Items...)
	snap := &RegistrationCheckoutSnapshot{Order: &cpOrder, Created: false}
	for _, it := range cpOrder.Items {
		if it.ItemType == orderbiz.ItemTypeRegistrationFee && it.RefID != nil {
			if reg, ok := r.registrations[*it.RefID]; ok {
				cpReg := *reg
				snap.Registration = &cpReg
			}
		}
	}
	if snap.Registration != nil {
		for _, p := range r.playersByHash {
			if p.ID == snap.Registration.PlayerID {
				cp := *p
				snap.Player = &cp
				break
			}
		}
	}
	return snap, nil
}

func (r *fakeCheckoutRepo) FindByRequest(_ context.Context, userID uuid.UUID, requestID string) (*RegistrationCheckoutSnapshot, error) {
	order, ok := r.ordersByRequest[requestKey(userID, requestID)]
	if !ok {
		return nil, orderbiz.ErrOrderNotFound
	}
	if order.Status != orderbiz.StatusPendingPayment {
		return nil, ErrRegistrationRequestConflict
	}
	return r.snapshotLocked(order)
}

func (r *fakeCheckoutRepo) CreateCheckout(_ context.Context, data *RegistrationCheckoutData) (*RegistrationCheckoutSnapshot, error) {
	r.createCalls++
	r.lastData = data
	if data.Order.UserID != nil && data.Order.RequestID != nil {
		if existing, ok := r.ordersByRequest[requestKey(*data.Order.UserID, *data.Order.RequestID)]; ok {
			if existing.Status != orderbiz.StatusPendingPayment {
				return nil, ErrRegistrationRequestConflict
			}
			return r.snapshotLocked(existing)
		}
	}
	group, ok := r.groups[data.Registration.GroupID]
	if !ok {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	if group.EventID != data.Registration.EventID {
		return nil, eventbiz.ErrEventGroupNotFound
	}
	if !group.Enabled {
		return nil, eventbiz.ErrEventGroupDisabled
	}
	if group.Taken >= group.Quota {
		return nil, eventbiz.ErrEventGroupFull
	}

	// 选手匹配/建档（同事务，失败时回滚）
	hash := ""
	if data.Player.IDCardHash != nil {
		hash = *data.Player.IDCardHash
	}
	player, existed := r.playersByHash[hash]
	createdPlayer := false
	if !existed {
		r.playerSeq++
		cp := *data.Player
		cp.ID = uuid.New()
		cp.PlayerNo = "P" + uuid.NewString()[:7]
		r.playersByHash[hash] = &cp
		player = &cp
		createdPlayer = true
		r.playerCreates++
	}

	// 重复报名校验
	for _, reg := range r.registrations {
		if reg.Status != regbiz.StatusPendingPayment && reg.Status != regbiz.StatusActive {
			continue
		}
		if reg.EventID != data.Registration.EventID || reg.PlayerID != player.ID {
			continue
		}
		if reg.GroupID == data.Registration.GroupID {
			if createdPlayer {
				delete(r.playersByHash, hash)
				r.playerCreates--
			}
			return nil, regbiz.ErrRegistrationGroupConflict
		}
		if reg.Level == data.Registration.Level {
			if createdPlayer {
				delete(r.playersByHash, hash)
				r.playerCreates--
			}
			return nil, regbiz.ErrRegistrationLevelConflict
		}
	}

	// 原子占名额
	group.Taken++
	if r.failAfterReserve != nil {
		group.Taken--
		if createdPlayer {
			delete(r.playersByHash, hash)
			r.playerCreates--
		}
		return nil, r.failAfterReserve
	}

	reg := *data.Registration
	reg.ID = uuid.New()
	reg.PlayerID = player.ID
	reg.Status = regbiz.StatusPendingPayment
	reg.SubmittedAt = data.Now
	r.registrations[reg.ID] = &reg

	order := *data.Order
	order.ID = uuid.New()
	order.Status = orderbiz.StatusPendingPayment
	items := make([]*orderbiz.OrderItem, 0, 1+len(data.AddOnItems))
	fee := *data.RegistrationFee
	fee.ID = uuid.New()
	fee.OrderID = order.ID
	fee.RefID = &reg.ID
	items = append(items, &fee)
	for _, it := range data.AddOnItems {
		cp := *it
		cp.ID = uuid.New()
		cp.OrderID = order.ID
		items = append(items, &cp)
	}
	order.Items = items
	r.orders[order.ID] = &order
	if order.UserID != nil && order.RequestID != nil {
		r.ordersByRequest[requestKey(*order.UserID, *order.RequestID)] = &order
	}

	// 候补转报名：同赛事同组别、同选手或同用户的无选手候补，最早排队者转换
	snap := &RegistrationCheckoutSnapshot{
		Registration: &reg, Order: &order, Player: player, Created: true,
	}
	for _, w := range r.waitlists {
		if w.EventID != reg.EventID || w.GroupID != reg.GroupID {
			continue
		}
		if w.Status != waitbiz.StatusWaiting && w.Status != waitbiz.StatusNotified {
			continue
		}
		matched := w.PlayerID != nil && *w.PlayerID == player.ID
		if !matched && w.PlayerID == nil && w.UserID != nil && reg.UserID != nil && *w.UserID == *reg.UserID {
			matched = true
		}
		if !matched {
			continue
		}
		w.Status = waitbiz.StatusConverted
		id := reg.ID
		w.ConvertedRegistrationID = &id
		handled := data.Now
		w.HandledAt = &handled
		snap.ConvertedWaitlistID = &w.ID
		break
	}
	return snap, nil
}

func strPtrReg(s string) *string { return &s }

type registrationFixture struct {
	uc         *RegistrationUsecase
	eventID    uuid.UUID
	groupID    uuid.UUID
	folkID     uuid.UUID
	eventRepo  *fakeEventRepo
	groupRepo  *fakeGroupRepo
	addonRepo  *fakeAddonRepo
	userRepo   *fakeRegUserRepo
	checkout   *fakeCheckoutRepo
	playerRepo *fakeRegistrationPlayerRepo
	userID     uuid.UUID
	photoID    uuid.UUID
	makeupID   uuid.UUID
	logBuf     *bytes.Buffer
	now        time.Time
}

func newRegistrationFixture(t *testing.T) *registrationFixture {
	t.Helper()
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	eventID := uuid.New()
	groupID := uuid.New()
	folkID := uuid.New()
	regStart := now.Add(-time.Hour)
	regEnd := now.Add(48 * time.Hour)
	materialCheck := now.Add(96 * time.Hour)
	event := &eventbiz.Event{
		ID: eventID, SeasonID: uuid.New(), Name: "2027 上海甲级赛", Level: eventbiz.EventLevelGradeA,
		Fee: 98000, Status: eventbiz.EventStatusRegistering,
		Timeline: eventbiz.EventTimeline{RegStartAt: &regStart, RegEndAt: &regEnd, MaterialCheckAt: &materialCheck},
	}
	classical := &eventbiz.EventGroup{
		ID: groupID, EventID: eventID, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical,
		BirthYearFrom: 2016, BirthYearTo: 2018, Quota: 2, Enabled: true,
	}
	folk := &eventbiz.EventGroup{
		ID: folkID, EventID: eventID, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeFolk,
		BirthYearFrom: 2016, BirthYearTo: 2018, Quota: 5, Enabled: true,
	}
	eventRepo := &fakeEventRepo{items: map[uuid.UUID]*eventbiz.Event{eventID: event}}
	groupRepo := &fakeGroupRepo{byEvent: map[uuid.UUID][]*eventbiz.EventGroup{eventID: {classical, folk}}}

	photoID, makeupID := uuid.New(), uuid.New()
	addonRepo := &fakeAddonRepo{items: map[uuid.UUID]*addonbiz.AddOnService{
		photoID:  {ID: photoID, Name: "赛事摄影", Price: 29900, Enabled: true},
		makeupID: {ID: makeupID, Name: "舞台化妆", Price: 1000, Enabled: true},
	}}

	userID := uuid.New()
	userRepo := &fakeRegUserRepo{items: map[uuid.UUID]*userbiz.User{
		userID: {ID: userID, Status: userbiz.StatusActive, Phone: strPtrReg("13800138000")},
	}}

	checkout := newFakeCheckoutRepo([]*eventbiz.EventGroup{classical, folk})
	logBuf := &bytes.Buffer{}
	logger := slog.New(slog.NewTextHandler(logBuf, nil))
	playerUC := playerbiz.NewPlayerUsecase(&fakeRegistrationPlayerRepo{}, audit.Noop())
	uc := NewRegistrationUsecase(eventRepo, groupRepo, playerUC, addonRepo, userRepo, checkout, logger)
	uc.now = func() time.Time { return now }
	return &registrationFixture{
		uc: uc, eventID: eventID, groupID: groupID, folkID: folkID,
		eventRepo: eventRepo, groupRepo: groupRepo, addonRepo: addonRepo, userRepo: userRepo,
		checkout: checkout, playerRepo: &fakeRegistrationPlayerRepo{}, userID: userID,
		photoID: photoID, makeupID: makeupID, logBuf: logBuf, now: now,
	}
}

func validInput(uid, eventID, groupID uuid.UUID, requestID string) *SubmitRegistrationInput {
	idCard := "11010120170101123X"
	return &SubmitRegistrationInput{
		UserID: uid, EventID: eventID, GroupID: groupID,
		DanceType:  eventbiz.DanceTypeClassical,
		PlayerName: "张小雨", IDType: playerbiz.IDTypeIDCard, IDCardNo: idCard,
		ContactPhone: "", AddOnIDs: nil, RequestID: requestID,
	}
}

func TestRegistrationUsecase_SubmitNewPlayerFullFlow(t *testing.T) {
	f := newRegistrationFixture(t)
	f.checkout.waitlists = []*waitbiz.Waitlist{
		{
			ID: uuid.New(), EventID: f.eventID, GroupID: f.groupID,
			UserID: &f.userID, Status: waitbiz.StatusNotified, PositionNo: 1,
		},
	}
	in := validInput(f.userID, f.eventID, f.groupID, "req-new-player")
	in.ContactPhone = ""                                        // 回退用户已绑定手机号
	in.AddOnIDs = []uuid.UUID{f.photoID, f.makeupID, f.photoID} // 重复项应去重

	res, err := f.uc.Submit(context.Background(), in)
	if err != nil {
		t.Fatalf("提交报名失败: %v", err)
	}
	if !res.Created || res.Registration == nil || res.Order == nil || res.Player == nil {
		t.Fatalf("结果异常: %+v", res)
	}
	// 证件号标准化（大写 X）+ HMAC 哈希匹配/建档
	expectedHash := f.uc.players.HashIDCard(playerbiz.IDTypeIDCard, "11010120170101123X")
	if res.Player.IDCardHash == nil || *res.Player.IDCardHash != expectedHash || len(*res.Player.IDCardHash) != 64 {
		t.Fatalf("选手证件号哈希异常: %+v", res.Player.IDCardHash)
	}
	if res.Player.Name != "张小雨" || res.Player.IDType != playerbiz.IDTypeIDCard || res.Player.PlayerNo == "" {
		t.Fatalf("新建选手字段异常: %+v", res.Player)
	}
	if res.Player.BirthDate == nil || res.Player.BirthDate.Format("2006-01-02") != "2017-01-01" {
		t.Fatalf("新建选手出生日期异常: %+v", res.Player.BirthDate)
	}
	// 报名单由服务端固定字段
	reg := res.Registration
	if reg.Status != regbiz.StatusPendingPayment || reg.Source != regbiz.SourceMiniapp {
		t.Fatalf("报名单状态/来源异常: %+v", reg)
	}
	if reg.Level != eventbiz.LevelU11 || reg.DanceType != eventbiz.DanceTypeClassical ||
		reg.EventID != f.eventID || reg.GroupID != f.groupID || reg.PlayerID != res.Player.ID {
		t.Fatalf("报名单快照异常: %+v", reg)
	}
	if reg.UserID == nil || *reg.UserID != f.userID {
		t.Fatalf("报名单用户异常: %+v", reg.UserID)
	}
	if reg.ContactPhone == nil || *reg.ContactPhone != "13800138000" {
		t.Fatalf("联系电话应回退用户绑定手机号: %+v", reg.ContactPhone)
	}
	// 金额与明细全部服务端计算/快照
	order := res.Order
	if order.Status != orderbiz.StatusPendingPayment || order.Source != orderbiz.SourceMiniapp {
		t.Fatalf("订单状态/来源异常: %+v", order)
	}
	if order.Amount != 98000+29900+1000 {
		t.Fatalf("订单金额应按报名费+增值服务计算为 128900，实际=%d", order.Amount)
	}
	if order.RequestID == nil || *order.RequestID != "req-new-player" {
		t.Fatalf("订单 request_id 异常: %+v", order.RequestID)
	}
	if order.ExpireAt == nil || !order.ExpireAt.Equal(f.now.Add(15*time.Minute)) {
		t.Fatalf("订单过期时间应为创建时间+15 分钟: %+v", order.ExpireAt)
	}
	if len(order.Items) != 3 {
		t.Fatalf("应写入 1 条报名费+2 条去重后增值服务明细，实际=%d", len(order.Items))
	}
	fee := order.Items[0]
	if fee.ItemType != orderbiz.ItemTypeRegistrationFee || fee.UnitPrice != 98000 || fee.Amount != 98000 ||
		fee.NameSnapshot != "报名费" || fee.RefID == nil || *fee.RefID != reg.ID {
		t.Fatalf("报名费明细快照异常: %+v", fee)
	}
	if order.Items[1].ItemType != orderbiz.ItemTypeAddOn || order.Items[1].NameSnapshot != "赛事摄影" ||
		order.Items[1].UnitPrice != 29900 || order.Items[1].Amount != 29900 || *order.Items[1].RefID != f.photoID {
		t.Fatalf("增值服务摄影明细快照异常: %+v", order.Items[1])
	}
	if order.Items[2].NameSnapshot != "舞台化妆" || order.Items[2].UnitPrice != 1000 ||
		order.Items[2].Amount != 1000 || *order.Items[2].RefID != f.makeupID {
		t.Fatalf("增值服务化妆明细快照异常: %+v", order.Items[2])
	}
	// 原子占名额
	if got := f.groupsTaken(f.groupID); got != 1 {
		t.Fatalf("占名额后 taken 应为 1，实际=%d", got)
	}
	// 候补转报名关联
	if res.ConvertedWaitlistID == nil || f.checkout.waitlists[0].Status != waitbiz.StatusConverted {
		t.Fatalf("候补应转为 converted: %+v", f.checkout.waitlists[0])
	}
	if f.checkout.waitlists[0].ConvertedRegistrationID == nil || *f.checkout.waitlists[0].ConvertedRegistrationID != reg.ID {
		t.Fatalf("候补应回填 converted_registration_id: %+v", f.checkout.waitlists[0])
	}
	if f.checkout.waitlists[0].HandledAt == nil {
		t.Fatalf("候补应回填 handled_at")
	}
	// material_deadline 取自赛事时间线
	if res.MaterialDeadline == nil || !res.MaterialDeadline.Equal(*f.eventRepo.items[f.eventID].Timeline.MaterialCheckAt) {
		t.Fatalf("资料截止时间异常: %+v", res.MaterialDeadline)
	}
	// 结构化业务日志：包含关键字段，不含证件号/手机号明文
	logs := f.logBuf.String()
	for _, want := range []string{
		"event=registration.created", "event_id=" + f.eventID.String(),
		"registration_id=" + reg.ID.String(), "order_no=" + order.OrderNo,
		"dance_type=classical", "user_id=" + f.userID.String(),
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("业务日志缺少 %q: %s", want, logs)
		}
	}
	for _, forbidden := range []string{"11010120170101123X", "13800138000"} {
		if strings.Contains(logs, forbidden) {
			t.Fatalf("业务日志泄露敏感信息 %q: %s", forbidden, logs)
		}
	}
}

func (f *registrationFixture) groupsTaken(groupID uuid.UUID) int {
	g, _ := f.groupRepo.FindEventGroupByID(context.Background(), groupID)
	if g == nil {
		return -1
	}
	return g.Taken
}

func TestRegistrationUsecase_SubmitMatchesExistingPlayerAndConvertsWaitlist(t *testing.T) {
	f := newRegistrationFixture(t)
	// 已有选手：小写 x 输入也应归一化后匹配
	p := playerbiz.NewPlayerUsecase(&fakeRegistrationPlayerRepo{}, audit.Noop())
	hash := p.HashIDCard(playerbiz.IDTypeIDCard, "11010120170101123X")
	existing := &playerbiz.Player{
		ID: uuid.New(), PlayerNo: "EXIST001", Name: "已有选手", IDType: playerbiz.IDTypeIDCard, IDCardHash: &hash,
	}
	f.checkout.playersByHash[hash] = existing
	w := &waitbiz.Waitlist{
		ID: uuid.New(), EventID: f.eventID, GroupID: f.groupID,
		PlayerID: &existing.ID, Status: waitbiz.StatusWaiting, PositionNo: 1,
	}
	f.checkout.waitlists = []*waitbiz.Waitlist{w}

	in := validInput(f.userID, f.eventID, f.groupID, "req-existing-player")
	in.IDCardNo = " 11010120170101123x " // 前后空白 + 小写 x
	in.ContactPhone = "13900139000"
	res, err := f.uc.Submit(context.Background(), in)
	if err != nil {
		t.Fatalf("已有选手报名失败: %v", err)
	}
	if res.Player.ID != existing.ID || res.Player.Name != "已有选手" {
		t.Fatalf("应复用已有选手档案: %+v", res.Player)
	}
	if f.checkout.playerCreates != 0 {
		t.Fatalf("匹配到已有选手时不应新建档案，create 次数=%d", f.checkout.playerCreates)
	}
	if res.Registration.PlayerID != existing.ID || *res.Registration.ContactPhone != "13900139000" {
		t.Fatalf("报名单应关联已有选手并保存显式手机号: %+v", res.Registration)
	}
	if res.ConvertedWaitlistID == nil || *res.ConvertedWaitlistID != w.ID ||
		w.Status != waitbiz.StatusConverted || w.ConvertedRegistrationID == nil || *w.ConvertedRegistrationID != res.Registration.ID {
		t.Fatalf("同选手候补应转换并回填: %+v", w)
	}
}

func TestRegistrationUsecase_SubmitValidations(t *testing.T) {
	t.Run("参数校验", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(f *registrationFixture, in *SubmitRegistrationInput)
			reason string
		}{
			{"姓名为空", func(f *registrationFixture, in *SubmitRegistrationInput) { in.PlayerName = "  " }, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String()},
			{"证件类型非法", func(f *registrationFixture, in *SubmitRegistrationInput) { in.IDType = "bad" }, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String()},
			{"大陆身份证格式非法", func(f *registrationFixture, in *SubmitRegistrationInput) { in.IDCardNo = "12345" }, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String()},
			{"身份证出生日期非法", func(f *registrationFixture, in *SubmitRegistrationInput) { in.IDCardNo = "11010120171332123X" }, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String()},
			{"手机号缺失且用户未绑定", func(f *registrationFixture, in *SubmitRegistrationInput) { f.userRepo.items[f.userID].Phone = nil }, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String()},
			{"手机号格式非法", func(f *registrationFixture, in *SubmitRegistrationInput) { in.ContactPhone = "123" }, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String()},
			{"幂等键为空", func(f *registrationFixture, in *SubmitRegistrationInput) { in.RequestID = " " }, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String()},
			{"舞种为空", func(f *registrationFixture, in *SubmitRegistrationInput) { in.DanceType = "" }, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String()},
			{"舞种与组别不匹配", func(f *registrationFixture, in *SubmitRegistrationInput) { in.DanceType = "folk" }, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String()},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f := newRegistrationFixture(t)
				in := validInput(f.userID, f.eventID, f.groupID, "req-validation")
				tc.mutate(f, in)
				_, err := f.uc.Submit(context.Background(), in)
				requireMiniappReason(t, err, tc.reason)
				if f.checkout.createCalls != 0 {
					t.Fatalf("参数校验失败不应进入事务")
				}
			})
		}
	})

	t.Run("组别年龄不匹配", func(t *testing.T) {
		f := newRegistrationFixture(t)
		in := validInput(f.userID, f.eventID, f.groupID, "req-age")
		in.IDCardNo = "110101201501011234" // 2015 年出生，U11 要求 2016-2018
		_, err := f.uc.Submit(context.Background(), in)
		requireMiniappReason(t, err, miniappv1.ErrorReason_GROUP_LEVEL_MISMATCH.String())
	})

	t.Run("组别已关闭", func(t *testing.T) {
		f := newRegistrationFixture(t)
		g := f.groupRepo.byEvent[f.eventID][0]
		g.Enabled = false
		_, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-disabled"))
		if !errors.Is(err, eventbiz.ErrEventGroupDisabled) {
			t.Fatalf("关闭组别应返回 ErrEventGroupDisabled，实际=%v", err)
		}
	})

	t.Run("赛事状态/报名期不允许", func(t *testing.T) {
		f := newRegistrationFixture(t)
		f.eventRepo.items[f.eventID].Status = eventbiz.EventStatusRegClosed
		_, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-closed"))
		requireMiniappReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())

		f2 := newRegistrationFixture(t)
		future := f2.now.Add(time.Hour)
		f2.eventRepo.items[f2.eventID].Timeline.RegStartAt = &future
		_, err = f2.uc.Submit(context.Background(), validInput(f2.userID, f2.eventID, f2.groupID, "req-future"))
		requireMiniappReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())

		f3 := newRegistrationFixture(t)
		past := f3.now.Add(-time.Minute)
		f3.eventRepo.items[f3.eventID].Timeline.RegEndAt = &past
		_, err = f3.uc.Submit(context.Background(), validInput(f3.userID, f3.eventID, f3.groupID, "req-ended"))
		requireMiniappReason(t, err, eventv1.ErrorReason_INVALID_EVENT_STATUS.String())
	})

	t.Run("用户被封禁", func(t *testing.T) {
		f := newRegistrationFixture(t)
		f.userRepo.items[f.userID].Status = userbiz.StatusBlocked
		_, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-blocked"))
		requireMiniappReason(t, err, "USER_BLOCKED")
	})

	t.Run("增值服务不存在或已停用", func(t *testing.T) {
		f := newRegistrationFixture(t)
		in := validInput(f.userID, f.eventID, f.groupID, "req-addon-missing")
		in.AddOnIDs = []uuid.UUID{uuid.New()}
		_, err := f.uc.Submit(context.Background(), in)
		requireMiniappReason(t, err, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String())

		f2 := newRegistrationFixture(t)
		f2.addonRepo.items[f2.photoID].Enabled = false
		in2 := validInput(f2.userID, f2.eventID, f2.groupID, "req-addon-disabled")
		in2.AddOnIDs = []uuid.UUID{f2.photoID}
		_, err = f2.uc.Submit(context.Background(), in2)
		requireMiniappReason(t, err, miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String())
	})
}

func TestRegistrationUsecase_SubmitConflictAndFull(t *testing.T) {
	t.Run("同报名单元重复", func(t *testing.T) {
		f := newRegistrationFixture(t)
		if _, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-1")); err != nil {
			t.Fatal(err)
		}
		_, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-2"))
		requireMiniappReason(t, err, "REGISTRATION_GROUP_CONFLICT")
		if got := f.groupsTaken(f.groupID); got != 1 {
			t.Fatalf("重复冲突后名额应保持 1，实际=%d", got)
		}
	})

	t.Run("同赛事同选手同级别重复", func(t *testing.T) {
		f := newRegistrationFixture(t)
		if _, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-1")); err != nil {
			t.Fatal(err)
		}
		in := validInput(f.userID, f.eventID, f.folkID, "req-2")
		in.DanceType = eventbiz.DanceTypeFolk
		_, err := f.uc.Submit(context.Background(), in)
		requireMiniappReason(t, err, "REGISTRATION_LEVEL_CONFLICT")
		if got := f.groupsTaken(f.folkID); got != 0 {
			t.Fatalf("级别冲突不应占用名额，实际=%d", got)
		}
	})

	t.Run("名额已满", func(t *testing.T) {
		f := newRegistrationFixture(t)
		g := f.checkout.groups[f.groupID]
		g.Taken = g.Quota
		_, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-full"))
		if !errors.Is(err, eventbiz.ErrEventGroupFull) {
			t.Fatalf("满员应返回 ErrEventGroupFull，实际=%v", err)
		}
		if f.checkout.playerCreates != 0 {
			t.Fatalf("满员失败不应建档选手")
		}
		if f.logBuf.Len() != 0 {
			t.Fatalf("失败不应输出 registration.created 日志: %s", f.logBuf.String())
		}
	})
}

func TestRegistrationUsecase_RequestIDIdempotentAndConflict(t *testing.T) {
	f := newRegistrationFixture(t)
	first, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-idem"))
	if err != nil {
		t.Fatal(err)
	}
	if !first.Created {
		t.Fatal("首次提交应为 created")
	}
	// 即使组别关闭/满员，同 request_id 重试仍需返回已有订单
	g := f.checkout.groups[f.groupID]
	g.Enabled = false
	g.Taken = g.Quota
	second, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-idem"))
	if err != nil {
		t.Fatalf("同 request_id 重试应返回已有结果: %v", err)
	}
	if second.Created || second.Registration.ID != first.Registration.ID || second.Order.ID != first.Order.ID ||
		second.Order.OrderNo != first.Order.OrderNo {
		t.Fatalf("幂等结果应与首次一致: first=%+v second=%+v", first, second)
	}
	if f.checkout.createCalls != 1 {
		t.Fatalf("幂等重试不应再次进入创建事务，create 次数=%d", f.checkout.createCalls)
	}
	if got := f.groupsTaken(f.groupID); got != g.Quota {
		t.Fatalf("幂等重试不应继续增加名额占用，实际=%d", got)
	}
	if len(f.checkout.registrations) != 1 || len(f.checkout.orders) != 1 {
		t.Fatalf("幂等重试不应新建报名/订单: regs=%d orders=%d", len(f.checkout.registrations), len(f.checkout.orders))
	}
	if strings.Count(f.logBuf.String(), "event=registration.created") != 1 {
		t.Fatalf("仅首次创建应输出 registration.created 日志: %s", f.logBuf.String())
	}
	// 订单已结束（非 pending_payment）同键再提交返回冲突
	first.Order.Status = orderbiz.StatusCanceled
	f.checkout.orders[first.Order.ID].Status = orderbiz.StatusCanceled
	_, err = f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-idem"))
	requireMiniappReason(t, err, miniappv1.ErrorReason_REGISTRATION_REQUEST_CONFLICT.String())
}

func TestRegistrationUsecase_RollbackAndNoLogOnFailure(t *testing.T) {
	f := newRegistrationFixture(t)
	f.checkout.failAfterReserve = fmt.Errorf("模拟订单写入失败")
	_, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-fail"))
	if err == nil {
		t.Fatal("事务失败应返回错误")
	}
	if got := f.groupsTaken(f.groupID); got != 0 {
		t.Fatalf("失败回滚后名额应归还为 0，实际=%d", got)
	}
	if len(f.checkout.registrations) != 0 || len(f.checkout.orders) != 0 || len(f.checkout.playersByHash) != 0 {
		t.Fatalf("失败回滚后不应残留数据: regs=%d orders=%d players=%d",
			len(f.checkout.registrations), len(f.checkout.orders), len(f.checkout.playersByHash))
	}
	if f.logBuf.Len() != 0 {
		t.Fatalf("事务失败不应输出 registration.created 日志: %s", f.logBuf.String())
	}
}

func TestRegistrationUsecase_ExpireAtUsesServerClockAndRejectsInvalidIDs(t *testing.T) {
	f := newRegistrationFixture(t)
	res, err := f.uc.Submit(context.Background(), validInput(f.userID, f.eventID, f.groupID, "req-expire"))
	if err != nil {
		t.Fatal(err)
	}
	if res.ExpireAt == nil || !res.ExpireAt.Equal(f.now.Add(DefaultOrderExpireMinutes*time.Minute)) {
		t.Fatalf("expire_at 应为创建时间 + %d 分钟: %+v", DefaultOrderExpireMinutes, res.ExpireAt)
	}
	in := validInput(f.userID, uuid.Nil, f.groupID, "req-invalid")
	if _, err := f.uc.Submit(context.Background(), in); !errors.Is(err, ErrInvalidRegistrationRequest) {
		if errors.Reason(err) != miniappv1.ErrorReason_INVALID_MINAPP_REGISTRATION_PARAMETER.String() {
			t.Fatalf("缺少 event_id 应返回参数错误，实际=%v", err)
		}
	}
}
