package payment

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/google/uuid"
	biz "github.com/welcomemonth/uwum-elite/internal/biz"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	"github.com/welcomemonth/uwum-elite/pkg/audit"
	"github.com/welcomemonth/uwum-elite/pkg/conv"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// 流水类型枚举。
const (
	TypePay    = "pay"
	TypeRefund = "refund"
)

// 流水状态枚举。
const (
	StatusSuccess = "success"
	StatusFailed  = "failed"
	StatusClosed  = "closed"
)

// Payment 是支付流水领域模型。
type Payment struct {
	ID            uuid.UUID
	OrderID       uuid.UUID
	Type          string
	PrepayID      *string
	TransactionID *string
	RefundID      *string
	Amount        int64
	Status        string
	RawCallback   *string
	NotifiedAt    *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// PaymentRepo 是支付流水的持久化接口，由 data 层实现。
type PaymentRepo interface {
	FindByID(context.Context, uuid.UUID) (*Payment, error)
	FindByTransactionID(context.Context, string) (*Payment, error)
	ListPayments(context.Context, ...biz.ListOption) ([]*Payment, error)
	// RecordPayment 在同一事务内写入流水；成功支付会同步推进订单与关联报名单；
	// 交易号重复时幂等返回已有流水（created=false）。
	RecordPayment(context.Context, *Payment, time.Time) (*Payment, bool, error)
	// RecordClosedPayment 用于微信 CLOSED/REVOKED/PAYERROR 回调：同事务写关闭/失败流水、
	// 取消待支付订单并取消关联待支付报名单、释放名额；交易号重复时幂等返回已有流水。
	RecordClosedPayment(context.Context, *Payment, time.Time) (*Payment, bool, error)
}

// PaymentUsecase 负责支付流水与微信支付预下单/查单的业务规则。
type PaymentUsecase struct {
	repo     PaymentRepo
	orders   orderbiz.OrderRepo
	gateway  wechatpay.PaymentGateway
	payer    PayerResolver
	options  PrepayOptions
	recorder audit.Recorder
	logger   *slog.Logger

	// prepayMu 串行化本进程内的预下单，保证同一订单并发请求只调用一次网关。
	prepayMu sync.Mutex
}

// NewPaymentUsecase 创建支付用例。
func NewPaymentUsecase(
	repo PaymentRepo,
	orders orderbiz.OrderRepo,
	gateway wechatpay.PaymentGateway,
	payer PayerResolver,
	options PrepayOptions,
	recorder audit.Recorder,
	logger *slog.Logger,
) *PaymentUsecase {
	return &PaymentUsecase{
		repo:     repo,
		orders:   orders,
		gateway:  gateway,
		payer:    payer,
		options:  options,
		recorder: recorder,
		logger:   logger,
	}
}

// ListPayments 按给定的过滤、排序、分页条件查询流水列表。
func (uc *PaymentUsecase) ListPayments(ctx context.Context, opts ...biz.ListOption) ([]*Payment, error) {
	return uc.repo.ListPayments(ctx, opts...)
}

// GetPayment 按 ID 查询流水。
func (uc *PaymentUsecase) GetPayment(ctx context.Context, id uuid.UUID) (*Payment, error) {
	return uc.repo.FindByID(ctx, id)
}

// NotifyPayment 处理支付结果回调：
// 1. 交易号幂等：已存在则直接返回原流水；
// 2. 校验订单存在且为待支付；
// 3. 成功回调要求金额与订单金额一致；
// 4. 入账由 data 层事务完成（成功时同步订单 paid、关联报名单 active）。
func (uc *PaymentUsecase) NotifyPayment(ctx context.Context, p *Payment) (*Payment, error) {
	if !uc.options.AllowMockNotify {
		return nil, ErrPaymentMockNotifyDisabled
	}
	if p == nil {
		return nil, invalidPaymentParam("支付回调信息不能为空")
	}
	if p.OrderID == uuid.Nil {
		return nil, invalidPaymentParam("order_id 不能为空")
	}
	if p.Type == "" {
		p.Type = TypePay
	}
	if p.Type != TypePay {
		return nil, invalidPaymentParam("支付回调仅支持 pay 类型")
	}
	txID := conv.TrimStringPtr(p.TransactionID)
	if txID == nil {
		return nil, invalidPaymentParam("transaction_id 不能为空")
	}
	p.TransactionID = txID
	switch p.Status {
	case StatusSuccess, StatusFailed, StatusClosed:
	default:
		return nil, invalidPaymentParam("流水状态必须是 success、failed、closed 之一")
	}
	if p.Amount < 0 {
		return nil, invalidPaymentParam("金额不能为负数")
	}
	p.PrepayID = conv.TrimStringPtr(p.PrepayID)
	p.RefundID = conv.TrimStringPtr(p.RefundID)
	if p.RawCallback != nil {
		v := strings.TrimSpace(*p.RawCallback)
		if v == "" {
			p.RawCallback = nil
		} else {
			p.RawCallback = &v
		}
	}

	// 交易号幂等：不依赖订单当前状态，重放回调返回首次流水
	if existing, err := uc.repo.FindByTransactionID(ctx, *txID); err == nil {
		return existing, nil
	} else if !errors.Is(err, ErrPaymentNotFound) {
		return nil, err
	}

	order, err := uc.orders.FindByID(ctx, p.OrderID)
	if err != nil {
		return nil, err
	}
	if order.Status != orderbiz.StatusPendingPayment {
		return nil, ErrInvalidPaymentStatus
	}
	if p.Status == StatusSuccess && p.Amount != order.Amount {
		return nil, invalidPaymentParam("支付金额与订单金额不一致")
	}

	now := time.Now().UTC()
	p.NotifiedAt = &now
	payment, created, err := uc.repo.RecordPayment(ctx, p, now)
	if err != nil {
		// 并发回调导致的唯一约束冲突：返回已入账流水
		if errors.Is(err, ErrPaymentTransactionDuplicate) {
			if existing, ferr := uc.repo.FindByTransactionID(ctx, *txID); ferr == nil {
				return existing, nil
			}
		}
		return nil, err
	}
	if created {
		detail := map[string]any{
			"order_id": payment.OrderID.String(), "transaction_id": payment.TransactionID,
			"type": payment.Type, "amount": payment.Amount, "status": payment.Status,
		}
		audit.Emit(ctx, uc.recorder, audit.NewEntry(ctx, audit.ActionPaymentNotify, "payment", payment.ID.String(),
			audit.Change(nil, detail)))
	}
	return payment, nil
}
