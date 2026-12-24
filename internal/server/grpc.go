package server

import (
	"log/slog"

	v1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/internal/service"
	servermw "github.com/welcomemonth/uwum-elite/pkg/middleware"

	"github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer new a gRPC server.
func NewGRPCServer(c *conf.Server, logger *slog.Logger, admin *service.AdminService, season *service.SeasonService, event *service.EventService, eventGroup *service.EventGroupService, player *service.PlayerService, registration *service.RegistrationService, waitlist *service.WaitlistService, addon *service.AddOnServiceService, order *service.OrderService, payment *service.PaymentService, refund *service.RefundTicketService, publicLink *service.PublicLinkService, lottery *service.LotterySessionService, material *service.MaterialService, audioReview *service.AudioReviewService, judge *service.JudgeService, user *service.UserService, ranking *service.RankingService, message *service.MessageService, system *service.SystemService, institution *service.InstitutionService, institutionRate *service.InstitutionRateService, institutionAttribution *service.InstitutionAttributionService, miniapp *service.MiniappService, miniappRegistration *service.MiniappRegistrationService, miniappAccount *service.MiniappAccountService, institutionAccount *service.InstitutionAccountService, institutionClaim *service.InstitutionClaimService, institutionCommission *service.InstitutionCommissionService, institutionPayoutAccount *service.InstitutionPayoutAccountService, institutionBalance *service.InstitutionBalanceService, institutionWithdrawal *service.InstitutionWithdrawalService) *grpc.Server {
	var opts = []grpc.ServerOption{
		grpc.Middleware(servermw.Default(logger)...),
	}
	if c.Grpc.Network != "" {
		opts = append(opts, grpc.Network(c.Grpc.Network))
	}
	if c.Grpc.Addr != "" {
		opts = append(opts, grpc.Address(c.Grpc.Addr))
	}
	if c.Grpc.Timeout != nil {
		opts = append(opts, grpc.Timeout(c.Grpc.Timeout.AsDuration()))
	}
	srv := grpc.NewServer(opts...)
	v1.RegisterAdminServiceServer(srv, admin)
	v1.RegisterSeasonServiceServer(srv, season)
	v1.RegisterEventServiceServer(srv, event)
	v1.RegisterEventGroupServiceServer(srv, eventGroup)
	v1.RegisterPlayerServiceServer(srv, player)
	v1.RegisterRegistrationServiceServer(srv, registration)
	v1.RegisterWaitlistServiceServer(srv, waitlist)
	v1.RegisterAddOnServiceServiceServer(srv, addon)
	v1.RegisterOrderServiceServer(srv, order)
	v1.RegisterPaymentServiceServer(srv, payment)
	v1.RegisterRefundTicketServiceServer(srv, refund)
	v1.RegisterPublicLinkServiceServer(srv, publicLink)
	v1.RegisterLotterySessionServiceServer(srv, lottery)
	v1.RegisterMaterialServiceServer(srv, material)
	v1.RegisterAudioReviewServiceServer(srv, audioReview)
	v1.RegisterJudgeServiceServer(srv, judge)
	v1.RegisterUserServiceServer(srv, user)
	v1.RegisterRankingServiceServer(srv, ranking)
	v1.RegisterMessageServiceServer(srv, message)
	v1.RegisterSystemServiceServer(srv, system)
	v1.RegisterInstitutionServiceServer(srv, institution)
	v1.RegisterInstitutionRateServiceServer(srv, institutionRate)
	v1.RegisterInstitutionAttributionServiceServer(srv, institutionAttribution)
	miniappv1.RegisterMiniappServiceServer(srv, miniapp)
	miniappv1.RegisterMiniappRegistrationServiceServer(srv, miniappRegistration)
	v1.RegisterInstitutionAccountServiceServer(srv, institutionAccount)
	v1.RegisterInstitutionPayoutAccountServiceServer(srv, institutionPayoutAccount)
	v1.RegisterInstitutionClaimServiceServer(srv, institutionClaim)
	v1.RegisterInstitutionBalanceServiceServer(srv, institutionBalance)
	v1.RegisterInstitutionWithdrawalServiceServer(srv, institutionWithdrawal)
	return srv
}
