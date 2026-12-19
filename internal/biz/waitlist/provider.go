package waitlist

import "github.com/google/wire"

// ProviderSet 汇总候补领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewWaitlistUsecase)
