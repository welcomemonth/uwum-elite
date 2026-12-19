package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

func createTestRegistrationRow(t *testing.T, d *Data, eventID, groupID, playerID, userID uuid.UUID, status regbiz.RegistrationStatus, submittedAt time.Time) uuid.UUID {
	t.Helper()
	phone := "13800138000"
	po, err := d.db.Registration.Create().
		SetEventID(eventID).SetGroupID(groupID).SetPlayerID(playerID).SetUserID(userID).
		SetLevel(eventbiz.LevelU11).SetDanceType(eventbiz.DanceTypeClassical).
		SetContactPhone(phone).SetStatus(string(status)).SetSource(regbiz.SourceMiniapp).
		SetSubmittedAt(submittedAt).Save(context.Background())
	if err != nil {
		t.Fatalf("创建报名单测试数据失败: %v", err)
	}
	return po.ID
}

func createTestOrderForRegistration(t *testing.T, d *Data, regID, userID uuid.UUID, orderNo string, status orderbiz.OrderStatus, amount int64) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC()
	create := d.db.Order.Create().
		SetOrderNo(orderNo).SetUserID(userID).SetSource(orderbiz.SourceMiniapp).
		SetStatus(string(status)).SetAmount(amount).SetExpireAt(now.Add(15 * time.Minute))
	if status == orderbiz.StatusPaid || status == orderbiz.StatusRefunding || status == orderbiz.StatusRefunded {
		create.SetPaidAt(now)
	}
	po, err := create.Save(ctx)
	if err != nil {
		t.Fatalf("创建订单测试数据失败: %v", err)
	}
	if _, err := d.db.OrderItem.Create().
		SetOrderID(po.ID).SetItemType(orderbiz.ItemTypeRegistrationFee).SetRefID(regID).
		SetNameSnapshot("报名费").SetUnitPrice(amount).SetQuantity(1).SetAmount(amount).Save(ctx); err != nil {
		t.Fatalf("创建订单明细测试数据失败: %v", err)
	}
	return po.ID
}

func TestMiniappMyRegistrationRepo_ListPermissionAndPagination(t *testing.T) {
	d := newTestData(t)
	repo := NewMiniappMyRegistrationRepo(d)
	ctx := context.Background()
	base := time.Date(2027, 1, 10, 9, 0, 0, 0, time.UTC)
	deadline := base.Add(30 * 24 * time.Hour)

	eventID := newTestEvent(t, d, string(eventbiz.EventStatusRegistering))
	if _, err := d.db.Event.UpdateOneID(eventID).
		SetName("2027 上海甲级赛").SetLevel(eventbiz.EventLevelGradeA).
		SetMaterialCheckAt(deadline).SetEventDate(base.Add(48 * time.Hour)).Save(ctx); err != nil {
		t.Fatalf("更新赛事测试数据失败: %v", err)
	}
	groupID := newTestRegistrationGroup(t, d, eventID, eventbiz.LevelU11, eventbiz.DanceTypeClassical, 10)
	user1 := newTestMiniappUser(t, d, "13800138000")
	user2 := newTestMiniappUser(t, d, "13900139000")
	player1 := newTestPlayer(t, d, "pacc0001")
	player2 := newTestPlayer(t, d, "pacc0002")
	player3 := newTestPlayer(t, d, "pacc0003")
	player4 := newTestPlayer(t, d, "pacc0004")
	player5 := newTestPlayer(t, d, "pacc0005")

	regActive := createTestRegistrationRow(t, d, eventID, groupID, player1, user1, regbiz.StatusActive, base.Add(2*time.Hour))
	regWithdrawn := createTestRegistrationRow(t, d, eventID, groupID, player2, user1, regbiz.StatusWithdrawn, base.Add(3*time.Hour))
	regCanceled := createTestRegistrationRow(t, d, eventID, groupID, player3, user1, regbiz.StatusCanceled, base.Add(4*time.Hour))
	regPending := createTestRegistrationRow(t, d, eventID, groupID, player4, user1, regbiz.StatusPendingPayment, base.Add(5*time.Hour))
	regOther := createTestRegistrationRow(t, d, eventID, groupID, player5, user2, regbiz.StatusActive, base.Add(6*time.Hour))

	orderActiveID := createTestOrderForRegistration(t, d, regActive, user1, "20270110090000000001", orderbiz.StatusPaid, 98000)
	orderWithdrawnID := createTestOrderForRegistration(t, d, regWithdrawn, user1, "20270110090000000002", orderbiz.StatusRefunded, 98000)
	createTestOrderForRegistration(t, d, regOther, user2, "20270110090000000003", orderbiz.StatusPaid, 98000)

	// 资料：文本 + 照片
	if _, err := d.db.RegistrationForm.Create().
		SetID(regActive).SetProgramName("春闺梦").SetTeacherName("王老师").Save(ctx); err != nil {
		t.Fatalf("创建文本资料测试数据失败: %v", err)
	}
	if _, err := d.db.RegistrationMaterial.Create().
		SetRegistrationID(regActive).SetKind("photo").
		SetPath("materials/" + eventID.String() + "/pacc0001/photo_x.jpg").
		SetOriginalName("photo.jpg").SetSizeBytes(1024).SetMimeType("image/jpeg").
		SetStatus("active").SetUploadedAt(base).Save(ctx); err != nil {
		t.Fatalf("创建文件资料测试数据失败: %v", err)
	}
	// 退款工单
	if _, err := d.db.RefundTicket.Create().
		SetTicketNo("TKT202701100001").SetOrderID(orderWithdrawnID).
		SetReason("个人原因").SetAmount(98000).SetStatus("refunded").Save(ctx); err != nil {
		t.Fatalf("创建退款工单测试数据失败: %v", err)
	}

	list, total, err := repo.ListMyRegistrations(ctx, user1, 0, 10)
	if err != nil {
		t.Fatalf("查询我的报名列表失败: %v", err)
	}
	if total != 2 || len(list) != 2 {
		t.Fatalf("应仅返回 active+withdrawn 两条本人报名: total=%d len=%d", total, len(list))
	}
	byID := map[uuid.UUID]*miniappRecordAlias{}
	_ = byID
	var gotActive, gotWithdrawn bool
	for _, rec := range list {
		if rec.Registration.UserID == nil || *rec.Registration.UserID != user1 {
			t.Fatalf("权限过滤失效，返回了非本人报名: %+v", rec.Registration)
		}
		if rec.Registration.ID == regCanceled || rec.Registration.ID == regPending || rec.Registration.ID == regOther {
			t.Fatalf("不应返回已取消/待支付/他人报名: %s", rec.Registration.ID)
		}
		if rec.Event == nil || rec.Event.Name != "2027 上海甲级赛" || rec.Group == nil || rec.Group.Level != eventbiz.LevelU11 ||
			rec.Player == nil || rec.Player.PlayerNo == "" {
			t.Fatalf("报名关联赛事/组别/选手信息缺失: %+v", rec)
		}
		switch rec.Registration.ID {
		case regActive:
			gotActive = true
			if rec.Order == nil || rec.Order.ID != orderActiveID || rec.Order.Status != orderbiz.StatusPaid ||
				rec.Order.Amount != 98000 || len(rec.Order.Items) != 1 {
				t.Fatalf("报名关联订单异常: %+v", rec.Order)
			}
			if rec.Form == nil || rec.Form.ProgramName == nil || *rec.Form.ProgramName != "春闺梦" {
				t.Fatalf("文本资料未聚合: %+v", rec.Form)
			}
			if rec.Photo == nil || rec.Audio != nil || rec.Photo.Kind != "photo" {
				t.Fatalf("文件资料聚合异常: photo=%+v audio=%+v", rec.Photo, rec.Audio)
			}
		case regWithdrawn:
			gotWithdrawn = true
			if rec.Order == nil || rec.Order.Status != orderbiz.StatusRefunded {
				t.Fatalf("退赛报名关联订单异常: %+v", rec.Order)
			}
			if rec.RefundTicketNo != "TKT202701100001" || rec.RefundStatus != "refunded" || rec.RefundReason != "个人原因" {
				t.Fatalf("退款工单聚合异常: %+v", rec)
			}
		}
	}
	if !gotActive || !gotWithdrawn {
		t.Fatalf("列表缺少预期记录: active=%v withdrawn=%v", gotActive, gotWithdrawn)
	}
	// 按提交时间倒序：withdrawn(base+3h) 在 active(base+2h) 之前
	if list[0].Registration.ID != regWithdrawn || list[1].Registration.ID != regActive {
		t.Fatalf("列表排序异常: first=%s second=%s", list[0].Registration.ID, list[1].Registration.ID)
	}

	// 分页
	page1, total1, err := repo.ListMyRegistrations(ctx, user1, 0, 1)
	if err != nil || total1 != 2 || len(page1) != 1 || page1[0].Registration.ID != regWithdrawn {
		t.Fatalf("分页第一页异常: total=%d len=%d err=%v", total1, len(page1), err)
	}
	page2, total2, err := repo.ListMyRegistrations(ctx, user1, 1, 1)
	if err != nil || total2 != 2 || len(page2) != 1 || page2[0].Registration.ID != regActive {
		t.Fatalf("分页第二页异常: total=%d len=%d err=%v", total2, len(page2), err)
	}

	// 权限过滤：用户2仅能看到自己的报名
	otherList, otherTotal, err := repo.ListMyRegistrations(ctx, user2, 0, 10)
	if err != nil || otherTotal != 1 || len(otherList) != 1 || otherList[0].Registration.ID != regOther {
		t.Fatalf("用户2列表异常: total=%d len=%d err=%v", otherTotal, len(otherList), err)
	}

	// 详情：本人可取到完整聚合，非本人/不存在按不存在处理
	detail, err := repo.GetMyRegistration(ctx, user1, regActive)
	if err != nil || detail.Registration.ID != regActive || detail.Order == nil || detail.Form == nil || detail.Photo == nil {
		t.Fatalf("本人报名详情聚合异常: rec=%+v err=%v", detail, err)
	}
	if _, err := repo.GetMyRegistration(ctx, user1, regOther); err != regbiz.ErrRegistrationNotFound {
		t.Fatalf("查询他人报名详情应返回 ErrRegistrationNotFound，实际=%v", err)
	}
	if _, err := repo.GetMyRegistration(ctx, user1, uuid.New()); err != regbiz.ErrRegistrationNotFound {
		t.Fatalf("查询不存在报名应返回 ErrRegistrationNotFound，实际=%v", err)
	}
}

// miniappRecordAlias 占位避免未使用告警（实际断言直接遍历记录）。
type miniappRecordAlias struct{}
