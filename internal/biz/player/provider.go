package player

import "github.com/google/wire"

// ProviderSet 汇总选手档案领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewPlayerUsecase)
