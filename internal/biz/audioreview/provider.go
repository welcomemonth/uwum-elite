package audioreview

import "github.com/google/wire"

// ProviderSet 汇总音频核对领域的 biz 依赖。
var ProviderSet = wire.NewSet(NewAudioReviewUsecase)
