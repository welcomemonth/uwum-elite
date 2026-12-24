//go:build wireinject
// +build wireinject

// The build tag makes sure the stub is not built in the final build.

package main

import (
	"log/slog"

	addonbiz "github.com/welcomemonth/uwum-elite/internal/biz/addon"
	adminbiz "github.com/welcomemonth/uwum-elite/internal/biz/admin"
	audioreviewbiz "github.com/welcomemonth/uwum-elite/internal/biz/audioreview"
	eventbiz "github.com/welcomemonth/uwum-elite/internal/biz/event"
	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	judgebiz "github.com/welcomemonth/uwum-elite/internal/biz/judge"
	lotterybiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	materialbiz "github.com/welcomemonth/uwum-elite/internal/biz/material"
	messagebiz "github.com/welcomemonth/uwum-elite/internal/biz/message"
	miniappbiz "github.com/welcomemonth/uwum-elite/internal/biz/miniapp"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paymentbiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	playerbiz "github.com/welcomemonth/uwum-elite/internal/biz/player"
	publiclinkbiz "github.com/welcomemonth/uwum-elite/internal/biz/publiclink"
	rankingbiz "github.com/welcomemonth/uwum-elite/internal/biz/ranking"
	refundbiz "github.com/welcomemonth/uwum-elite/internal/biz/refund"
	registrationbiz "github.com/welcomemonth/uwum-elite/internal/biz/registration"
	seasonbiz "github.com/welcomemonth/uwum-elite/internal/biz/season"
	systembiz "github.com/welcomemonth/uwum-elite/internal/biz/system"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	waitlistbiz "github.com/welcomemonth/uwum-elite/internal/biz/waitlist"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/internal/data"
	"github.com/welcomemonth/uwum-elite/internal/server"
	"github.com/welcomemonth/uwum-elite/internal/service"

	"github.com/go-kratos/kratos/v3"
	"github.com/google/wire"
)

// wireApp init kratos application.
func wireApp(*conf.Server, *conf.Data, *conf.Scheduler, *conf.App, *conf.WechatPay, *conf.WechatOfficial, *conf.WechatMiniapp, *conf.Sms, *conf.RateLimit, *slog.Logger) (*kratos.App, func(), error) {
	panic(wire.Build(server.ProviderSet, data.ProviderSet, adminbiz.ProviderSet, seasonbiz.ProviderSet, eventbiz.ProviderSet, playerbiz.ProviderSet, registrationbiz.ProviderSet, waitlistbiz.ProviderSet, addonbiz.ProviderSet, orderbiz.ProviderSet, paymentbiz.ProviderSet, refundbiz.ProviderSet, publiclinkbiz.ProviderSet, lotterybiz.ProviderSet, materialbiz.ProviderSet, audioreviewbiz.ProviderSet, judgebiz.ProviderSet, userbiz.ProviderSet, rankingbiz.ProviderSet, messagebiz.ProviderSet, systembiz.ProviderSet, institutionbiz.ProviderSet, miniappbiz.ProviderSet, service.ProviderSet, newApp))
}
