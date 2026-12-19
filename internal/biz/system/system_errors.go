package system

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	systemv1 "github.com/welcomemonth/uwum-elite/api/system/v1"
)

var (
	// ErrContentNotFound 表示内容 key 未注册。
	ErrContentNotFound = errors.NotFound(systemv1.ErrorReason_CONTENT_NOT_FOUND.String(), "内容 key 未注册")
	// ErrCSTicketNotFound 表示客服工单不存在。
	ErrCSTicketNotFound = errors.NotFound(systemv1.ErrorReason_CS_TICKET_NOT_FOUND.String(), "客服工单不存在")
	// ErrInvalidCSTicketID 表示工单 ID 不是合法 UUID。
	ErrInvalidCSTicketID = errors.BadRequest(systemv1.ErrorReason_INVALID_CS_TICKET_ID.String(), "客服工单 ID 不合法")
	// ErrInvalidCSTicketStatus 表示工单流转状态不合法。
	ErrInvalidCSTicketStatus = errors.BadRequest(systemv1.ErrorReason_INVALID_CS_TICKET_STATUS.String(), "客服工单状态流转不合法")
)

func invalidContentParam(format string, args ...any) error {
	return errors.BadRequest(systemv1.ErrorReason_INVALID_CONTENT_PARAMETER.String(), fmt.Sprintf(format, args...))
}

func invalidAdminLogParam(format string, args ...any) error {
	return errors.BadRequest(systemv1.ErrorReason_INVALID_ADMIN_LOG_PARAMETER.String(), fmt.Sprintf(format, args...))
}

func invalidCSTicketParam(format string, args ...any) error {
	return errors.BadRequest(systemv1.ErrorReason_INVALID_CS_TICKET_PARAMETER.String(), fmt.Sprintf(format, args...))
}
