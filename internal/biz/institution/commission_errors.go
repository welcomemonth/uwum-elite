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
)
