package admin

import "github.com/google/wire"

// ProviderSet 汇总管理账号领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewAdminUsecase)
