package server

import (
	v1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/internal/service"
	"github.com/welcomemonth/uwum-elite/pkg/validate"

	"github.com/go-kratos/kratos/v3/middleware/recovery"
	"github.com/go-kratos/kratos/v3/transport/grpc"
)

// NewGRPCServer new a gRPC server.
func NewGRPCServer(c *conf.Server, admin *service.AdminService, season *service.SeasonService, event *service.EventService, eventGroup *service.EventGroupService, player *service.PlayerService, registration *service.RegistrationService, waitlist *service.WaitlistService, addon *service.AddOnServiceService, order *service.OrderService, payment *service.PaymentService, refund *service.RefundTicketService, publicLink *service.PublicLinkService, lottery *service.LotterySessionService, material *service.MaterialService, audioReview *service.AudioReviewService) *grpc.Server {
	var opts = []grpc.ServerOption{
		grpc.Middleware(
			recovery.Recovery(),
			validate.Middleware(),
		),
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
	return srv
}
