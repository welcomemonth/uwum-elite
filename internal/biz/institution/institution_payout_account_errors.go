package institution

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
)

var (
	// ErrInstitutionPayoutAccountNotFound 表示机构收款账户不存在（含跨机构越权访问）。
	ErrInstitutionPayoutAccountNotFound = errors.NotFound(
		institutionv1.ErrorReason_INSTITUTION_PAYOUT_ACCOUNT_NOT_FOUND.String(), "机构收款账户不存在")
	// ErrInvalidInstitutionPayoutAccountID 表示收款账户 ID 不是合法 UUID。
	ErrInvalidInstitutionPayoutAccountID = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_PAYOUT_ACCOUNT_ID.String(), "收款账户 ID 不合法")
	// ErrInvalidInstitutionPayoutAccountParameter 表示收款账户字段校验失败。
	ErrInvalidInstitutionPayoutAccountParameter = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_PAYOUT_ACCOUNT_PARAMETER.String(), "收款账户字段不合法")
	// ErrInstitutionPayoutAccountDisabled 表示收款账户已停用，不能更新或设为默认。
	ErrInstitutionPayoutAccountDisabled = errors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_PAYOUT_ACCOUNT_DISABLED.String(), "收款账户已停用")
	// ErrInstitutionPayoutAccountDefaultConflict 表示默认收款账户部分唯一约束冲突。
	ErrInstitutionPayoutAccountDefaultConflict = errors.Conflict(
		institutionv1.ErrorReason_INSTITUTION_PAYOUT_ACCOUNT_DEFAULT_CONFLICT.String(), "默认收款账户冲突")
)

// invalidPayoutParam 构造带具体说明的收款账户参数校验错误。
func invalidPayoutParam(format string, args ...any) error {
	return errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_PAYOUT_ACCOUNT_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
