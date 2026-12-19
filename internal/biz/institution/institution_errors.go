package institution

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
)

var (
	// ErrInstitutionNotFound 表示机构不存在。
	ErrInstitutionNotFound = errors.NotFound(institutionv1.ErrorReason_INSTITUTION_NOT_FOUND.String(), "机构不存在")
	// ErrInvalidInstitutionID 表示机构 ID 不是合法 UUID。
	ErrInvalidInstitutionID = errors.BadRequest(institutionv1.ErrorReason_INVALID_INSTITUTION_ID.String(), "机构 ID 不合法")
	// ErrInstitutionNameExists 表示机构名称已存在。
	ErrInstitutionNameExists = errors.Conflict(institutionv1.ErrorReason_INSTITUTION_NAME_EXISTS.String(), "机构名称已存在")
	// ErrInstitutionReferralCodeExists 表示机构推荐码已被占用。
	ErrInstitutionReferralCodeExists = errors.Conflict(institutionv1.ErrorReason_INSTITUTION_REFERRAL_CODE_EXISTS.String(), "机构推荐码已被占用")
	// ErrInvalidInstitutionStatus 表示机构状态值非法或状态流转不允许。
	ErrInvalidInstitutionStatus = errors.BadRequest(institutionv1.ErrorReason_INVALID_INSTITUTION_STATUS.String(), "机构状态不合法或不允许该状态流转")
	// ErrInstitutionNotActive 表示机构未处于 active 状态，不能参与归属或提现。
	ErrInstitutionNotActive = errors.BadRequest(institutionv1.ErrorReason_INSTITUTION_NOT_ACTIVE.String(), "机构未处于正常状态")
	// ErrInvalidInstitutionParameter 表示机构字段校验失败。
	ErrInvalidInstitutionParameter = errors.BadRequest(institutionv1.ErrorReason_INVALID_INSTITUTION_PARAMETER.String(), "机构字段不合法")
)

// invalidInstitutionParam 构造带具体说明的参数校验错误。
func invalidInstitutionParam(format string, args ...any) error {
	return errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
