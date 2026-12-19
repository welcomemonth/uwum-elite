package material

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	materialv1 "github.com/welcomemonth/uwum-elite/api/material/v1"
)

var (
	// ErrMaterialDeadlinePassed 表示已过资料上传截止时间，资料只读。
	ErrMaterialDeadlinePassed = errors.BadRequest(materialv1.ErrorReason_MATERIAL_DEADLINE_PASSED.String(), "已过资料上传截止时间")
	// ErrInvalidMaterialStatus 表示报名当前状态不允许修改资料。
	ErrInvalidMaterialStatus = errors.BadRequest(materialv1.ErrorReason_INVALID_MATERIAL_STATUS.String(), "报名状态不允许修改资料")
	// ErrInvalidMaterialKind 表示资料类型不是 photo / audio。
	ErrInvalidMaterialKind = errors.BadRequest(materialv1.ErrorReason_INVALID_MATERIAL_KIND.String(), "资料类型必须是 photo、audio 之一")
	// ErrInvalidMaterialFile 表示上传文件不合法。
	ErrInvalidMaterialFile = errors.BadRequest(materialv1.ErrorReason_INVALID_MATERIAL_FILE.String(), "上传文件不合法")
	// ErrMaterialActiveConflict 表示同一报名同一资料类型存在并发 active 冲突。
	ErrMaterialActiveConflict = errors.Conflict(materialv1.ErrorReason_MATERIAL_ACTIVE_CONFLICT.String(), "该资料类型存在并发上传冲突")
	// ErrMaterialSensitiveWord 表示文本资料命中敏感词配置。
	ErrMaterialSensitiveWord = errors.BadRequest(materialv1.ErrorReason_MATERIAL_CONTAINS_SENSITIVE_WORD.String(), "文本资料包含敏感词")
)

// invalidMaterialParam 构造参数校验错误。
func invalidMaterialParam(format string, args ...any) error {
	return errors.BadRequest(
		materialv1.ErrorReason_INVALID_MATERIAL_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// invalidMaterialFile 构造文件校验错误。
func invalidMaterialFile(format string, args ...any) error {
	return errors.BadRequest(
		materialv1.ErrorReason_INVALID_MATERIAL_FILE.String(),
		fmt.Sprintf(format, args...),
	)
}
