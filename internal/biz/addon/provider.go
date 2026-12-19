package addon

import "github.com/google/wire"

// ProviderSet 汇总增值服务领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewAddOnServiceUsecase)
