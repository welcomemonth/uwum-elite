package service

import "github.com/google/wire"

// ProviderSet is service providers.
var ProviderSet = wire.NewSet(NewAdminService, NewSeasonService, NewEventService, NewEventGroupService, NewPlayerService, NewRegistrationService, NewWaitlistService, NewAddOnServiceService, NewOrderService, NewPaymentService, NewRefundTicketService, NewPublicLinkService, NewLotterySessionService, NewMaterialService, NewAudioReviewService, NewUserService, NewRankingService, NewMessageService, NewSystemService, NewInstitutionService)
