package refund

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	refundv1 "github.com/welcomemonth/uwum-elite/api/refund/v1"
)

var (
	// ErrRefundTicketNotFound 表示退款工单不存在。
	ErrRefundTicketNotFound = errors.NotFound(refundv1.ErrorReason_REFUND_TICKET_NOT_FOUND.String(), "退款工单不存在")
	// ErrInvalidRefundTicketID 表示退款工单 ID 不是合法 UUID。
	ErrInvalidRefundTicketID = errors.BadRequest(refundv1.ErrorReason_INVALID_REFUND_TICKET_ID.String(), "退款工单 ID 不合法")
	// ErrRefundTicketAlreadyExists 表示该订单已有进行中的退款工单。
	ErrRefundTicketAlreadyExists = errors.Conflict(refundv1.ErrorReason_REFUND_TICKET_ALREADY_EXISTS.String(), "该订单已有进行中的退款工单")
	// ErrRefundTicketNoConflict 表示工单号生成冲突。
	ErrRefundTicketNoConflict = errors.Conflict(refundv1.ErrorReason_REFUND_TICKET_NO_CONFLICT.String(), "退款工单号生成冲突")
	// ErrInvalidRefundTicketStatus 表示工单或订单当前状态不允许该操作。
	ErrInvalidRefundTicketStatus = errors.BadRequest(refundv1.ErrorReason_INVALID_REFUND_TICKET_STATUS.String(), "退款工单当前状态不允许该操作")
	// ErrRefundGatewayFailed 表示微信退款网关调用失败（工单已回退 refund_failed，可重试）。
	ErrRefundGatewayFailed = errors.ServiceUnavailable(refundv1.ErrorReason_REFUND_GATEWAY_FAILED.String(), "微信退款网关调用失败")
	// ErrRefundNotifyRejected 表示微信退款回调验签/解密或必要字段校验失败。
	ErrRefundNotifyRejected = errors.Unauthorized(refundv1.ErrorReason_REFUND_NOTIFY_REJECTED.String(), "微信退款回调验签或解密失败")
	// ErrRefundAmountMismatch 表示退款回调金额或订单号与工单不一致。
	ErrRefundAmountMismatch = errors.BadRequest(refundv1.ErrorReason_REFUND_AMOUNT_MISMATCH.String(), "退款回调金额与工单不一致")
	// ErrRefundIDConflict 表示微信退款单号与工单已持久化的单号或其他工单冲突。
	ErrRefundIDConflict = errors.Conflict(refundv1.ErrorReason_REFUND_ID_CONFLICT.String(), "微信退款单号冲突")
	// ErrRefundMockCompleteDisabled 表示非 mock/dev 环境不允许调用后台模拟退款完成接口。
	ErrRefundMockCompleteDisabled = errors.Forbidden(refundv1.ErrorReason_REFUND_MOCK_COMPLETE_DISABLED.String(), "模拟退款完成仅在本地/测试环境开放")
)

// invalidRefundParam 构造参数校验错误。
func invalidRefundParam(format string, args ...any) error {
	return errors.BadRequest(
		refundv1.ErrorReason_INVALID_REFUND_TICKET_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// invalidRefundStatus 构造状态流转错误。
func invalidRefundStatus(format string, args ...any) error {
	return errors.BadRequest(
		refundv1.ErrorReason_INVALID_REFUND_TICKET_STATUS.String(),
		fmt.Sprintf(format, args...),
	).WithCause(ErrInvalidRefundTicketStatus)
}
