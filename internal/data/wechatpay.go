package data

import (
	"context"
	"errors"
	"os"
	"strings"

	"entgo.io/ent/dialect/sql"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	refundbiz "github.com/welcomemonth/uwum-elite/internal/biz/refund"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/userwechatidentity"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// NewWechatPayGateway 按配置创建微信支付网关：
//   - wechat_pay.mock=true 显式启用 MockGateway；
//   - app.env=dev 且真实支付材料缺失/不可读时回退 MockGateway；
//   - 其他环境（staging/prod/未设置）缺配置直接返回错误，不静默降级。
func NewWechatPayGateway(cfg *wechatpay.Config, app *conf.App) (wechatpay.Gateway, error) {
	gw, err := wechatpay.NewGateway(cfg)
	if err != nil && !cfg.Mock && appEnvOf(app) == "dev" && errors.Is(err, wechatpay.ErrNotConfigured) {
		return wechatpay.NewMockGateway(cfg), nil
	}
	return gw, err
}

// NewPaymentGateway 将完整 Gateway 适配为支付子接口注入 biz。
func NewPaymentGateway(gw wechatpay.Gateway) wechatpay.PaymentGateway {
	return gw
}

// NewProfitSharingGateway 按配置开关装配分账网关（wechat_pay.profit_sharing_enabled）。
func NewProfitSharingGateway(gw wechatpay.Gateway, cfg *wechatpay.Config) wechatpay.ProfitSharingGateway {
	enabled := false
	if cfg != nil {
		enabled = cfg.ProfitSharingEnabled
	}
	return wechatpay.NewProfitSharingGateway(gw, enabled)
}

// NewRefundGateway 将完整 Gateway 适配为退款子接口注入 biz。
func NewRefundGateway(gw wechatpay.Gateway) wechatpay.RefundGateway {
	return gw
}

// NewRefundOptions 读取退款配置（config.yaml 优先，环境变量兜底）。
// 后台模拟退款完成接口仅在 mock 或 app.env=dev 时开放。
func NewRefundOptions(cfg *wechatpay.Config, app *conf.App) refundbiz.RefundOptions {
	if cfg == nil {
		cfg = NewWechatPayConfig(nil, nil)
	}
	isMock := cfg.Mock || appEnvOf(app) == "dev"
	return refundbiz.RefundOptions{
		NotifyURL:         cfg.RefundNotifyURL,
		AllowMockComplete: isMock,
		// mock 网关默认跳过退款看门狗；wechat_pay.refund_watchdog_enable_mock 可显式开启
		SkipMockWatchdog: isMock && !cfg.RefundWatchdogEnableMock,
	}
}

// NewPrepayOptions 读取预下单配置（config.yaml 优先，环境变量兜底）。
// 后台模拟支付回调仅在 mock 或 app.env=dev 时开放。
func NewPrepayOptions(cfg *wechatpay.Config, app *conf.App) paybiz.PrepayOptions {
	if cfg == nil {
		cfg = NewWechatPayConfig(nil, nil)
	}
	return paybiz.PrepayOptions{
		NotifyURL:       cfg.NotifyURL,
		AllowMockNotify: cfg.Mock || appEnvOf(app) == "dev",
	}
}

// payerResolver 实现 paybiz.PayerResolver，从订单用户或关联报名单用户解析小程序 openid。
type payerResolver struct {
	data *Data
	cfg  *wechatpay.Config
}

// NewPayerResolver 创建付款人 openid 解析器。
func NewPayerResolver(d *Data, cfg *wechatpay.Config) paybiz.PayerResolver {
	return &payerResolver{data: d, cfg: cfg}
}

// ResolveOrderOpenID 优先取订单 user_id；人工/小程序订单缺失时回退到明细关联报名单的 user_id。
func (r *payerResolver) ResolveOrderOpenID(ctx context.Context, order *orderbiz.Order) (string, error) {
	if order == nil {
		return "", paybiz.ErrPaymentOpenIDMissing
	}
	userID := order.UserID
	if userID == nil {
		for _, it := range order.Items {
			if it == nil || it.ItemType != orderbiz.ItemTypeRegistrationFee || it.RefID == nil {
				continue
			}
			reg, err := r.data.db.Registration.Query().
				Where(registration.IDEQ(*it.RefID)).
				Only(ctx)
			if err != nil {
				if ent.IsNotFound(err) {
					continue
				}
				return "", err
			}
			if reg.UserID != nil {
				userID = reg.UserID
				break
			}
		}
	}
	if userID == nil {
		return "", paybiz.ErrPaymentOpenIDMissing
	}
	// 同一用户可能存在多个小程序 AppID 身份：优先匹配支付/登录配置的 AppID，否则取最新一条。
	identities, err := r.data.db.UserWechatIdentity.Query().
		Where(
			userwechatidentity.UserIDEQ(*userID),
			userwechatidentity.AppTypeEQ(userbiz.AppTypeMiniapp),
		).
		Order(
			userwechatidentity.ByCreatedAt(sql.OrderDesc()),
			userwechatidentity.ByID(sql.OrderDesc()),
		).
		All(ctx)
	if err != nil {
		return "", err
	}
	if len(identities) == 0 {
		return "", paybiz.ErrPaymentOpenIDMissing
	}
	preferred := ""
	if r.cfg != nil {
		preferred = strings.TrimSpace(r.cfg.AppID)
	}
	if preferred == "" {
		preferred = strings.TrimSpace(os.Getenv(wechatpay.EnvAppID))
	}
	if preferred == "" {
		preferred = strings.TrimSpace(os.Getenv(wechatpay.LegacyEnvAppID))
	}
	if preferred != "" {
		for _, id := range identities {
			if id.AppID == preferred && strings.TrimSpace(id.Openid) != "" {
				return id.Openid, nil
			}
		}
	}
	for _, id := range identities {
		if openid := strings.TrimSpace(id.Openid); openid != "" {
			return openid, nil
		}
	}
	return "", paybiz.ErrPaymentOpenIDMissing
}
