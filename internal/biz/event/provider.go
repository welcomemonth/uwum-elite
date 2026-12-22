package event

import "github.com/google/wire"

// ProviderSet 汇总赛事领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewEventUsecase, NewEventGroupUsecase, NewEventAutoTransitionUsecase)
