package ranking

import "github.com/google/wire"

// ProviderSet 汇总榜单领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewRankingUsecase, NewScoreImportUsecase)
