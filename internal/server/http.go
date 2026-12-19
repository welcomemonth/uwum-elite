package server

import (
	"log/slog"

	v1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/internal/service"
	servermw "github.com/welcomemonth/uwum-elite/pkg/middleware"

	"github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer new an HTTP server.
func NewHTTPServer(c *conf.Server, logger *slog.Logger, admin *service.AdminService, season *service.SeasonService, event *service.EventService, eventGroup *service.EventGroupService, player *service.PlayerService, registration *service.RegistrationService, waitlist *service.WaitlistService, addon *service.AddOnServiceService, order *service.OrderService, payment *service.PaymentService, refund *service.RefundTicketService, publicLink *service.PublicLinkService, lottery *service.LotterySessionService, material *service.MaterialService, audioReview *service.AudioReviewService, user *service.UserService, ranking *service.RankingService, message *service.MessageService, system *service.SystemService, institution *service.InstitutionService) *http.Server {
	var opts = []http.ServerOption{
		http.Filter(servermw.HTTPFilters()...),
		http.Middleware(servermw.Default(logger)...),
	}
	if c.Http.Network != "" {
		opts = append(opts, http.Network(c.Http.Network))
	}
	if c.Http.Addr != "" {
		opts = append(opts, http.Address(c.Http.Addr))
	}
	if c.Http.Timeout != nil {
		opts = append(opts, http.Timeout(c.Http.Timeout.AsDuration()))
	}
	srv := http.NewServer(opts...)
	v1.RegisterAdminServiceHTTPServer(srv, admin)
	v1.RegisterSeasonServiceHTTPServer(srv, season)
	v1.RegisterEventServiceHTTPServer(srv, event)
	v1.RegisterEventGroupServiceHTTPServer(srv, eventGroup)
	v1.RegisterPlayerServiceHTTPServer(srv, player)
	v1.RegisterRegistrationServiceHTTPServer(srv, registration)
	v1.RegisterWaitlistServiceHTTPServer(srv, waitlist)
	v1.RegisterAddOnServiceServiceHTTPServer(srv, addon)
	v1.RegisterOrderServiceHTTPServer(srv, order)
	v1.RegisterPaymentServiceHTTPServer(srv, payment)
	v1.RegisterRefundTicketServiceHTTPServer(srv, refund)
	v1.RegisterPublicLinkServiceHTTPServer(srv, publicLink)
	v1.RegisterLotterySessionServiceHTTPServer(srv, lottery)
	v1.RegisterMaterialServiceHTTPServer(srv, material)
	v1.RegisterAudioReviewServiceHTTPServer(srv, audioReview)
	v1.RegisterUserServiceHTTPServer(srv, user)
	v1.RegisterRankingServiceHTTPServer(srv, ranking)
	v1.RegisterMessageServiceHTTPServer(srv, message)
	v1.RegisterSystemServiceHTTPServer(srv, system)
	v1.RegisterInstitutionServiceHTTPServer(srv, institution)
	// 资料上传使用 multipart/form-data，由原始路由承接；PUT 规范方法与 POST（小程序上传通道）行为一致
	materialRouter := srv.Route("/")
	for _, kind := range []string{"photo", "audio"} {
		uploadPath := "/v1/registrations/{registration_id}/materials/" + kind
		materialRouter.Handle("PUT", uploadPath, material.UploadMaterialHTTP)
		materialRouter.Handle("POST", uploadPath, material.UploadMaterialHTTP)
	}
	// 音频核对条目上传使用 multipart/form-data
	materialRouter.Handle("POST", "/v1/audio-review/sessions/{session_id}/items", audioReview.UploadAudioReviewItemHTTP)
	// 上传文件静态访问（免登录，路径不可枚举，不提供目录列表）
	srv.HandlePrefix("/static/", service.NewMaterialStaticHandler())
	return srv
}
