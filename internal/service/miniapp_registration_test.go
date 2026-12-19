package service

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
)

func TestConvertMiniappCheckout(t *testing.T) {
	now := time.Now().UTC()
	eventID, groupID, regID, orderID, playerID, addonID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	res := &miniappbiz.RegistrationCheckoutResult{
		Registration: &regbiz.Registration{
			ID: regID, EventID: eventID, GroupID: groupID, PlayerID: playerID,
			Level: "U11", DanceType: "classical", Status: regbiz.StatusPendingPayment,
		},
		Player: &playerbiz.Player{ID: playerID, PlayerNo: "PLAYER01"},
		Order: &orderbiz.Order{
			ID: orderID, OrderNo: "20270101093000000001", Status: orderbiz.StatusPendingPayment,
			Amount: 128900, ExpireAt: &now,
			Items: []*orderbiz.OrderItem{
				{ItemType: orderbiz.ItemTypeRegistrationFee, RefID: &regID, NameSnapshot: "报名费", UnitPrice: 98000, Quantity: 1, Amount: 98000},
				{ItemType: orderbiz.ItemTypeAddOn, RefID: &addonID, NameSnapshot: "赛事摄影", UnitPrice: 29900, Quantity: 1, Amount: 29900},
			},
		},
		ExpireAt:         &now,
		MaterialDeadline: &now,
		Reused:           true,
	}
	out := convertMiniappCheckout(res)
	if out == nil || out.Registration == nil || out.Order == nil {
		t.Fatalf("转换结果为空: %+v", out)
	}
	if out.Registration.RegistrationId != regID.String() || out.Registration.EventId != eventID.String() ||
		out.Registration.GroupId != groupID.String() || out.Registration.PlayerId != playerID.String() ||
		out.Registration.PlayerNo != "PLAYER01" || out.Registration.Level != "U11" ||
		out.Registration.DanceType != "classical" || out.Registration.Status != "pending_payment" {
		t.Fatalf("报名单 DTO 转换异常: %+v", out.Registration)
	}
	if out.Order.OrderId != orderID.String() || out.Order.OrderNo != "20270101093000000001" ||
		out.Order.Status != "pending_payment" || out.Order.Amount != 128900 || out.Order.ExpireAt == nil || len(out.Order.Items) != 2 {
		t.Fatalf("订单 DTO 转换异常: %+v", out.Order)
	}
	if out.Order.Items[0].RefId != regID.String() || out.Order.Items[0].NameSnapshot != "报名费" ||
		out.Order.Items[1].RefId != addonID.String() || out.Order.Items[1].UnitPrice != 29900 {
		t.Fatalf("明细 DTO 转换异常: %+v", out.Order.Items)
	}
	if !out.Reused || out.Status != "pending_payment" || out.MaterialDeadline == nil {
		t.Fatalf("顶层字段转换异常: %+v", out)
	}
	if convertMiniappCheckout(&miniappbiz.RegistrationCheckoutResult{}) != nil {
		t.Fatal("空结果应返回 nil")
	}
}

func TestMiniappRegistrationServiceRequiresUser(t *testing.T) {
	s := NewMiniappRegistrationService(nil)
	_, err := s.SubmitRegistration(context.Background(), &miniappv1.SubmitMiniappRegistrationRequest{})
	if err != auth.ErrUnauthenticated {
		t.Fatalf("未登录应返回 ErrUnauthenticated，实际=%v", err)
	}
}
