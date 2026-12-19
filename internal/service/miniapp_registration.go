package service

import (
	"context"
	"strings"

	"github.com/google/uuid"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
)

// MiniappRegistrationService 是小程序报名下单接口的传输层适配器。
// 仅负责 DTO↔DO 转换与从上下文读取当前小程序用户身份。
type MiniappRegistrationService struct {
	miniappv1.UnimplementedMiniappRegistrationServiceServer

	uc *miniappbiz.RegistrationUsecase
}

// NewMiniappRegistrationService 构造小程序报名下单服务。
func NewMiniappRegistrationService(uc *miniappbiz.RegistrationUsecase) *MiniappRegistrationService {
	return &MiniappRegistrationService{uc: uc}
}

// convertMiniappCheckout 将报名下单结果 DO 转换为响应 DTO。
func convertMiniappCheckout(res *miniappbiz.RegistrationCheckoutResult) *miniappv1.MiniappRegistrationCheckout {
	if res == nil || res.Registration == nil || res.Order == nil {
		return nil
	}
	reg := res.Registration
	order := res.Order
	regInfo := &miniappv1.MiniappRegistrationInfo{
		RegistrationId: reg.ID.String(),
		EventId:        reg.EventID.String(),
		GroupId:        reg.GroupID.String(),
		PlayerId:       reg.PlayerID.String(),
		Level:          reg.Level,
		DanceType:      reg.DanceType,
		Status:         string(reg.Status),
	}
	if res.Player != nil {
		regInfo.PlayerNo = res.Player.PlayerNo
	}
	orderInfo := &miniappv1.MiniappOrderInfo{
		OrderId:  order.ID.String(),
		OrderNo:  order.OrderNo,
		Status:   string(order.Status),
		Amount:   order.Amount,
		ExpireAt: conv.TimestampOrNil(res.ExpireAt),
		Items:    make([]*miniappv1.MiniappOrderItemInfo, 0, len(order.Items)),
	}
	if orderInfo.ExpireAt == nil {
		orderInfo.ExpireAt = conv.TimestampOrNil(order.ExpireAt)
	}
	for _, it := range order.Items {
		if it == nil {
			continue
		}
		refID := ""
		if it.RefID != nil {
			refID = it.RefID.String()
		}
		orderInfo.Items = append(orderInfo.Items, &miniappv1.MiniappOrderItemInfo{
			ItemType:     it.ItemType,
			RefId:        refID,
			NameSnapshot: it.NameSnapshot,
			UnitPrice:    it.UnitPrice,
			Quantity:     int32(it.Quantity),
			Amount:       it.Amount,
		})
	}
	status := string(order.Status)
	if status == "" {
		status = string(orderbiz.StatusPendingPayment)
	}
	return &miniappv1.MiniappRegistrationCheckout{
		Registration:     regInfo,
		Order:            orderInfo,
		MaterialDeadline: conv.TimestampOrNil(res.MaterialDeadline),
		Reused:           res.Reused,
		Status:           status,
	}
}

// SubmitRegistration 提交小程序报名：仅接受用户 Bearer token，同一事务创建报名单/订单/明细。
func (s *MiniappRegistrationService) SubmitRegistration(ctx context.Context, req *miniappv1.SubmitMiniappRegistrationRequest) (*miniappv1.MiniappRegistrationCheckout, error) {
	if err := auth.RequireUser(ctx); err != nil {
		return nil, err
	}
	userID := auth.UserID(ctx)
	if userID == nil {
		return nil, auth.ErrUnauthenticated
	}
	if req == nil {
		return nil, miniappbiz.ErrInvalidRegistrationRequest
	}
	eventID, err := conv.ParseUUIDOrErr(strings.TrimSpace(req.GetEventId()), miniappbiz.ErrInvalidRegistrationRequest)
	if err != nil {
		return nil, err
	}
	groupID, err := conv.ParseUUIDOrErr(strings.TrimSpace(req.GetGroupId()), miniappbiz.ErrInvalidRegistrationRequest)
	if err != nil {
		return nil, err
	}
	addOnIDs := make([]uuid.UUID, 0, len(req.GetAddOnIds()))
	for _, raw := range req.GetAddOnIds() {
		id, err := conv.ParseUUIDOrErr(strings.TrimSpace(raw), miniappbiz.ErrInvalidRegistrationRequest)
		if err != nil {
			return nil, err
		}
		addOnIDs = append(addOnIDs, id)
	}
	var institution *string
	if v := strings.TrimSpace(req.GetInstitution()); v != "" {
		institution = &v
	}
	res, err := s.uc.Submit(ctx, &miniappbiz.SubmitRegistrationInput{
		UserID:       *userID,
		EventID:      eventID,
		GroupID:      groupID,
		DanceType:    req.GetDanceType(),
		PlayerName:   req.GetPlayerName(),
		IDType:       req.GetIdType(),
		IDCardNo:     req.GetIdCardNo(),
		Institution:  institution,
		ContactPhone: req.GetContactPhone(),
		AddOnIDs:     addOnIDs,
		RequestID:    req.GetRequestId(),
	})
	if err != nil {
		return nil, err
	}
	return convertMiniappCheckout(res), nil
}
