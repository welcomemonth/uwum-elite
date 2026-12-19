package institution

import (
	"github.com/go-kratos/kratos/v3/errors"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
)

var (
	// ErrInstitutionCommissionNotFound 表示返点佣金记录不存在。
	ErrInstitutionCommissionNotFound = errors.NotFound(
		institutionv1.ErrorReason_INSTITUTION_COMMISSION_NOT_FOUND.String(), "返点佣金记录不存在",
	)
	// ErrInvalidInstitutionCommissionID 表示佣金 ID 不是合法 UUID。
	ErrInvalidInstitutionCommissionID = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_COMMISSION_ID.String(), "返点佣金 ID 不合法",
	)
	// ErrInvalidInstitutionCommissionParameter 表示佣金参数校验失败。
	ErrInvalidInstitutionCommissionParameter = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_COMMISSION_PARAMETER.String(), "返点佣金参数不合法",
	)
	// ErrInstitutionCommissionNotReversible 表示佣金当前状态不允许冲正。
	ErrInstitutionCommissionNotReversible = errors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_COMMISSION_NOT_REVERSIBLE.String(), "返点佣金当前状态不允许冲正",
	)
	// ErrInstitutionCommissionNotAdjustable 表示佣金当前状态不允许调整金额。
	ErrInstitutionCommissionNotAdjustable = errors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_COMMISSION_NOT_ADJUSTABLE.String(), "返点佣金当前状态不允许调整金额",
	)
)

// commissionParamError 构造带具体说明的返点佣金参数校验错误。
func commissionParamError(msg string) error {
	return errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_COMMISSION_PARAMETER.String(),
		msg,
	)
}
