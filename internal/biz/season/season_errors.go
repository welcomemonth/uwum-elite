package season

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	seasonv1 "github.com/welcomemonth/uwum-elite/api/season/v1"
)

var (
	// ErrSeasonNotFound 表示赛季不存在。
	ErrSeasonNotFound = errors.NotFound(seasonv1.ErrorReason_SEASON_NOT_FOUND.String(), "赛季不存在")
	// ErrInvalidSeasonID 表示传入的赛季 ID 不是合法 UUID。
	ErrInvalidSeasonID = errors.BadRequest(seasonv1.ErrorReason_INVALID_SEASON_ID.String(), "赛季 ID 不合法")
)

// invalidSeasonParam 构造参数校验错误，reason 固定为 INVALID_SEASON_PARAMETER。
func invalidSeasonParam(format string, args ...any) error {
	return errors.BadRequest(
		seasonv1.ErrorReason_INVALID_SEASON_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}

// invalidSeasonStatus 构造状态流转错误，reason 固定为 INVALID_SEASON_STATUS。
func invalidSeasonStatus(format string, args ...any) error {
	return errors.BadRequest(
		seasonv1.ErrorReason_INVALID_SEASON_STATUS.String(),
		fmt.Sprintf(format, args...),
	)
}
