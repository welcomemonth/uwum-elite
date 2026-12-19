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
