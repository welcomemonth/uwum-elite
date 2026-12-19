package order

import (
	"context"
	"crypto/rand"
	"math/big"
	"strings"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
)

// 订单状态枚举，与数据库及接口层的 lowercase 字符串保持一致。
const (
	StatusPendingPayment OrderStatus = "pending_payment"
	StatusPaid           OrderStatus = "paid"
	StatusCanceled       OrderStatus = "canceled"
	StatusRefunding      OrderStatus = "refunding"
	StatusRefunded       OrderStatus = "refunded"
)

// 订单来源枚举。
const (
	SourceMiniapp = "miniapp"
	SourceManual  = "manual"
)

// 订单明细类型枚举。
const (
	ItemTypeRegistrationFee = "registration_fee"
	ItemTypeAddOn           = "add_on"
)

// 取消原因枚举。
const (
	CancelReasonUserCancel = "user_cancel"
	CancelReasonPayFailed  = "pay_failed"
	CancelReasonSystem     = "system"
)

// maxOrderNoAttempts 是订单号冲突时的最大重试次数。
const maxOrderNoAttempts = 5

// DefaultOrderExpireMinutes 是待支付订单默认有效期（分钟）；与小程序报名下单保持一致。
const DefaultOrderExpireMinutes = 15

// OrderStatus 是订单状态。
type OrderStatus string

// Order 是订单领域模型。
type Order struct {
	ID               uuid.UUID
	OrderNo          string
	UserID           *uuid.UUID
	Source           string
	Status           OrderStatus
	Amount           int64
	RequestID        *string
	PrepayID         *string
	ExpireAt         *time.Time
	PaidAt           *time.Time
	CanceledAt       *time.Time
	CancelReason     *string
	CreatedByAdminID *uuid.UUID
	Items            []*OrderItem
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// OrderItem 是订单明细（只追加）。
type OrderItem struct {
	ID           uuid.UUID
	OrderID      uuid.UUID
	ItemType     string
	RefID        *uuid.UUID
	NameSnapshot string
	UnitPrice    int64
	Quantity     int
	Amount       int64
	CreatedAt    time.Time
}

// OrderRepo 是订单的持久化接口，由 data 层实现。
type OrderRepo interface {
	FindByID(context.Context, uuid.UUID) (*Order, error)
	FindByOrderNo(context.Context, string) (*Order, error)
	FindByUserAndRequest(context.Context, uuid.UUID, string) (*Order, error)
	ListOrders(context.Context, ...biz.ListOption) ([]*Order, error)
	// ListExpiredPendingOrders 查询已超过有效期的 pending_payment 订单：
	// expire_at <= now；expire_at 为空时按 created_at + DefaultOrderExpireMinutes 计算。
	ListExpiredPendingOrders(ctx context.Context, now time.Time, limit int) ([]*Order, error)
	// CreateOrder 在同一事务内写入订单与全部明细，约束冲突映射为领域错误。
	CreateOrder(context.Context, *Order) (*Order, error)
	// SetPrepayID 仅在 pending_payment 且 prepay_id 为空时写入微信预支付单号；
	// 返回生效的 prepay_id 与本次是否实际写入（false 表示已存在并复用）。
	SetPrepayID(context.Context, uuid.UUID, string) (string, bool, error)
	// PayOrder 将 pending_payment 订单置为 paid。
	PayOrder(context.Context, uuid.UUID, time.Time) (*Order, error)
	// CancelOrder 将 pending_payment 订单置为 canceled（已取消时幂等返回）。
	CancelOrder(context.Context, uuid.UUID, *string, time.Time) (*Order, error)
	// CancelOrderWithRegistrations 在同一事务内取消 pending_payment 订单，
	// 同时取消关联的待支付报名单并释放名额；返回被取消的报名单 ID 列表（已取消时幂等返回空列表）。
	CancelOrderWithRegistrations(context.Context, uuid.UUID, *string, time.Time) (*Order, []uuid.UUID, error)
	// RefreshPrepayID 仅当订单仍为 pending_payment 且当前 prepay_id 等于 expectedOld 时替换为新 prepay_id；
	// 若已被其他请求写入新值则返回已有 prepay_id 且 saved=false，用于过期 prepay_id 刷新。
	RefreshPrepayID(ctx context.Context, id uuid.UUID, expectedOld, prepayID string) (string, bool, error)
}

// OrderUsecase 负责订单的业务规则与状态流转。
type OrderUsecase struct {
	repo     OrderRepo
	recorder audit.Recorder
}

// NewOrderUsecase 创建订单用例。
func NewOrderUsecase(repo OrderRepo, recorder audit.Recorder) *OrderUsecase {
	return &OrderUsecase{repo: repo, recorder: recorder}
}

// orderAuditView 提取订单审计摘要。
func orderAuditView(o *Order) map[string]any {
	return map[string]any{
		"order_no": o.OrderNo, "user_id": o.UserID, "source": o.Source,
		"status": string(o.Status), "amount": o.Amount, "item_count": len(o.Items),
	}
}

// ListOrders 按给定的过滤、排序、分页条件查询订单列表。
func (uc *OrderUsecase) ListOrders(ctx context.Context, opts ...biz.ListOption) ([]*Order, error) {
	return uc.repo.ListOrders(ctx, opts...)
}

// GetOrder 按 ID 查询订单。
func (uc *OrderUsecase) GetOrder(ctx context.Context, id uuid.UUID) (*Order, error) {
	return uc.repo.FindByID(ctx, id)
}

// CreateOrder 创建订单：校验来源与明细，服务端计算明细金额与订单总额，
// 固定为 pending_payment；同用户同 request_id 幂等返回已有订单。
func (uc *OrderUsecase) CreateOrder(ctx context.Context, o *Order) (*Order, error) {
	if o == nil {
		return nil, invalidOrderParam("订单信息不能为空")
	}
	if o.Source == "" {
		o.Source = SourceMiniapp
	}
	switch o.Source {
	case SourceMiniapp, SourceManual:
	default:
		return nil, invalidOrderParam("订单来源必须是 miniapp、manual 之一")
	}
	o.RequestID = conv.TrimStringPtr(o.RequestID)
	if o.RequestID != nil && o.UserID == nil {
		return nil, invalidOrderParam("携带 request_id 时必须提供 user_id")
	}
	if len(o.Items) == 0 {
		return nil, invalidOrderParam("订单至少需要一条明细")
	}

	seen := make(map[string]struct{})
	total := int64(0)
	for i, it := range o.Items {
		if it == nil {
			return nil, invalidOrderParam("第 %d 条明细为空", i+1)
		}
		switch it.ItemType {
		case ItemTypeRegistrationFee, ItemTypeAddOn:
		default:
			return nil, invalidOrderParam("明细类型必须是 registration_fee、add_on 之一")
		}
		it.NameSnapshot = strings.TrimSpace(it.NameSnapshot)
		if it.NameSnapshot == "" {
			return nil, invalidOrderParam("明细名称不能为空")
		}
		if it.UnitPrice < 0 {
			return nil, invalidOrderParam("明细单价不能为负数")
		}
		if it.Quantity <= 0 {
			return nil, invalidOrderParam("明细数量必须为正整数")
		}
		if it.RefID != nil {
			key := it.ItemType + ":" + it.RefID.String()
			if _, dup := seen[key]; dup {
				return nil, ErrOrderItemDuplicate
			}
			seen[key] = struct{}{}
		}
		it.Amount = it.UnitPrice * int64(it.Quantity)
		total += it.Amount
	}

	// 幂等：同用户同 request_id 返回已有订单
	if o.UserID != nil && o.RequestID != nil {
		existing, err := uc.repo.FindByUserAndRequest(ctx, *o.UserID, *o.RequestID)
		if err == nil {
			return existing, nil
		}
		if !errors.Is(err, ErrOrderNotFound) {
			return nil, err
		}
	}

	// 服务端固定字段
	o.Amount = total
	o.Status = StatusPendingPayment
	o.PrepayID = nil
	o.PaidAt = nil
	o.CanceledAt = nil
	o.CancelReason = nil
	if o.ExpireAt == nil {
		expire := time.Now().UTC().Add(DefaultOrderExpireMinutes * time.Minute)
		o.ExpireAt = &expire
	}

	for i := 0; i < maxOrderNoAttempts; i++ {
		no, err := generateOrderNo()
		if err != nil {
			return nil, err
		}
		o.OrderNo = no
		created, err := uc.repo.CreateOrder(ctx, o)
		if err == nil {
			audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionOrderCreate, "order", created.ID.String(),
				audit.Change(nil, orderAuditView(created))))
			return created, nil
		}
		if errors.Is(err, ErrOrderNoConflict) {
			continue
		}
		return nil, err
	}
	return nil, ErrOrderNoConflict
}

// PayOrder 将待支付订单确认为已支付。
func (uc *OrderUsecase) PayOrder(ctx context.Context, id uuid.UUID) (*Order, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status != StatusPendingPayment {
		return nil, invalidOrderStatus("只有待支付订单可以确认支付，当前状态：%s", current.Status)
	}
	updated, err := uc.repo.PayOrder(ctx, id, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionOrderPay, "order", id.String(),
		audit.Change(
			map[string]any{"status": string(current.Status)},
			map[string]any{"status": string(updated.Status)},
		)))
	return updated, nil
}

// CancelOrder 取消待支付订单；已取消订单幂等返回且不改写首次取消原因。
func (uc *OrderUsecase) CancelOrder(ctx context.Context, id uuid.UUID, reason *string) (*Order, error) {
	current, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if current.Status == StatusCanceled {
		return current, nil
	}
	if current.Status != StatusPendingPayment {
		return nil, invalidOrderStatus("只有待支付订单可以取消，当前状态：%s", current.Status)
	}
	reason = conv.TrimStringPtr(reason)
	if reason != nil {
		switch *reason {
		case CancelReasonUserCancel, CancelReasonPayFailed, CancelReasonSystem:
		default:
			return nil, invalidOrderParam("取消原因必须是 user_cancel、pay_failed、system 之一")
		}
	}
	updated, err := uc.repo.CancelOrder(ctx, id, reason, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	after := map[string]any{"status": string(updated.Status)}
	if updated.CancelReason != nil {
		after["cancel_reason"] = *updated.CancelReason
	}
	audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionOrderCancel, "order", id.String(),
		audit.Change(
			map[string]any{"status": string(current.Status)},
			after,
		)))
	return updated, nil
}

// GenerateOrderNo 生成 22 位数字订单号，供跨模块下单事务复用同一格式。
func GenerateOrderNo() (string, error) {
	return generateOrderNo()
}

// generateOrderNo 生成 22 位数字订单号：14 位时间 + 8 位随机数。
func generateOrderNo() (string, error) {
	const randomDigits = 8
	max := big.NewInt(10)
	var b strings.Builder
	b.WriteString(time.Now().Format("20060102150405"))
	for i := 0; i < randomDigits; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b.WriteByte(byte('0' + n.Int64()))
	}
	return b.String(), nil
}
