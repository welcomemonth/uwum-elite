package institution

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
)

var (
	// ErrInstitutionClaimNotFound 表示认领申请不存在（或不属于当前机构）。
	ErrInstitutionClaimNotFound = errors.NotFound(
		institutionv1.ErrorReason_INSTITUTION_CLAIM_NOT_FOUND.String(), "机构认领申请不存在",
	)
	// ErrInvalidInstitutionClaimID 表示认领申请 ID 不是合法 UUID。
	ErrInvalidInstitutionClaimID = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_CLAIM_ID.String(), "认领申请 ID 不合法",
	)
	// ErrInvalidInstitutionClaimParameter 表示认领申请字段校验失败。
	ErrInvalidInstitutionClaimParameter = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_CLAIM_PARAMETER.String(), "认领申请参数不合法",
	)
	// ErrInstitutionClaimAlreadyPending 表示同机构同赛事同选手已有待审核申请。
	ErrInstitutionClaimAlreadyPending = errors.Conflict(
		institutionv1.ErrorReason_INSTITUTION_CLAIM_ALREADY_PENDING.String(), "该机构已为该选手在本赛事提交待审核申请",
	)
	// ErrInstitutionClaimNotPending 表示申请不处于 pending 状态，不可审核或取消。
	ErrInstitutionClaimNotPending = errors.Conflict(
		institutionv1.ErrorReason_INSTITUTION_CLAIM_NOT_PENDING.String(), "仅待审核的认领申请可执行该操作",
	)
	// ErrInstitutionClaimPlayerNotRegistered 表示证件号未匹配到已有选手档案。
	ErrInstitutionClaimPlayerNotRegistered = errors.NotFound(
		institutionv1.ErrorReason_INSTITUTION_CLAIM_PLAYER_NOT_REGISTERED.String(),
		"该证件号对应的选手尚未建档，请先完成报名或由后台建档",
	)
	// ErrInstitutionClaimPlayerNameMismatch 表示姓名与证件号匹配到的档案不一致。
	ErrInstitutionClaimPlayerNameMismatch = errors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_CLAIM_PLAYER_NAME_MISMATCH.String(),
		"选手姓名与证件号对应的档案不一致",
	)
	// ErrInstitutionClaimPlayerMerged 表示选手档案已合并，不能申请认领。
	ErrInstitutionClaimPlayerMerged = errors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_CLAIM_PLAYER_MERGED.String(), "选手档案已合并，不能申请认领",
	)
	// ErrInstitutionClaimAttributionConflict 表示该选手在赛事中已有其他机构 active 归属。
	ErrInstitutionClaimAttributionConflict = errors.Conflict(
		institutionv1.ErrorReason_INSTITUTION_CLAIM_ATTRIBUTION_CONFLICT.String(),
		"该选手在赛事中已有其他机构归属，请先撤销原归属后再审批",
	)
	// ErrInstitutionClaimEventNotAvailable 表示赛事状态不允许申请认领（仅已结束赛事可认领）。
	ErrInstitutionClaimEventNotAvailable = errors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_CLAIM_EVENT_NOT_AVAILABLE.String(),
		"仅已结束的赛事可申请认领",
	)
)

// invalidClaimParam 构造带具体说明的认领参数校验错误。
func invalidClaimParam(format string, args ...any) error {
	return errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_CLAIM_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
