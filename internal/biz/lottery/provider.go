package lottery

import "github.com/google/wire"

// ProviderSet 汇总抽签领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewLotterySessionUsecase, NewLotteryH5Usecase)
