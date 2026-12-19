package user

import "github.com/google/wire"

// ProviderSet 汇总用户领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewUserUsecase)
