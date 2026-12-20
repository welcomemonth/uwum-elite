package data

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
)

func TestOrderRepo_SetPrepayID(t *testing.T) {
	d := newTestData(t)
	repo := NewOrderRepo(d)
	ctx := context.Background()

	order, err := repo.CreateOrder(ctx, baseOrder("20270101093000000621"))
	if err != nil {
		t.Fatal(err)
	}
	got, saved, err := repo.SetPrepayID(ctx, order.ID, "wx-prepay-1")
	if err != nil {
		t.Fatalf("写入 prepay_id 失败: %v", err)
	}
	if got != "wx-prepay-1" || !saved {
		t.Fatalf("返回 prepay_id 异常: got=%s saved=%v", got, saved)
	}
	// 已持久化到 orders.prepay_id
	loaded, err := repo.FindByID(ctx, order.ID)
	if err != nil || loaded.PrepayID == nil || *loaded.PrepayID != "wx-prepay-1" {
		t.Fatalf("orders.prepay_id 未持久化: %+v err=%v", loaded, err)
	}
	// 条件写入：已有 prepay_id 不被覆盖，返回首次写入值
	again, saved, err := repo.SetPrepayID(ctx, order.ID, "wx-prepay-2")
	if err != nil {
		t.Fatalf("重复写入应返回已有值: %v", err)
	}
	if again != "wx-prepay-1" || saved {
		t.Fatalf("不得覆盖已有 prepay_id，实际=%s saved=%v", again, saved)
	}
	loaded, _ = repo.FindByID(ctx, order.ID)
	if loaded.PrepayID == nil || *loaded.PrepayID != "wx-prepay-1" {
		t.Fatalf("prepay_id 被意外覆盖: %+v", loaded.PrepayID)
	}

	// 已支付/已取消订单拒绝写入
	paidOrder, err := repo.CreateOrder(ctx, baseOrder("20270101093000000622"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.PayOrder(ctx, paidOrder.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.SetPrepayID(ctx, paidOrder.ID, "wx-prepay-paid"); err != orderbiz.ErrInvalidOrderStatus {
		t.Fatalf("已支付订单应返回 ErrInvalidOrderStatus，实际=%v", err)
	}

	canceledOrder, err := repo.CreateOrder(ctx, baseOrder("20270101093000000623"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CancelOrder(ctx, canceledOrder.ID, nil, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := repo.SetPrepayID(ctx, canceledOrder.ID, "wx-prepay-canceled"); err != orderbiz.ErrInvalidOrderStatus {
		t.Fatalf("已取消订单应返回 ErrInvalidOrderStatus，实际=%v", err)
	}

	if _, _, err := repo.SetPrepayID(ctx, uuid.New(), "wx-prepay-missing"); err != orderbiz.ErrOrderNotFound {
		t.Fatalf("不存在订单应返回 ErrOrderNotFound，实际=%v", err)
	}
}

// newTestPayer 创建带小程序 openid 子身份的用户。
func newTestPayer(t *testing.T, d *Data, appID, openID string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	u, err := d.db.User.Create().SetNickname("支付用户").Save(ctx)
	if err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	if _, err := d.db.UserWechatIdentity.Create().
		SetUserID(u.ID).
		SetAppType("miniapp").
		SetAppID(appID).
		SetOpenid(openID).
		Save(ctx); err != nil {
		t.Fatalf("创建微信身份失败: %v", err)
	}
	return u.ID
}

func TestPayerResolver_ResolveOrderOpenID(t *testing.T) {
	d := newTestData(t)
	ctx := context.Background()
	resolver := NewPayerResolver(d, nil)

	// 1. 订单直接关联用户
	userID := newTestPayer(t, d, "wx-app-1", "openid-user")
	orderRepo := NewOrderRepo(d)
	directOrder, err := orderRepo.CreateOrder(ctx, &orderbiz.Order{
		OrderNo: "20270101093000000631",
		UserID:  &userID,
		Source:  orderbiz.SourceMiniapp,
		Status:  orderbiz.StatusPendingPayment,
		Amount:  100,
		Items: []*orderbiz.OrderItem{{
			ItemType: orderbiz.ItemTypeAddOn, NameSnapshot: "增值", UnitPrice: 100, Quantity: 1, Amount: 100,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolver.ResolveOrderOpenID(ctx, directOrder)
	if err != nil || got != "openid-user" {
		t.Fatalf("按订单用户解析 openid 失败: got=%q err=%v", got, err)
	}

	// 2. 订单无 user_id，回退到报名单提交用户
	regUserID := newTestPayer(t, d, "wx-app-1", "openid-reg")
	regPO, err := d.db.Registration.Create().
		SetEventID(uuid.New()).
		SetGroupID(uuid.New()).
		SetPlayerID(uuid.New()).
		SetUserID(regUserID).
		SetLevel("U11").
		SetDanceType("classical").
		SetStatus("pending_payment").
		SetSource("miniapp").
		SetSubmittedAt(time.Now().UTC()).
		Save(ctx)
	if err != nil {
		t.Fatalf("创建报名单失败: %v", err)
	}
	regOrder, err := orderRepo.CreateOrder(ctx, &orderbiz.Order{
		OrderNo: "20270101093000000632",
		Source:  orderbiz.SourceMiniapp,
		Status:  orderbiz.StatusPendingPayment,
		Amount:  98000,
		Items: []*orderbiz.OrderItem{{
			ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regPO.ID,
			NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err = resolver.ResolveOrderOpenID(ctx, regOrder)
	if err != nil || got != "openid-reg" {
		t.Fatalf("按报名单用户解析 openid 失败: got=%q err=%v", got, err)
	}

	// 3. 无任何用户信息或用户无微信身份
	anonymous, err := orderRepo.CreateOrder(ctx, baseOrder("20270101093000000633"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.ResolveOrderOpenID(ctx, anonymous); err != paybiz.ErrPaymentOpenIDMissing {
		t.Fatalf("匿名订单应返回 ErrPaymentOpenIDMissing，实际=%v", err)
	}
	noIdentityUser := uuid.New()
	if _, err := d.db.User.Create().SetID(noIdentityUser).SetNickname("无身份").Save(ctx); err != nil {
		t.Fatalf("创建无身份用户失败: %v", err)
	}
	noIdentityOrder, err := orderRepo.CreateOrder(ctx, &orderbiz.Order{
		OrderNo: "20270101093000000634",
		UserID:  &noIdentityUser,
		Source:  orderbiz.SourceMiniapp,
		Status:  orderbiz.StatusPendingPayment,
		Amount:  100,
		Items: []*orderbiz.OrderItem{{
			ItemType: orderbiz.ItemTypeAddOn, NameSnapshot: "增值", UnitPrice: 100, Quantity: 1, Amount: 100,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolver.ResolveOrderOpenID(ctx, noIdentityOrder); err != paybiz.ErrPaymentOpenIDMissing {
		t.Fatalf("无微信身份用户应返回 ErrPaymentOpenIDMissing，实际=%v", err)
	}
}
