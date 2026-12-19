package institution

import "github.com/google/wire"

// ProviderSet 汇总机构领域的 biz 依赖。
var ProviderSet = wire.NewSet(
	NewInstitutionUsecase,
	NewInstitutionRateUsecase,
	NewAttributionUsecase,
	NewInstitutionAccountUsecase,
	NewInstitutionPayoutAccountUsecase,
	NewInstitutionStudentClaimUsecase,
	NewCommissionUsecase,
	NewBalanceUsecase,
	NewInstitutionWithdrawalUsecase,
	NewCommissionBackfiller,
)
