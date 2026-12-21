package service

import (
	"context"
	"strings"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paymentbiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	waitbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/mask"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func invalidMiniappServiceParam(msg string) error {
	return errors.BadRequest(miniappv1.ErrorReason_INVALID_MINAPP_PARAMETER.String(), msg)
}

func parseMiniappUUID(raw, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return uuid.Nil, invalidMiniappServiceParam(field + " 不是合法 UUID")
	}
	return id, nil
}

func convertMyWaitlist(w *waitbiz.Waitlist, eventName, level string) *miniappv1.MyWaitlist {
	if w == nil {
		return nil
	}
	return &miniappv1.MyWaitlist{
		Id:                      w.ID.String(),
		EventId:                 w.EventID.String(),
		GroupId:                 w.GroupID.String(),
		UserId:                  derefUUIDString(w.UserID),
		PlayerId:                derefUUIDString(w.PlayerID),
		DanceType:               w.DanceType,
		Name:                    w.Name,
		PhoneMasked:             mask.Phone(w.Phone),
		Status:                  string(w.Status),
		PositionNo:              int32(w.PositionNo),
		EventName:               eventName,
		Level:                   level,
		ConvertedRegistrationId: derefUUIDString(w.ConvertedRegistrationID),
		CreatedAt:               conv.TimestampOrNil(&w.CreatedAt),
		UpdatedAt:               conv.TimestampOrNil(&w.UpdatedAt),
		Institution:             conv.DerefString(w.Institution),
	}
}

func convertMyRegistrationItem(item *miniappbiz.MyRegistrationItem, statusDesc string) *miniappv1.MyRegistration {
	if item == nil || item.Record == nil || item.Record.Registration == nil {
		return nil
	}
	rec := item.Record
	reg := rec.Registration
	out := &miniappv1.MyRegistration{
		Id:                reg.ID.String(),
		EventId:           reg.EventID.String(),
		GroupId:           reg.GroupID.String(),
		Level:             reg.Level,
		DanceType:         reg.DanceType,
		PlayerId:          reg.PlayerID.String(),
		Status:            string(reg.Status),
		PublicStatus:      item.PublicStatus,
		StatusDesc:        statusDesc,
		OrderStatus:       item.OrderStatus,
		MaterialTotal:     int32(item.MaterialStatus.Total),
		MaterialCompleted: int32(item.MaterialStatus.Completed),
		MissingItems:      append([]string(nil), item.MaterialStatus.Missing...),
		SubmittedAt:       timestamppb.New(reg.SubmittedAt),
		MaterialDeadline:  conv.TimestampOrNil(item.MaterialDeadline),
	}
	if rec.Event != nil {
		out.EventName = rec.Event.Name
	}
	if rec.Player != nil {
		out.PlayerName = rec.Player.Name
		out.PlayerNo = rec.Player.PlayerNo
	}
	if rec.Order != nil {
		out.OrderId = rec.Order.ID.String()
		out.OrderNo = rec.Order.OrderNo
		out.OrderAmount = rec.Order.Amount
	}
	return out
}

func myRegistrationStatusDesc(publicStatus string) string {
	switch publicStatus {
	case "paid":
		return "报名成功，请按时上传资料"
	case "refunded":
		return "已退赛或已退款"
	case "pending_payment":
		return "待支付"
	case "canceled":
		return "报名已取消"
	default:
		return "报名处理中"
	}
}

// MiniappAccountService 是小程序候补与我的报名/订单的传输层适配器。
type MiniappAccountService struct {
	miniappv1.UnimplementedMiniappAccountServiceServer

	waitlists *miniappbiz.WaitlistUsecase
	regs      *miniappbiz.MyRegistrationUsecase
	orders    *miniappbiz.OrderQueryUsecase
	payments  *paymentbiz.PaymentUsecase
}

// NewMiniappAccountService 构造小程序账户域服务。
func NewMiniappAccountService(
	waitlists *miniappbiz.WaitlistUsecase,
	regs *miniappbiz.MyRegistrationUsecase,
	orders *miniappbiz.OrderQueryUsecase,
	payments *paymentbiz.PaymentUsecase,
) *MiniappAccountService {
	return &MiniappAccountService{waitlists: waitlists, regs: regs, orders: orders, payments: payments}
}

// SubmitMyWaitlist 提交候补。
func (s *MiniappAccountService) SubmitMyWaitlist(ctx context.Context, req *miniappv1.SubmitMyWaitlistRequest) (*miniappv1.SubmitMyWaitlistResponse, error) {
	userID, err := requireMiniappUser(ctx)
	if err != nil {
		return nil, err
	}
	eventID, err := parseMiniappUUID(req.EventId, "event_id")
	if err != nil {
		return nil, err
	}
	groupID, err := parseMiniappUUID(req.GroupId, "group_id")
	if err != nil {
		return nil, err
	}
	var institution *string
	if v := strings.TrimSpace(req.Institution); v != "" {
		institution = &v
	}
	res, err := s.waitlists.Submit(ctx, &miniappbiz.SubmitWaitlistInput{
		UserID: *userID, EventID: eventID, GroupID: groupID,
		Name: req.Name, Institution: institution, Phone: req.Phone, IDCardNo: req.IdCardNo, RequestID: req.RequestId,
	})
	if err != nil {
		return nil, err
	}
	return &miniappv1.SubmitMyWaitlistResponse{
		Waitlist:  convertMyWaitlist(res.Waitlist, res.EventName, res.Level),
		EventName: res.EventName,
		Level:     res.Level,
		Reused:    res.Reused,
	}, nil
}

// ListMyWaitlists 查询我的候补列表。
func (s *MiniappAccountService) ListMyWaitlists(ctx context.Context, req *miniappv1.ListMyWaitlistsRequest) (*miniappv1.ListMyWaitlistsResponse, error) {
	userID, err := requireMiniappUser(ctx)
	if err != nil {
		return nil, err
	}
	page, pageSize := normalizePage(req.Page, req.PageSize)
	res, err := s.waitlists.ListMine(ctx, *userID, page, pageSize)
	if err != nil {
		return nil, err
	}
	out := &miniappv1.ListMyWaitlistsResponse{
		List: make([]*miniappv1.MyWaitlist, 0, len(res.List)),
		Total: res.Total, Page: int32(res.Page), PageSize: int32(res.PageSize),
	}
	for _, item := range res.List {
		out.List = append(out.List, convertMyWaitlist(item.Waitlist, item.EventName, item.Level))
	}
	return out, nil
}

// CancelMyWaitlist 取消本人候补。
func (s *MiniappAccountService) CancelMyWaitlist(ctx context.Context, req *miniappv1.CancelMyWaitlistRequest) (*miniappv1.MyWaitlist, error) {
	userID, err := requireMiniappUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseMiniappUUID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	canceled, err := s.waitlists.Cancel(ctx, *userID, id)
	if err != nil {
		return nil, err
	}
	return convertMyWaitlist(canceled, "", ""), nil
}

// ListMyRegistrations 查询我的报名列表。
func (s *MiniappAccountService) ListMyRegistrations(ctx context.Context, req *miniappv1.ListMyRegistrationsRequest) (*miniappv1.ListMyRegistrationsResponse, error) {
	userID, err := requireMiniappUser(ctx)
	if err != nil {
		return nil, err
	}
	page, pageSize := normalizePage(req.Page, req.PageSize)
	res, err := s.regs.ListMine(ctx, *userID, page, pageSize)
	if err != nil {
		return nil, err
	}
	out := &miniappv1.ListMyRegistrationsResponse{
		List: make([]*miniappv1.MyRegistration, 0, len(res.List)),
		Total: res.Total, Page: int32(res.Page), PageSize: int32(res.PageSize),
	}
	for _, item := range res.List {
		out.List = append(out.List, convertMyRegistrationItem(item, myRegistrationStatusDesc(item.PublicStatus)))
	}
	return out, nil
}

// GetMyRegistration 查询本人报名详情。
func (s *MiniappAccountService) GetMyRegistration(ctx context.Context, req *miniappv1.GetMyRegistrationRequest) (*miniappv1.GetMyRegistrationResponse, error) {
	userID, err := requireMiniappUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseMiniappUUID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	detail, err := s.regs.GetMine(ctx, *userID, id)
	if err != nil {
		return nil, err
	}
	out := &miniappv1.GetMyRegistrationResponse{
		Registration:     convertMyRegistrationItem(detail.Item, detail.StatusDesc),
		StatusDesc:       detail.StatusDesc,
		MaterialReadonly: detail.MaterialReadonly,
	}
	if detail.Materials != nil {
		out.Materials = &miniappv1.MyRegistrationMaterials{
			ProgramName: detail.Materials.ProgramName,
			TeacherName: detail.Materials.TeacherName,
			ContactPhone: detail.Materials.ContactPhone,
			PhotoUrl:     detail.Materials.PhotoURL,
			PhotoFilename: detail.Materials.PhotoFilename,
			AudioUrl:     detail.Materials.AudioURL,
			AudioFilename: detail.Materials.AudioFilename,
		}
	}
	if detail.Item != nil && detail.Item.Record != nil {
		out.RefundTicketNo = detail.Item.Record.RefundTicketNo
		out.RefundStatus = detail.Item.Record.RefundStatus
		out.RefundReason = detail.Item.Record.RefundReason
	}
	return out, nil
}

// GetMyOrder 查询本人订单状态。
func (s *MiniappAccountService) GetMyOrder(ctx context.Context, req *miniappv1.GetMyOrderRequest) (*miniappv1.GetMyOrderResponse, error) {
	userID, err := requireMiniappUser(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseMiniappUUID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	res, err := s.orders.GetMine(ctx, *userID, id)
	if err != nil {
		return nil, err
	}
	o := res.Order
	out := &miniappv1.GetMyOrderResponse{
		OrderId:        o.ID.String(),
		OrderNo:        o.OrderNo,
		Status:         string(o.Status),
		Amount:         o.Amount,
		RegistrationId: derefUUIDString(res.RegistrationID),
		Items:          make([]*miniappv1.MyOrderItem, 0, len(o.Items)),
		ExpireAt:       conv.TimestampOrNil(o.ExpireAt),
		PaidAt:         conv.TimestampOrNil(o.PaidAt),
		CanceledAt:     conv.TimestampOrNil(o.CanceledAt),
		CancelReason:   conv.DerefString(o.CancelReason),
	}
	for _, it := range o.Items {
		out.Items = append(out.Items, &miniappv1.MyOrderItem{
			ItemType: it.ItemType, NameSnapshot: it.NameSnapshot,
			UnitPrice: it.UnitPrice, Quantity: int32(it.Quantity), Amount: it.Amount,
		})
	}
	return out, nil
}

// PrepayMyOrder 对本人待支付订单发起微信预下单；仅本人订单可操作。
func (s *MiniappAccountService) PrepayMyOrder(ctx context.Context, req *miniappv1.PrepayMyOrderRequest) (*miniappv1.PrepayMyOrderResponse, error) {
	userID, err := requireMiniappUser(ctx)
	if err != nil {
		return nil, err
	}
	orderID, err := parseMiniappUUID(req.OrderId, "order_id")
	if err != nil {
		return nil, err
	}
	if _, err := s.orders.GetMine(ctx, *userID, orderID); err != nil {
		return nil, err
	}
	res, err := s.payments.PrepayOrder(ctx, orderID, req.RequestId)
	if err != nil {
		return nil, err
	}
	out := &miniappv1.PrepayMyOrderResponse{
		OrderId:    res.OrderID.String(),
		OrderNo:    res.OrderNo,
		PrepayId:   res.PrepayID,
		Reused:     res.Reused,
		TimeExpire: conv.TimestampOrNil(res.TimeExpire),
	}
	if res.PayParams != nil {
		out.PayParams = &miniappv1.MyPayParams{
			AppId:     res.PayParams.AppID,
			TimeStamp: res.PayParams.TimeStamp,
			NonceStr:  res.PayParams.NonceStr,
			Package:   res.PayParams.Package,
			SignType:  res.PayParams.SignType,
			PaySign:   res.PayParams.PaySign,
		}
	}
	return out, nil
}

// CancelMyOrder 取消本人待支付订单并释放关联名额；仅允许 user_cancel / pay_failed。
func (s *MiniappAccountService) CancelMyOrder(ctx context.Context, req *miniappv1.CancelMyOrderRequest) (*miniappv1.CancelMyOrderResponse, error) {
	userID, err := requireMiniappUser(ctx)
	if err != nil {
		return nil, err
	}
	orderID, err := parseMiniappUUID(req.Id, "id")
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.CancelReason)
	if reason == "" {
		reason = orderbiz.CancelReasonUserCancel
	}
	if reason != orderbiz.CancelReasonUserCancel && reason != orderbiz.CancelReasonPayFailed {
		return nil, invalidMiniappServiceParam("cancel_reason 必须是 user_cancel 或 pay_failed")
	}
	canceled, err := s.orders.CancelMine(ctx, *userID, orderID, &reason)
	if err != nil {
		return nil, err
	}
	return &miniappv1.CancelMyOrderResponse{
		OrderId:      canceled.ID.String(),
		OrderNo:      canceled.OrderNo,
		Status:       string(canceled.Status),
		CancelReason: conv.DerefString(canceled.CancelReason),
		CanceledAt:   conv.TimestampOrNil(canceled.CanceledAt),
	}, nil
}

// MockNotifyMyOrder 是本地联调用的模拟支付成功回调；仅在后端允许 mock 回调时可用。
func (s *MiniappAccountService) MockNotifyMyOrder(ctx context.Context, req *miniappv1.MockNotifyMyOrderRequest) (*miniappv1.MockNotifyMyOrderResponse, error) {
	userID, err := requireMiniappUser(ctx)
	if err != nil {
		return nil, err
	}
	orderID, err := parseMiniappUUID(req.OrderId, "order_id")
	if err != nil {
		return nil, err
	}
	res, err := s.orders.GetMine(ctx, *userID, orderID)
	if err != nil {
		return nil, err
	}
	order := res.Order
	txID := "MOCK" + strings.ReplaceAll(uuid.NewString(), "-", "")
	rawCallback := `{"mock":true,"source":"miniapp"}`
	if _, err := s.payments.NotifyPayment(ctx, &paymentbiz.Payment{
		OrderID:       order.ID,
		Type:          paymentbiz.TypePay,
		PrepayID:      order.PrepayID,
		TransactionID: &txID,
		Amount:        order.Amount,
		Status:        paymentbiz.StatusSuccess,
		RawCallback:   &rawCallback,
	}); err != nil {
		return nil, err
	}
	return &miniappv1.MockNotifyMyOrderResponse{
		OrderId: order.ID.String(),
		OrderNo: order.OrderNo,
		Status:  string(orderbiz.StatusPaid),
	}, nil
}

func normalizePage(page, pageSize int32) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	return int(page), int(pageSize)
}
