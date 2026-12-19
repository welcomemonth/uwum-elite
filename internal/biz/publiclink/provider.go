package publiclink

import "github.com/google/wire"

// ProviderSet 汇总公共链接领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewPublicLinkUsecase)
