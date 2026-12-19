package institution

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
)

var (
	// ErrAttributionNotFound 表示归属记录不存在（含当前无 active 归属）。
	ErrAttributionNotFound = errors.NotFound(
		institutionv1.ErrorReason_ATTRIBUTION_NOT_FOUND.String(), "机构归属不存在",
	)
	// ErrInvalidAttributionID 表示归属 ID 不是合法 UUID。
	ErrInvalidAttributionID = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_ATTRIBUTION_ID.String(), "归属 ID 不合法",
	)
	// ErrAttributionAlreadyActive 表示同一赛事×选手已存在 active 归属。
	ErrAttributionAlreadyActive = errors.Conflict(
		institutionv1.ErrorReason_ATTRIBUTION_ALREADY_ACTIVE.String(), "该选手在赛事中已有生效的机构归属",
	)
	// ErrAttributionAlreadyRevoked 表示归属已撤销，不能重复撤销或变更。
	ErrAttributionAlreadyRevoked = errors.Conflict(
		institutionv1.ErrorReason_ATTRIBUTION_ALREADY_REVOKED.String(), "机构归属已撤销",
	)
	// ErrAttributionEventNotAvailable 表示赛事状态不允许进行归属操作（如已下架）。
	ErrAttributionEventNotAvailable = errors.BadRequest(
		institutionv1.ErrorReason_ATTRIBUTION_EVENT_NOT_AVAILABLE.String(), "赛事当前状态不允许机构归属操作",
	)
	// ErrAttributionPlayerMerged 表示选手档案已合并，不能建立归属。
	ErrAttributionPlayerMerged = errors.BadRequest(
		institutionv1.ErrorReason_ATTRIBUTION_PLAYER_MERGED.String(), "选手档案已合并，不能建立机构归属",
	)
	// ErrAttributionSameInstitution 表示换机构目标与当前归属机构相同。
	ErrAttributionSameInstitution = errors.BadRequest(
		institutionv1.ErrorReason_ATTRIBUTION_SAME_INSTITUTION.String(), "目标机构与当前归属机构相同",
	)
)

// invalidAttributionParam 构造带具体说明的归属参数校验错误。
func invalidAttributionParam(format string, args ...any) error {
	return errors.BadRequest(
		institutionv1.ErrorReason_INVALID_ATTRIBUTION_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
