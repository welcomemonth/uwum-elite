package institution

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
)

var (
	// ErrInstitutionRateNotFound 表示指定赛事×机构的专属返点比例不存在。
	ErrInstitutionRateNotFound = errors.NotFound(
		institutionv1.ErrorReason_INSTITUTION_RATE_NOT_FOUND.String(), "赛事专属返点比例不存在")
	// ErrInvalidInstitutionRateParameter 表示赛事专属返点比例的 ID 或比例值不合法。
	ErrInvalidInstitutionRateParameter = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String(), "赛事专属返点比例参数不合法")
)

// invalidRateParam 构造带具体说明的返点比例参数校验错误。
func invalidRateParam(format string, args ...any) error {
	return errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_RATE_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
