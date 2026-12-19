package order

import "github.com/google/wire"

// ProviderSet 汇总订单领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewOrderUsecase, NewOrderExportUsecase)
