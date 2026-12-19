package order

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	orderv1 "github.com/welcomemonth/uwum-elite/api/order/v1"
)

var (
	// ErrOrderNotFound 表示订单不存在。
	ErrOrderNotFound = errors.NotFound(orderv1.ErrorReason_ORDER_NOT_FOUND.String(), "订单不存在")
	// ErrInvalidOrderID 表示订单 ID 不是合法 UUID。
	ErrInvalidOrderID = errors.BadRequest(orderv1.ErrorReason_INVALID_ORDER_ID.String(), "订单 ID 不合法")
	// ErrInvalidOrderStatus 表示订单当前状态不允许该操作。
	ErrInvalidOrderStatus = errors.BadRequest(orderv1.ErrorReason_INVALID_ORDER_STATUS.String(), "订单当前状态不允许该操作")
	// ErrOrderRequestDuplicate 表示同用户相同 request_id 已有订单。
	ErrOrderRequestDuplicate = errors.Conflict(orderv1.ErrorReason_ORDER_REQUEST_DUPLICATE.String(), "重复的订单请求")
	// ErrOrderItemDuplicate 表示同一订单内同类型同 ref_id 明细重复。
	ErrOrderItemDuplicate = errors.Conflict(orderv1.ErrorReason_ORDER_ITEM_DUPLICATE.String(), "订单明细重复")
	// ErrOrderNoConflict 表示订单号生成冲突。
	ErrOrderNoConflict = errors.Conflict(orderv1.ErrorReason_ORDER_NO_CONFLICT.String(), "订单号生成冲突")
)

// invalidOrderParam 构造参数校验错误。
func invalidOrderParam(format string, args ...any) error {
	return errors.BadRequest(
		orderv1.ErrorReason_INVALID_ORDER_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// invalidOrderStatus 构造状态流转错误。
func invalidOrderStatus(format string, args ...any) error {
	return errors.BadRequest(
		orderv1.ErrorReason_INVALID_ORDER_STATUS.String(),
		fmt.Sprintf(format, args...),
	)
}
