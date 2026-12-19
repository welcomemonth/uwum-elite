package payment

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	paymentv1 "github.com/welcomemonth/uwum-elite/api/payment/v1"
)

var (
	// ErrPaymentNotFound 表示支付流水不存在。
	ErrPaymentNotFound = errors.NotFound(paymentv1.ErrorReason_PAYMENT_NOT_FOUND.String(), "支付流水不存在")
	// ErrInvalidPaymentID 表示支付流水 ID 不是合法 UUID。
	ErrInvalidPaymentID = errors.BadRequest(paymentv1.ErrorReason_INVALID_PAYMENT_ID.String(), "支付流水 ID 不合法")
	// ErrInvalidPaymentStatus 表示订单当前状态不允许支付入账。
	ErrInvalidPaymentStatus = errors.BadRequest(paymentv1.ErrorReason_INVALID_PAYMENT_STATUS.String(), "订单当前状态不允许支付入账")
	// ErrPaymentTransactionDuplicate 表示交易号或退款单号重复。
	ErrPaymentTransactionDuplicate = errors.Conflict(paymentv1.ErrorReason_PAYMENT_TRANSACTION_DUPLICATE.String(), "交易号或退款单号重复")
)

// invalidPaymentParam 构造参数校验错误。
func invalidPaymentParam(format string, args ...any) error {
	return errors.BadRequest(
		paymentv1.ErrorReason_INVALID_PAYMENT_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
