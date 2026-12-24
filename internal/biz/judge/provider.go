package judge

import "github.com/google/wire"

// ProviderSet 汇总评委评分领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewUsecase)
