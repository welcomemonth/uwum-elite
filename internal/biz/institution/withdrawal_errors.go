package institution

import (
	"fmt"

	"github.com/go-kratos/kratos/v3/errors"
	institutionv1 "github.com/welcomemonth/uwum-elite/api/institution/v1"
)

var (
	// ErrInstitutionWithdrawalNotFound 表示机构提现单不存在（含跨机构越权访问）。
	ErrInstitutionWithdrawalNotFound = errors.NotFound(
		institutionv1.ErrorReason_INSTITUTION_WITHDRAWAL_NOT_FOUND.String(), "机构提现单不存在")
	// ErrInvalidInstitutionWithdrawalID 表示提现单 ID 不是合法 UUID。
	ErrInvalidInstitutionWithdrawalID = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_WITHDRAWAL_ID.String(), "提现单 ID 不合法")
	// ErrInvalidInstitutionWithdrawalParameter 表示提现参数校验失败。
	ErrInvalidInstitutionWithdrawalParameter = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_WITHDRAWAL_PARAMETER.String(), "提现参数不合法")
	// ErrInvalidInstitutionWithdrawalStatus 表示提现单当前状态不允许该操作。
	ErrInvalidInstitutionWithdrawalStatus = errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_WITHDRAWAL_STATUS.String(), "提现单当前状态不允许该操作")
	// ErrInstitutionWithdrawalNoConflict 表示提现单号/微信转账单号生成冲突。
	ErrInstitutionWithdrawalNoConflict = errors.Conflict(
		institutionv1.ErrorReason_INSTITUTION_WITHDRAWAL_NO_CONFLICT.String(), "提现单号生成冲突")
	// ErrInstitutionPayoutAccountNotVerified 表示收款账户尚未通过后台核验。
	ErrInstitutionPayoutAccountNotVerified = errors.BadRequest(
		institutionv1.ErrorReason_INSTITUTION_PAYOUT_ACCOUNT_NOT_VERIFIED.String(), "收款账户尚未通过后台核验，不能发起提现")
	// ErrInstitutionWithdrawalTransferIDConflict 表示微信转账单号重复。
	ErrInstitutionWithdrawalTransferIDConflict = errors.Conflict(
		institutionv1.ErrorReason_INSTITUTION_WITHDRAWAL_TRANSFER_ID_CONFLICT.String(), "微信转账单号重复")
	// ErrInstitutionWithdrawalRequestConflict 表示同机构同 request_id 并发提交冲突。
	ErrInstitutionWithdrawalRequestConflict = errors.Conflict(
		institutionv1.ErrorReason_INSTITUTION_WITHDRAWAL_REQUEST_CONFLICT.String(), "提现申请幂等键冲突")
)

func invalidWithdrawalParam(format string, args ...any) error {
	return errors.BadRequest(
		institutionv1.ErrorReason_INVALID_INSTITUTION_WITHDRAWAL_PARAMETER.String(),
		fmt.Sprintf(format, args...),
	)
}
