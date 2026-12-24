package server

import (
	"log/slog"

	v1 "github.com/welcomemonth/uwum-elite/api/admin/v1"
	miniappv1 "github.com/welcomemonth/uwum-elite/api/miniapp/v1"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/internal/service"
	servermw "github.com/welcomemonth/uwum-elite/pkg/middleware"

	"github.com/go-kratos/kratos/v3/transport/http"
)

// NewHTTPServer new an HTTP server.
func NewHTTPServer(c *conf.Server, rateLimit *conf.RateLimit, app *conf.App, logger *slog.Logger, admin *service.AdminService, season *service.SeasonService, event *service.EventService, eventGroup *service.EventGroupService, player *service.PlayerService, registration *service.RegistrationService, waitlist *service.WaitlistService, addon *service.AddOnServiceService, order *service.OrderService, payment *service.PaymentService, refund *service.RefundTicketService, publicLink *service.PublicLinkService, lottery *service.LotterySessionService, material *service.MaterialService, audioReview *service.AudioReviewService, judge *service.JudgeService, user *service.UserService, ranking *service.RankingService, message *service.MessageService, system *service.SystemService, institution *service.InstitutionService, institutionRate *service.InstitutionRateService, institutionAttribution *service.InstitutionAttributionService, institutionAccount *service.InstitutionAccountService, institutionPayoutAccount *service.InstitutionPayoutAccountService, institutionClaim *service.InstitutionClaimService, institutionCommission *service.InstitutionCommissionService, institutionBalance *service.InstitutionBalanceService, institutionWithdrawal *service.InstitutionWithdrawalService, archive *service.MaterialArchiveService, export *service.ExportService, miniapp *service.MiniappService, miniappRegistration *service.MiniappRegistrationService, miniappAccount *service.MiniappAccountService, scoreImport *service.ScoreImportService) *http.Server {
	// 慢请求阈值：未配置时默认 500ms，显式配置 0 关闭
	slowRequestMs := int64(500)
	if c.SlowRequestMs != nil {
		slowRequestMs = int64(*c.SlowRequestMs)
	}
	var opts = []http.ServerOption{
		http.Filter(servermw.HTTPFilters(servermw.HTTPFiltersOptions{
			Logger:         logger,
			SlowRequestMs:  slowRequestMs,
			AllowedOrigins: corsAllowedOrigins(c, app),
			RateLimit:      rateLimitConfig(rateLimit),
		})...),
		http.Middleware(servermw.HTTPMiddleware(logger)...),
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
	// 导出接口返回原始 xlsx 文件流（非 protojson），需在通用 /{id} 路由前注册
	exportRouter := srv.Route("/")
	exportRouter.Handle("GET", "/v1/events/{event_id}/registrations/export", export.ExportRegistrationsHTTP)
	exportRouter.Handle("GET", "/v1/orders/export", export.ExportOrdersHTTP)
	exportRouter.Handle("GET", "/v1/waitlists/export", export.ExportWaitlistsHTTP)
	exportRouter.Handle("GET", "/v1/materials/missing/export", export.ExportMissingMaterialsHTTP)
	// 成绩导入模板下载、上传解析预览/确认发布与奖金发放表导出（原始 HTTP xlsx/multipart/JSON）
	exportRouter.Handle("GET", "/v1/events/{event_id}/scores/template", scoreImport.DownloadScoreTemplateHTTP)
	exportRouter.Handle("POST", "/v1/events/{event_id}/scores/import", scoreImport.PreviewScoreImportHTTP)
	exportRouter.Handle("POST", "/v1/events/{event_id}/scores/import/confirm", scoreImport.ConfirmScoreImportHTTP)
	exportRouter.Handle("GET", "/v1/events/{event_id}/prizes/export", scoreImport.ExportEventPrizesHTTP)
	exportRouter.Handle("GET", "/v1/prizes/export", scoreImport.ExportPrizesHTTP)
	// 抽签 Excel 导入预览/确认（multipart）与抽签结果导出（xlsx 原始流）
	exportRouter.Handle("POST", "/v1/lottery-sessions/import/preview", lottery.PreviewLotteryImportHTTP)
	exportRouter.Handle("POST", "/v1/lottery-sessions/import", lottery.ConfirmLotteryImportHTTP)
	exportRouter.Handle("GET", "/v1/lottery-sessions/{id}/export", lottery.ExportLotterySessionHTTP)
	// 赛事媒体归档 zip（原始流）
	exportRouter.Handle("GET", "/v1/events/{event_id}/materials/archive", archive.ArchiveEventMaterialsHTTP)
	// 小程序资料接口：JSON 文本更新与 multipart 上传（PUT/POST 小程序上传通道），
	// 在通用路由前注册自定义 Route；鉴权由 /v1/miniapp 中间件强制用户 Bearer token。
	miniappMaterialRouter := srv.Route("/")
	miniappMaterialRouter.Handle("GET", "/v1/miniapp/registrations/{registration_id}/materials", material.GetMiniappMaterialsHTTP)
	miniappMaterialRouter.Handle("PUT", "/v1/miniapp/registrations/{registration_id}/materials", material.UpdateMiniappMaterialsHTTP)
	for _, kind := range []string{"photo", "audio"} {
		miniappMaterialPath := "/v1/miniapp/registrations/{registration_id}/materials/" + kind
		miniappMaterialRouter.Handle("PUT", miniappMaterialPath, material.UploadMiniappMaterialHTTP)
		miniappMaterialRouter.Handle("POST", miniappMaterialPath, material.UploadMiniappMaterialHTTP)
	}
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
	v1.RegisterJudgeServiceHTTPServer(srv, judge)
	v1.RegisterUserServiceHTTPServer(srv, user)
	v1.RegisterRankingServiceHTTPServer(srv, ranking)
	v1.RegisterMessageServiceHTTPServer(srv, message)
	v1.RegisterSystemServiceHTTPServer(srv, system)
	v1.RegisterInstitutionServiceHTTPServer(srv, institution)
	v1.RegisterInstitutionRateServiceHTTPServer(srv, institutionRate)
	v1.RegisterInstitutionAttributionServiceHTTPServer(srv, institutionAttribution)
	miniappv1.RegisterMiniappServiceHTTPServer(srv, miniapp)
	miniappv1.RegisterMiniappRegistrationServiceHTTPServer(srv, miniappRegistration)
	miniappv1.RegisterMiniappAccountServiceHTTPServer(srv, miniappAccount)
	v1.RegisterInstitutionAccountServiceHTTPServer(srv, institutionAccount)
	v1.RegisterInstitutionPayoutAccountServiceHTTPServer(srv, institutionPayoutAccount)
	v1.RegisterInstitutionClaimServiceHTTPServer(srv, institutionClaim)
	v1.RegisterInstitutionCommissionServiceHTTPServer(srv, institutionCommission)
	v1.RegisterInstitutionBalanceServiceHTTPServer(srv, institutionBalance)
	v1.RegisterInstitutionWithdrawalServiceHTTPServer(srv, institutionWithdrawal)
	// multipart/form-data 上传由原始路由承接
	uploadRouter := srv.Route("/")
	// 资料上传：PUT 规范方法与 POST（小程序上传通道）行为一致
	for _, kind := range []string{"photo", "audio"} {
		uploadPath := "/v1/registrations/{registration_id}/materials/" + kind
		uploadRouter.Handle("PUT", uploadPath, material.UploadMaterialHTTP)
		uploadRouter.Handle("POST", uploadPath, material.UploadMaterialHTTP)
	}
	// 音频核对条目上传
	uploadRouter.Handle("POST", "/v1/audio-review/sessions/{session_id}/items", audioReview.UploadAudioReviewItemHTTP)
	// 内容图片上传（仅 official_account 支持）
	uploadRouter.Handle("POST", "/v1/contents/{key}/image", system.UploadContentImageHTTP)
	// 评委评分导出（json 响应，但返回原始 xlsx 文件流）
	exportRouter.Handle("GET", "/v1/judge-scoring-links/{id}/scores/export", judge.ExportJudgeScoresHTTP)
	// 公共链接分享图上传
	uploadRouter.Handle("POST", "/v1/public-links/share-image", publicLink.UploadShareImageHTTP)
	// 抽签 H5 公众号网页授权跳转与回调（免登录，需要 Set-Cookie/302）
	h5AuthRouter := srv.Route("/")
	h5AuthRouter.Handle("GET", "/h5/lottery/{token}/auth/start", lottery.H5AuthStartHTTP)
	h5AuthRouter.Handle("GET", "/h5/lottery/{token}/auth/callback", lottery.H5AuthCallbackHTTP)
	// 机构端微信公众号授权回调（免登录，按 state 用途完成登录/绑定/收款授权）
	h5AuthRouter.Handle("GET", "/h5/institution/wechat/callback", institutionAccount.WechatOAuthCallbackHTTP)
	h5AuthRouter.Handle("GET", "/h5/institution/wechat/poll", institutionAccount.WechatOAuthPollHTTP)
	// 微信支付/退款结果回调（免登录，验签解密后处理）
	uploadRouter.Handle("POST", "/v1/payments/wechat/notify", payment.WechatPayNotifyHTTP)
	uploadRouter.Handle("POST", "/v1/payments/wechat/refund-notify", refund.WechatRefundNotifyHTTP)
	// 上传文件静态访问（免登录，路径不可枚举，不提供目录列表）
	srv.HandlePrefix("/static/", service.NewMaterialStaticHandler())
	return srv
}
