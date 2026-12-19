package message

import "github.com/google/wire"

// ProviderSet 汇总通知领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewMessageUsecase)
