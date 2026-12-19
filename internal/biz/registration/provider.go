package registration

import "github.com/google/wire"

// ProviderSet 汇总报名单领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewRegistrationUsecase, NewRegistrationExportUsecase)
