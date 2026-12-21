package miniapp

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	regbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
)

// MyRegistrationRecord 是"我的报名"聚合记录（由 data 层一次查询组装）。
type MyRegistrationRecord struct {
	Registration   *regbiz.Registration
	Event          *eventbiz.Event
	Group          *eventbiz.EventGroup
	Player         *playerbiz.Player
	Order          *orderbiz.Order
	Form           *materialbiz.RegistrationForm
	Photo          *materialbiz.RegistrationMaterial
	Audio          *materialbiz.RegistrationMaterial
	RefundTicketNo string
	RefundStatus   string
	RefundReason   string
}

// MyRegistrationRepo 是"我的报名"持久化接口，由 data 层实现。
type MyRegistrationRepo interface {
	// ListMyRegistrations 仅返回本人有效/退赛报名，按提交时间倒序分页。
	ListMyRegistrations(ctx context.Context, userID uuid.UUID, offset, limit int) ([]*MyRegistrationRecord, int64, error)
	// GetMyRegistration 查询本人报名详情；非本人或不存在返回 regbiz.ErrRegistrationNotFound。
	GetMyRegistration(ctx context.Context, userID uuid.UUID, id uuid.UUID) (*MyRegistrationRecord, error)
}

// MyRegistrationItem 是报名列表条目。
type MyRegistrationItem struct {
	Record           *MyRegistrationRecord
	PublicStatus     string
	OrderStatus      string
	MaterialStatus   materialbiz.MaterialStatus
	MaterialDeadline *time.Time
}

// MyRegistrationListResult 是"我的报名"分页结果。
type MyRegistrationListResult struct {
	List     []*MyRegistrationItem
	Total    int64
	Page     int
	PageSize int
}

// MyRegistrationMaterials 是报名详情中的资料视图。
type MyRegistrationMaterials struct {
	ProgramName    string
	TeacherName    string
	ContactPhone   string
	PhotoURL       string
	PhotoFilename  string
	AudioURL       string
	AudioFilename  string
	RequiredTotal  int
	RequiredDone   int
	Missing        []string
	MaterialStatus materialbiz.MaterialStatus
}

// MyRegistrationDetail 是报名详情（状态卡 + 资料入口）。
type MyRegistrationDetail struct {
	Item             *MyRegistrationItem
	StatusDesc       string
	MaterialReadonly bool
	Materials        *MyRegistrationMaterials
}

// MyRegistrationUsecase 负责小程序"我的报名"列表与详情查询。
type MyRegistrationUsecase struct {
	repo MyRegistrationRepo
	now  func() time.Time
}

// NewMyRegistrationUsecase 创建"我的报名"用例。
func NewMyRegistrationUsecase(repo MyRegistrationRepo) *MyRegistrationUsecase {
	return &MyRegistrationUsecase{repo: repo, now: time.Now}
}

// ListMine 分页查询本人报名（纵深防御：过滤非本人记录）。
func (uc *MyRegistrationUsecase) ListMine(ctx context.Context, userID uuid.UUID, page, pageSize int) (*MyRegistrationListResult, error) {
	if page <= 0 || pageSize <= 0 || pageSize > 100 {
		return nil, ErrInvalidMiniappListParam
	}
	offset := (page - 1) * pageSize
	records, total, err := uc.repo.ListMyRegistrations(ctx, userID, offset, pageSize)
	if err != nil {
		return nil, err
	}
	res := &MyRegistrationListResult{
		List: make([]*MyRegistrationItem, 0, len(records)), Total: total, Page: page, PageSize: pageSize,
	}
	removed := int64(0)
	for _, rec := range records {
		if rec == nil || rec.Registration == nil || rec.Registration.UserID == nil || *rec.Registration.UserID != userID {
			removed++
			continue
		}
		res.List = append(res.List, buildMyRegistrationItem(rec))
	}
	if removed > 0 && res.Total >= removed {
		res.Total -= removed
	}
	return res, nil
}

// GetMine 查询本人报名详情；非本人按不存在处理。
func (uc *MyRegistrationUsecase) GetMine(ctx context.Context, userID, registrationID uuid.UUID) (*MyRegistrationDetail, error) {
	if registrationID == uuid.Nil {
		return nil, regbiz.ErrRegistrationNotFound
	}
	rec, err := uc.repo.GetMyRegistration(ctx, userID, registrationID)
	if err != nil {
		return nil, err
	}
	if rec == nil || rec.Registration == nil || rec.Registration.UserID == nil || *rec.Registration.UserID != userID {
		return nil, regbiz.ErrRegistrationNotFound
	}
	item := buildMyRegistrationItem(rec)
	deadline := item.MaterialDeadline
	readonly := rec.Registration.Status != regbiz.StatusActive ||
		(deadline != nil && uc.now().UTC().After(*deadline))
	materials := &MyRegistrationMaterials{
		RequiredTotal:  item.MaterialStatus.Total,
		RequiredDone:   item.MaterialStatus.Completed,
		Missing:        item.MaterialStatus.Missing,
		MaterialStatus: item.MaterialStatus,
	}
	if rec.Registration.ContactPhone != nil {
		materials.ContactPhone = *rec.Registration.ContactPhone
	}
	if rec.Form != nil {
		if rec.Form.ProgramName != nil {
			materials.ProgramName = *rec.Form.ProgramName
		}
		if rec.Form.TeacherName != nil {
			materials.TeacherName = *rec.Form.TeacherName
		}
	}
	if rec.Photo != nil && rec.Photo.Status == materialbiz.StatusActive && rec.Photo.Path != "" {
		materials.PhotoURL = staticMaterialURL(rec.Photo.Path)
		materials.PhotoFilename = rec.Photo.OriginalName
	}
	if rec.Audio != nil && rec.Audio.Status == materialbiz.StatusActive && rec.Audio.Path != "" {
		materials.AudioURL = staticMaterialURL(rec.Audio.Path)
		materials.AudioFilename = rec.Audio.OriginalName
	}
	return &MyRegistrationDetail{
		Item:             item,
		StatusDesc:       registrationStatusDesc(rec),
		MaterialReadonly: readonly,
		Materials:        materials,
	}, nil
}

func buildMyRegistrationItem(rec *MyRegistrationRecord) *MyRegistrationItem {
	item := &MyRegistrationItem{
		Record:         rec,
		PublicStatus:   publicRegistrationStatus(rec),
		MaterialStatus: materialbiz.EvaluateMaterialStatus(rec.Registration.ContactPhone, rec.Form, rec.Photo, rec.Audio),
	}
	if rec.Order != nil {
		item.OrderStatus = string(rec.Order.Status)
	}
	if rec.Event != nil && rec.Event.Timeline.MaterialCheckAt != nil {
		v := *rec.Event.Timeline.MaterialCheckAt
		item.MaterialDeadline = &v
	}
	return item
}

func publicRegistrationStatus(rec *MyRegistrationRecord) string {
	regStatus := rec.Registration.Status
	orderStatus := orderbiz.OrderStatus("")
	if rec.Order != nil {
		orderStatus = rec.Order.Status
	}
	switch {
	case regStatus == regbiz.StatusWithdrawn || orderStatus == orderbiz.StatusRefunded:
		return "refunded"
	case regStatus == regbiz.StatusActive && orderStatus == orderbiz.StatusPaid:
		return "paid"
	case regStatus == regbiz.StatusPendingPayment:
		return "pending_payment"
	case regStatus == regbiz.StatusCanceled:
		return "canceled"
	default:
		return string(regStatus)
	}
}

func registrationStatusDesc(rec *MyRegistrationRecord) string {
	switch publicRegistrationStatus(rec) {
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

func staticMaterialURL(path string) string {
	p := strings.TrimPrefix(strings.TrimSpace(path), "/")
	if p == "" {
		return ""
	}
	return "/static/" + p
}

// OrderQueryResult 是小程序订单状态查询结果。
type OrderQueryResult struct {
	Order          *orderbiz.Order
	RegistrationID *uuid.UUID
}

// OrderQueryUsecase 负责小程序本人订单状态查询。
type OrderQueryUsecase struct {
	orders orderbiz.OrderRepo
}

// NewOrderQueryUsecase 创建订单查询用例。
func NewOrderQueryUsecase(orders orderbiz.OrderRepo) *OrderQueryUsecase {
	return &OrderQueryUsecase{orders: orders}
}

// GetMine 查询本人订单状态；非本人/人工订单按不存在处理。
func (uc *OrderQueryUsecase) GetMine(ctx context.Context, userID, orderID uuid.UUID) (*OrderQueryResult, error) {
	if orderID == uuid.Nil {
		return nil, orderbiz.ErrOrderNotFound
	}
	order, err := uc.orders.FindByID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if order == nil || order.UserID == nil || *order.UserID != userID {
		return nil, orderbiz.ErrOrderNotFound
	}
	res := &OrderQueryResult{Order: order}
	for _, item := range order.Items {
		if item != nil && item.ItemType == orderbiz.ItemTypeRegistrationFee && item.RefID != nil {
			id := *item.RefID
			res.RegistrationID = &id
			break
		}
	}
	return res, nil
}

// CancelMine 取消本人待支付订单：先校验归属，再在同一事务内取消关联待支付报名单并释放名额。
func (uc *OrderQueryUsecase) CancelMine(ctx context.Context, userID, orderID uuid.UUID, reason *string) (*orderbiz.Order, error) {
	if _, err := uc.GetMine(ctx, userID, orderID); err != nil {
		return nil, err
	}
	canceled, _, err := uc.orders.CancelOrderWithRegistrations(ctx, orderID, reason, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	return canceled, nil
}
