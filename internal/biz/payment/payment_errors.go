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
	// ErrPaymentOrderExpired 表示订单已超过 expire_at 有效期，未支付订单已取消。
	ErrPaymentOrderExpired = errors.Conflict(paymentv1.ErrorReason_PAYMENT_ORDER_EXPIRED.String(), "订单已过期")
	// ErrPaymentOpenIDMissing 表示订单用户未绑定微信小程序 openid。
	ErrPaymentOpenIDMissing = errors.BadRequest(paymentv1.ErrorReason_PAYMENT_OPENID_MISSING.String(), "订单用户未绑定微信小程序 openid")
	// ErrPaymentGatewayFailed 表示微信支付网关调用失败。
	ErrPaymentGatewayFailed = errors.ServiceUnavailable(paymentv1.ErrorReason_PAYMENT_GATEWAY_FAILED.String(), "微信支付网关调用失败")
	// ErrPaymentMockNotifyDisabled 表示非 mock/dev 环境不允许调用后台模拟支付回调。
	ErrPaymentMockNotifyDisabled = errors.Forbidden(paymentv1.ErrorReason_PAYMENT_MOCK_NOTIFY_DISABLED.String(), "模拟支付回调仅在本地/测试环境开放")
	// ErrPaymentNotifyRejected 表示微信支付回调验签/解密/解密后资源格式校验失败。
	ErrPaymentNotifyRejected = errors.Unauthorized(paymentv1.ErrorReason_PAYMENT_NOTIFY_REJECTED.String(), "微信支付回调验签或解密失败")
	// ErrPaymentAmountMismatch 表示微信支付回调/查单金额与订单金额不一致。
	ErrPaymentAmountMismatch = errors.BadRequest(paymentv1.ErrorReason_PAYMENT_AMOUNT_MISMATCH.String(), "支付金额与订单金额不一致")
	// ErrProfitSharingDisabled 表示微信支付分账能力开关未开启。
	ErrProfitSharingDisabled = errors.Forbidden(paymentv1.ErrorReason_PROFIT_SHARING_DISABLED.String(), "微信支付分账能力未开启")
)

// invalidPaymentParam 构造参数校验错误。
func invalidPaymentParam(format string, args ...any) error {
	return errors.BadRequest(
		paymentv1.ErrorReason_INVALID_PAYMENT_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
