package institution

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
)

var (
	// ErrInstitutionAccountNotFound 表示机构账号不存在。
	ErrInstitutionAccountNotFound = errors.NotFound(institutionv1.ErrorReason_INSTITUTION_ACCOUNT_NOT_FOUND.String(), "机构账号不存在")
	// ErrInvalidInstitutionAccountID 表示机构账号 ID 不是合法 UUID。
	ErrInvalidInstitutionAccountID = errors.BadRequest(institutionv1.ErrorReason_INVALID_INSTITUTION_ACCOUNT_ID.String(), "机构账号 ID 不合法")
	// ErrInvalidInstitutionAccountParameter 表示机构账号字段校验失败。
	ErrInvalidInstitutionAccountParameter = errors.BadRequest(institutionv1.ErrorReason_INVALID_INSTITUTION_ACCOUNT_PARAMETER.String(), "机构账号字段不合法")
	// ErrInstitutionAccountPhoneExists 表示机构登录手机号已被占用。
	ErrInstitutionAccountPhoneExists = errors.Conflict(institutionv1.ErrorReason_INSTITUTION_ACCOUNT_PHONE_EXISTS.String(), "登录手机号已存在")
	// ErrInstitutionAccountDisabled 表示机构账号已停用。
	ErrInstitutionAccountDisabled = errors.Forbidden(institutionv1.ErrorReason_INSTITUTION_ACCOUNT_DISABLED.String(), "机构账号已停用")
	// ErrInvalidInstitutionCredentials 机构登录失败（不区分手机号不存在与密码错误）。
	ErrInvalidInstitutionCredentials = errors.Unauthorized(institutionv1.ErrorReason_INVALID_INSTITUTION_CREDENTIALS.String(), "手机号或密码错误")
	// ErrInstitutionDisabled 表示所属机构已停用，禁止登录/访问。
	ErrInstitutionDisabled = errors.Forbidden(institutionv1.ErrorReason_INSTITUTION_DISABLED.String(), "机构已停用")
)

// invalidInstitutionAccountParam 构造带具体说明的参数校验错误。
func invalidInstitutionAccountParam(format string, args ...any) error {
	return errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_ACCOUNT_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
