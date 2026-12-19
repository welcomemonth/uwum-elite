package season

import "github.com/google/wire"

// ProviderSet 汇总赛季领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewSeasonUsecase)
