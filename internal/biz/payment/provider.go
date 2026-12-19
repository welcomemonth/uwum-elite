package payment

import "github.com/google/wire"

// ProviderSet 汇总支付领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewPaymentUsecase, NewProfitSharingUsecase)
