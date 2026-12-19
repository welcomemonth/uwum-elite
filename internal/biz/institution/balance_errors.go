package institution

import (
	"github.com/go-kratos/kratos/v3/errors"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
)

var (
	// ErrInstitutionBalanceNotFound 表示机构余额记录不存在。
	ErrInstitutionBalanceNotFound = errors.NotFound(
		institutionv1.ErrorReason_INSTITUTION_BALANCE_NOT_FOUND.String(), "机构余额记录不存在",
	)
	// ErrInvalidInstitutionBalanceParameter 表示余额参数校验失败。
	ErrInvalidInstitutionBalanceParameter = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_BALANCE_PARAMETER.String(), "机构余额参数不合法",
	)
	// ErrInstitutionBalanceInsufficient 表示对应桶余额不足（透支保护）。
	ErrInstitutionBalanceInsufficient = errors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_BALANCE_INSUFFICIENT.String(), "机构余额不足",
	)
	// ErrInvalidInstitutionBalanceChangeType 表示余额变动类型不合法。
	ErrInvalidInstitutionBalanceChangeType = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_BALANCE_CHANGE_TYPE.String(), "机构余额变动类型不合法",
	)
	// ErrInstitutionCommissionNotCancelable 表示佣金当前状态不允许取消。
	ErrInstitutionCommissionNotCancelable = errors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_COMMISSION_NOT_CANCELABLE.String(), "返点佣金当前状态不允许取消",
	)
)
