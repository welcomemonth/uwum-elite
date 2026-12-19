package system

import "github.com/google/wire"

// ProviderSet 汇总系统域的 biz 依赖。
var ProviderSet = wire.NewSet(NewAuditUsecase, NewAuditRecorder, NewContentUsecase, NewCSTicketUsecase)
