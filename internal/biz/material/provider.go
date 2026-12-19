package material

import "github.com/google/wire"

// ProviderSet 汇总报名资料领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewMaterialUsecase, NewMaterialArchiveUsecase, NewMaterialCleanupUsecase)
