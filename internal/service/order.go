package service

import (
	"context"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	adminv1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	orderv1 "github.com/welcomemonth/uwum-elite/api/order/v1"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/auth"
	"go.einride.tech/aip/filtering"
	"go.einride.tech/aip/ordering"
	"go.einride.tech/aip/pagination"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// convertOrder 将订单领域模型 DO 转换为接口返回的 DTO。
func convertOrder(o *orderbiz.Order) *orderv1.Order {
	out := &orderv1.Order{
		Id:         o.ID.String(),
		OrderNo:    o.OrderNo,
		Source:     o.Source,
		Status:     string(o.Status),
		Amount:     o.Amount,
		ExpireAt:   orderTimestampOrNil(o.ExpireAt),
		PaidAt:     orderTimestampOrNil(o.PaidAt),
		CanceledAt: orderTimestampOrNil(o.CanceledAt),
		CreatedAt:  timestamppb.New(o.CreatedAt),
		UpdatedAt:  timestamppb.New(o.UpdatedAt),
		Items:      make([]*orderv1.OrderItem, 0, len(o.Items)),
	}
	if o.UserID != nil {
		out.UserId = o.UserID.String()
	}
	if o.RequestID != nil {
		out.RequestId = *o.RequestID
	}
	if o.PrepayID != nil {
		out.PrepayId = *o.PrepayID
	}
	if o.CancelReason != nil {
		out.CancelReason = *o.CancelReason
	}
	if o.CreatedByAdminID != nil {
		out.CreatedByAdminId = o.CreatedByAdminID.String()
	}
	for _, it := range o.Items {
		out.Items = append(out.Items, convertOrderItem(it))
	}
	return out
}

// convertOrderItem 将订单明细领域模型 DO 转换为接口返回的 DTO。
func convertOrderItem(it *orderbiz.OrderItem) *orderv1.OrderItem {
	out := &orderv1.OrderItem{
		Id:           it.ID.String(),
		OrderId:      it.OrderID.String(),
		ItemType:     it.ItemType,
		NameSnapshot: it.NameSnapshot,
		UnitPrice:    it.UnitPrice,
		Quantity:     int32(it.Quantity),
		Amount:       it.Amount,
		CreatedAt:    timestamppb.New(it.CreatedAt),
	}
	if it.RefID != nil {
		out.RefId = it.RefID.String()
	}
	return out
}

// orderTimestampOrNil 把可空时间转换为 proto Timestamp。
func orderTimestampOrNil(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

// parseOrderID 将接口订单 ID 解析为 UUID，非法时返回领域错误。
func parseOrderID(id string) (uuid.UUID, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, orderbiz.ErrInvalidOrderID
	}
	return parsed, nil
}

// invalidOrderServiceParam 构造服务层参数校验错误。
func invalidOrderServiceParam(msg string) error {
	return errors.BadRequest(orderv1.ErrorReason_INVALID_ORDER_PARAMETER.String(), msg)
}

// OrderService 是后台订单管理服务的传输层适配器。
type OrderService struct {
	adminv1.UnimplementedOrderServiceServer

	uc *orderbiz.OrderUsecase
}

// NewOrderService 构造订单后台服务。
func NewOrderService(uc *orderbiz.OrderUsecase) *OrderService {
	return &OrderService{uc: uc}
}

// ListOrders 实现订单列表查询，支持 AIP 过滤、排序、分页。
func (s *OrderService) ListOrders(ctx context.Context, req *orderv1.ListOrdersRequest) (*orderv1.OrderSet, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	declarations, err := filtering.NewDeclarations(
		filtering.DeclareStandardFunctions(),
		filtering.DeclareIdent("order_no", filtering.TypeString),
		filtering.DeclareIdent("user_id", filtering.TypeString),
		filtering.DeclareIdent("source", filtering.TypeString),
		filtering.DeclareIdent("status", filtering.TypeString),
		filtering.DeclareIdent("created_at", filtering.TypeTimestamp),
	)
	if err != nil {
		return nil, err
	}
	filter, err := filtering.ParseFilter(req, declarations)
	if err != nil {
		return nil, err
	}
	pageToken, err := pagination.ParsePageToken(req)
	if err != nil {
		return nil, err
	}
	orderBy, err := ordering.ParseOrderBy(req)
	if err != nil {
		return nil, err
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	list, err := s.uc.ListOrders(ctx,
		biz.ListFilter(filter),
		biz.ListOrderBy(orderBy),
		biz.ListLimit(int(req.PageSize)),
		biz.ListOffset(int(pageToken.Offset)),
	)
	if err != nil {
		return nil, err
	}
	set := &orderv1.OrderSet{Orders: make([]*orderv1.Order, 0, len(list))}
	if len(list) >= int(req.PageSize) {
		set.NextPageToken = pageToken.Next(req).String()
	}
	for _, o := range list {
		set.Orders = append(set.Orders, convertOrder(o))
	}
	return set, nil
}

// GetOrder 实现订单详情查询。
func (s *OrderService) GetOrder(ctx context.Context, req *orderv1.GetOrderRequest) (*orderv1.Order, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseOrderID(req.Id)
	if err != nil {
		return nil, err
	}
	o, err := s.uc.GetOrder(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertOrder(o), nil
}

// CreateOrder 实现后台创建订单（source 为空默认 manual）。
func (s *OrderService) CreateOrder(ctx context.Context, req *orderv1.CreateOrderRequest) (*orderv1.Order, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	var userID *uuid.UUID
	if req.UserId != "" {
		parsed, err := parsePlayerID(req.UserId)
		if err != nil {
			return nil, invalidOrderServiceParam("user_id 必须是合法 UUID")
		}
		userID = &parsed
	}
	items := make([]*orderbiz.OrderItem, 0, len(req.Items))
	for _, in := range req.Items {
		if in == nil {
			return nil, invalidOrderServiceParam("明细不能为空")
		}
		var refID *uuid.UUID
		if in.RefId != "" {
			parsed, err := parsePlayerID(in.RefId)
			if err != nil {
				return nil, invalidOrderServiceParam("ref_id 必须是合法 UUID")
			}
			refID = &parsed
		}
		items = append(items, &orderbiz.OrderItem{
			ItemType:     in.ItemType,
			RefID:        refID,
			NameSnapshot: in.NameSnapshot,
			UnitPrice:    in.UnitPrice,
			Quantity:     int(in.Quantity),
		})
	}
	source := req.Source
	if source == "" {
		source = orderbiz.SourceManual
	}
	var adminID *uuid.UUID
	if a, ok := auth.FromContext(ctx); ok {
		id := a.UserID
		adminID = &id
	}
	do := &orderbiz.Order{
		UserID:           userID,
		Source:           source,
		RequestID:        stringPtrOrNil(req.RequestId),
		CreatedByAdminID: adminID,
		Items:            items,
	}
	created, err := s.uc.CreateOrder(ctx, do)
	if err != nil {
		return nil, err
	}
	return convertOrder(created), nil
}

// PayOrder 确认订单支付。
func (s *OrderService) PayOrder(ctx context.Context, req *orderv1.PayOrderRequest) (*orderv1.Order, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseOrderID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.PayOrder(ctx, id)
	if err != nil {
		return nil, err
	}
	return convertOrder(updated), nil
}

// CancelOrder 取消订单。
func (s *OrderService) CancelOrder(ctx context.Context, req *orderv1.CancelOrderRequest) (*orderv1.Order, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	id, err := parseOrderID(req.Id)
	if err != nil {
		return nil, err
	}
	updated, err := s.uc.CancelOrder(ctx, id, stringPtrOrNil(req.CancelReason))
	if err != nil {
		return nil, err
	}
	return convertOrder(updated), nil
}

// stringPtrOrNil 将空字符串转为 nil，否则返回指针。
func stringPtrOrNil(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}
