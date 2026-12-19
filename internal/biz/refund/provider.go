package refund

import "github.com/google/wire"

// ProviderSet 汇总退款领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewRefundTicketUsecase)
