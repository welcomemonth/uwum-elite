package miniapp

import "github.com/google/wire"

// ProviderSet 汇总小程序公开只读用例的 biz 依赖。
var ProviderSet = wire.NewSet(NewUsecase, NewRegistrationUsecase, NewWaitlistUsecase, NewMyRegistrationUsecase, NewOrderQueryUsecase)
