package miniapp

import (
	"context"
	"testing"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

// fakeAccRegRepo 是 MyRegistrationRepo 的内存替身。
type fakeAccRegRepo struct {
	records   []*MyRegistrationRecord
	byID      map[uuid.UUID]*MyRegistrationRecord
	lastUser  uuid.UUID
	lastPage  int
	lastLimit int
}

func (r *fakeAccRegRepo) ListMyRegistrations(_ context.Context, userID uuid.UUID, offset, limit int) ([]*MyRegistrationRecord, int64, error) {
	r.lastUser = userID
	r.lastPage = offset
	r.lastLimit = limit
	// 故意返回全部记录，验证 biz 层只保留本人记录（纵深防御）
	return r.records, int64(len(r.records)), nil
}

func (r *fakeAccRegRepo) GetMyRegistration(_ context.Context, _ uuid.UUID, id uuid.UUID) (*MyRegistrationRecord, error) {
	rec, ok := r.byID[id]
	if !ok {
		return nil, regbiz.ErrRegistrationNotFound
	}
	return rec, nil
}

func strPtrAcc(v string) *string { return &v }

func buildAccountFixture(t *testing.T) (*MyRegistrationUsecase, *fakeAccRegRepo, uuid.UUID, *MyRegistrationRecord, *MyRegistrationRecord) {
	t.Helper()
	now := time.Date(2027, 1, 3, 9, 0, 0, 0, time.UTC)
	deadline := now.Add(72 * time.Hour)
	userID := uuid.New()
	otherID := uuid.New()
	eventID := uuid.New()
	groupID := uuid.New()
	playerID := uuid.New()
	reg1ID := uuid.New()
	reg2ID := uuid.New()
	otherRegID := uuid.New()
	order1ID := uuid.New()
	order2ID := uuid.New()
	photoPath := "materials/" + eventID.String() + "/P001/photo_abc.jpg"
	audioPath := "materials/" + eventID.String() + "/P001/audio_def.mp3"
	event := &eventbiz.Event{
		ID: eventID, Name: "2027 上海甲级赛", Level: eventbiz.EventLevelGradeA,
		EventDate: &now,
		Timeline:  eventbiz.EventTimeline{MaterialCheckAt: &deadline},
	}
	group := &eventbiz.EventGroup{ID: groupID, EventID: eventID, Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical}
	player := &playerbiz.Player{ID: playerID, Name: "张小雨", PlayerNo: "P001"}
	makeRecord := func(regID, orderID, uid, playerID uuid.UUID, status regbiz.RegistrationStatus, ostatus orderbiz.OrderStatus) *MyRegistrationRecord {
		uidCopy := uid
		return &MyRegistrationRecord{
			Registration: &regbiz.Registration{
				ID: regID, EventID: eventID, GroupID: groupID, PlayerID: playerID, UserID: &uidCopy,
				Level: eventbiz.LevelU11, DanceType: eventbiz.DanceTypeClassical,
				ContactPhone: strPtrAcc("13800138000"), Status: status,
				Source: regbiz.SourceMiniapp, SubmittedAt: now, CreatedAt: now,
			},
			Event:  event,
			Group:  group,
			Player: &playerbiz.Player{ID: playerID, Name: player.Name, PlayerNo: player.PlayerNo},
			Order: &orderbiz.Order{
				ID: orderID, OrderNo: "20270103090000000001", UserID: &uidCopy, Status: ostatus,
				Amount: 98000, PaidAt: &now, CreatedAt: now,
			},
		}
	}
	rec1 := makeRecord(reg1ID, order1ID, userID, playerID, regbiz.StatusActive, orderbiz.StatusPaid)
	rec1.Form = &materialbiz.RegistrationForm{
		RegistrationID: reg1ID, ProgramName: strPtrAcc("春闺梦"), TeacherName: strPtrAcc("王老师"),
		UpdatedAt: now,
	}
	rec1.Photo = &materialbiz.RegistrationMaterial{ID: uuid.New(), RegistrationID: reg1ID, Kind: materialbiz.KindPhoto, Path: photoPath, Status: materialbiz.StatusActive}
	rec1.Audio = &materialbiz.RegistrationMaterial{ID: uuid.New(), RegistrationID: reg1ID, Kind: materialbiz.KindAudio, Path: audioPath, OriginalName: "dance.mp3", Status: materialbiz.StatusActive}
	rec1.RefundTicketNo = ""

	rec2 := makeRecord(reg2ID, order2ID, userID, uuid.New(), regbiz.StatusWithdrawn, orderbiz.StatusRefunded)
	recOther := makeRecord(otherRegID, uuid.New(), otherID, uuid.New(), regbiz.StatusActive, orderbiz.StatusPaid)

	repo := &fakeAccRegRepo{
		records: []*MyRegistrationRecord{rec1, rec2, recOther},
		byID: map[uuid.UUID]*MyRegistrationRecord{
			reg1ID: rec1, reg2ID: rec2, otherRegID: recOther,
		},
	}
	uc := NewMyRegistrationUsecase(repo)
	uc.now = func() time.Time { return now }
	return uc, repo, userID, rec1, recOther
}

func TestMyRegistrationUsecase_ListMineOnlyOwnerAndStatus(t *testing.T) {
	uc, repo, userID, _, recOther := buildAccountFixture(t)
	res, err := uc.ListMine(context.Background(), userID, 1, 20)
	if err != nil {
		t.Fatalf("查询我的报名失败: %v", err)
	}
	if repo.lastUser != userID || repo.lastLimit != 20 || repo.lastPage != 0 {
		t.Fatalf("分页/用户参数透传异常: user=%s offset=%d limit=%d", repo.lastUser, repo.lastPage, repo.lastLimit)
	}
	if len(res.List) != 2 || res.Total != 2 || res.Page != 1 || res.PageSize != 20 {
		t.Fatalf("我的报名仅应返回本人记录: %+v", res)
	}
	var gotPaid, gotRefunded bool
	for _, item := range res.List {
		if item.Record.Registration.UserID == nil || *item.Record.Registration.UserID != userID {
			t.Fatalf("返回了非本人报名: %+v", item.Record.Registration)
		}
		if item.Record.Registration.ID == recOther.Registration.ID {
			t.Fatal("不应返回他人报名")
		}
		switch item.PublicStatus {
		case "paid":
			gotPaid = true
			if item.OrderStatus != string(orderbiz.StatusPaid) {
				t.Fatalf("订单状态异常: %s", item.OrderStatus)
			}
			if item.MaterialStatus.Total != 8 || item.MaterialStatus.Completed != 5 {
				t.Fatalf("资料完成度计算异常: %+v", item.MaterialStatus)
			}
			if item.MaterialDeadline == nil {
				t.Fatal("应返回资料截止时间")
			}
		case "refunded":
			gotRefunded = true
		default:
			t.Fatalf("未预期的展示状态: %+v", item)
		}
	}
	if !gotPaid || !gotRefunded {
		t.Fatalf("状态映射异常: paid=%v refunded=%v", gotPaid, gotRefunded)
	}
	// 分页越界参数校验
	if _, err := uc.ListMine(context.Background(), userID, 1, 101); !errors.Is(err, ErrInvalidMiniappListParam) {
		t.Fatalf("page_size 超限应返回参数错误，实际=%v", err)
	}
}

func TestMyRegistrationUsecase_DetailOwnerAndMaterials(t *testing.T) {
	uc, _, userID, rec1, recOther := buildAccountFixture(t)
	detail, err := uc.GetMine(context.Background(), userID, rec1.Registration.ID)
	if err != nil {
		t.Fatalf("查询本人报名详情失败: %v", err)
	}
	if detail.Item == nil || detail.Item.Record.Registration.ID != rec1.Registration.ID {
		t.Fatalf("详情报名单异常: %+v", detail)
	}
	if detail.Item.PublicStatus != "paid" || detail.StatusDesc == "" {
		t.Fatalf("状态卡片文案异常: %+v", detail)
	}
	if detail.MaterialReadonly {
		t.Fatal("未过截止时间且有效报名不应只读")
	}
	if detail.Materials == nil || detail.Materials.PhotoURL != "/static/materials/"+rec1.Registration.EventID.String()+"/P001/photo_abc.jpg" ||
		detail.Materials.AudioURL != "/static/materials/"+rec1.Registration.EventID.String()+"/P001/audio_def.mp3" ||
		detail.Materials.AudioFilename != "dance.mp3" || detail.Materials.ProgramName != "春闺梦" ||
		detail.Materials.TeacherName != "王老师" || detail.Materials.ContactPhone != "13800138000" {
		t.Fatalf("详情资料视图异常: %+v", detail.Materials)
	}
	if detail.Item.MaterialStatus.Completed != 5 || len(detail.Item.MaterialStatus.Missing) != 3 {
		t.Fatalf("详情缺失项异常: %+v", detail.Item.MaterialStatus)
	}
	// 非本人详情按不存在处理
	if _, err := uc.GetMine(context.Background(), userID, recOther.Registration.ID); !errors.Is(err, regbiz.ErrRegistrationNotFound) {
		t.Fatalf("非本人报名详情应返回 ErrRegistrationNotFound，实际=%v", err)
	}
	// 非法 ID 参数
	if _, err := uc.GetMine(context.Background(), userID, uuid.Nil); !errors.Is(err, regbiz.ErrRegistrationNotFound) && !errors.Is(err, ErrInvalidMiniappParam) {
		t.Fatalf("非法报名 ID 应返回参数/不存在错误，实际=%v", err)
	}
}

// fakeAccOrderRepo 实现 orderbiz.OrderRepo，用于订单查询用例测试。
type fakeAccOrderRepo struct {
	items map[uuid.UUID]*orderbiz.Order
}

func (r *fakeAccOrderRepo) FindByID(_ context.Context, id uuid.UUID) (*orderbiz.Order, error) {
	o, ok := r.items[id]
	if !ok {
		return nil, orderbiz.ErrOrderNotFound
	}
	cp := *o
	cp.Items = append([]*orderbiz.OrderItem(nil), o.Items...)
	return &cp, nil
}
func (r *fakeAccOrderRepo) FindByOrderNo(context.Context, string) (*orderbiz.Order, error) {
	return nil, orderbiz.ErrOrderNotFound
}
func (r *fakeAccOrderRepo) FindByUserAndRequest(context.Context, uuid.UUID, string) (*orderbiz.Order, error) {
	return nil, orderbiz.ErrOrderNotFound
}
func (r *fakeAccOrderRepo) ListOrders(context.Context, ...biz.ListOption) ([]*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeAccOrderRepo) ListExpiredPendingOrders(context.Context, time.Time, int) ([]*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeAccOrderRepo) CreateOrder(context.Context, *orderbiz.Order) (*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeAccOrderRepo) SetPrepayID(context.Context, uuid.UUID, string) (string, bool, error) {
	return "", false, nil
}
func (r *fakeAccOrderRepo) PayOrder(context.Context, uuid.UUID, time.Time) (*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeAccOrderRepo) CancelOrder(context.Context, uuid.UUID, *string, time.Time) (*orderbiz.Order, error) {
	return nil, nil
}
func (r *fakeAccOrderRepo) CancelOrderWithRegistrations(context.Context, uuid.UUID, *string, time.Time) (*orderbiz.Order, []uuid.UUID, error) {
	return nil, nil, nil
}
func (r *fakeAccOrderRepo) RefreshPrepayID(context.Context, uuid.UUID, string, string) (string, bool, error) {
	return "", false, nil
}

func TestOrderQueryUsecase_OwnerOnly(t *testing.T) {
	now := time.Date(2027, 1, 3, 10, 0, 0, 0, time.UTC)
	userID := uuid.New()
	otherID := uuid.New()
	orderID := uuid.New()
	regID := uuid.New()
	uc := NewOrderQueryUsecase(&fakeAccOrderRepo{items: map[uuid.UUID]*orderbiz.Order{
		orderID: {
			ID: orderID, OrderNo: "20270103090000000009", UserID: &userID,
			Status: orderbiz.StatusPendingPayment, Amount: 98000, ExpireAt: &now,
			Items: []*orderbiz.OrderItem{
				{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regID, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
			},
		},
	}})
	res, err := uc.GetMine(context.Background(), userID, orderID)
	if err != nil {
		t.Fatalf("查询本人订单失败: %v", err)
	}
	if res.Order == nil || res.Order.ID != orderID || res.RegistrationID == nil || *res.RegistrationID != regID {
		t.Fatalf("订单查询结果异常: %+v", res)
	}
	// 他人订单按不存在处理
	if _, err := uc.GetMine(context.Background(), otherID, orderID); !errors.Is(err, orderbiz.ErrOrderNotFound) {
		t.Fatalf("他人订单应返回 ErrOrderNotFound，实际=%v", err)
	}
	// 不存在订单
	if _, err := uc.GetMine(context.Background(), userID, uuid.New()); !errors.Is(err, orderbiz.ErrOrderNotFound) {
		t.Fatalf("不存在订单应返回 ErrOrderNotFound，实际=%v", err)
	}
	// 无 user_id 的人工订单不可被小程序用户查询
	manualID := uuid.New()
	uc.orders.(*fakeAccOrderRepo).items[manualID] = &orderbiz.Order{ID: manualID, OrderNo: "manual", Status: orderbiz.StatusPaid}
	if _, err := uc.GetMine(context.Background(), userID, manualID); !errors.Is(err, orderbiz.ErrOrderNotFound) {
		t.Fatalf("无归属订单应返回 ErrOrderNotFound，实际=%v", err)
	}
}
