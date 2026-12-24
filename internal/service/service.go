package service

import "github.com/google/wire"

// ProviderSet is service providers.
var ProviderSet = wire.NewSet(NewAdminService, NewSeasonService, NewEventService, NewEventGroupService, NewPlayerService, NewRegistrationService, NewWaitlistService, NewAddOnServiceService, NewOrderService, NewPaymentService, NewRefundTicketService, NewPublicLinkService, NewLotterySessionService, NewMaterialService, NewAudioReviewService, NewJudgeService, NewUserService, NewRankingService, NewMessageService, NewSystemService, NewInstitutionService, NewInstitutionRateService, NewInstitutionAttributionService, NewInstitutionAccountService, NewInstitutionPayoutAccountService, NewInstitutionClaimService, NewExportService, NewMaterialArchiveService, NewMiniappService, NewMiniappRegistrationService, NewScoreImportService, NewInstitutionCommissionService, NewInstitutionBalanceService, NewInstitutionWithdrawalService, NewMiniappAccountService)
