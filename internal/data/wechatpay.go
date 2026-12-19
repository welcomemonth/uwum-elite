package data

import (
	"context"
	"os"
	"strings"

	"entgo.io/ent/dialect/sql"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	refundbiz "github.com/welcomemonth/uwum-elite/internal/biz/refund"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/userwechatidentity"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// NewWechatPayGateway 按环境变量创建微信支付网关：
//   - WECHAT_PAY_MOCK=1 显式启用 MockGateway；
//   - APP_ENV=dev 且真实支付材料缺失/不可读时回退 MockGateway（由 wechatpay.NewGatewayFromEnv 处理）；
//   - 其他环境（含 APP_ENV 未设置/staging/prod）缺配置直接返回错误，不静默降级；
//   - 本地与端到端脚本须显式设置 WECHAT_PAY_MOCK=1 或 APP_ENV=dev。
func NewWechatPayGateway() (wechatpay.Gateway, error) {
	return wechatpay.NewGatewayFromEnv()
}

// NewPaymentGateway 将完整 Gateway 适配为支付子接口注入 biz。
func NewPaymentGateway(gw wechatpay.Gateway) wechatpay.PaymentGateway {
	return gw
}

// NewProfitSharingGateway 按配置开关装配分账网关：
// WECHAT_PAY_PROFIT_SHARING_ENABLED=1 时启用，默认关闭并返回 ErrProfitSharingDisabled。
func NewProfitSharingGateway(gw wechatpay.Gateway) wechatpay.ProfitSharingGateway {
	cfg := wechatpay.LoadConfigFromEnv()
	return wechatpay.NewProfitSharingGateway(gw, cfg.ProfitSharingEnabled)
}

// NewRefundGateway 将完整 Gateway 适配为退款子接口注入 biz。
func NewRefundGateway(gw wechatpay.Gateway) wechatpay.RefundGateway {
	return gw
}

// NewRefundOptions 从环境变量读取退款配置。
// 后台模拟退款完成接口仅在显式 WECHAT_PAY_MOCK=1 或 APP_ENV=dev 时开放。
func NewRefundOptions() refundbiz.RefundOptions {
	cfg := wechatpay.LoadConfigFromEnv()
	isMock := cfg.Mock || os.Getenv("APP_ENV") == "dev"
	allowMockComplete := isMock
	// mock 网关默认跳过退款看门狗；测试/联调可设置 REFUND_WATCHDOG_ENABLE_MOCK=1 显式开启
	allowMockWatchdog := os.Getenv("REFUND_WATCHDOG_ENABLE_MOCK") == "1"
	return refundbiz.RefundOptions{
		NotifyURL:         cfg.RefundNotifyURL,
		AllowMockComplete: allowMockComplete,
		SkipMockWatchdog:  isMock && !allowMockWatchdog,
	}
}

// NewPrepayOptions 从环境变量读取预下单配置。
// 后台模拟支付回调仅在显式 WECHAT_PAY_MOCK=1 或 APP_ENV=dev 时开放。
func NewPrepayOptions() paybiz.PrepayOptions {
	cfg := wechatpay.LoadConfigFromEnv()
	allowMockNotify := cfg.Mock || os.Getenv("APP_ENV") == "dev"
	return paybiz.PrepayOptions{NotifyURL: cfg.NotifyURL, AllowMockNotify: allowMockNotify}
}

// payerResolver 实现 paybiz.PayerResolver，从订单用户或关联报名单用户解析小程序 openid。
type payerResolver struct {
	data *Data
}

// NewPayerResolver 创建付款人 openid 解析器。
func NewPayerResolver(d *Data) paybiz.PayerResolver {
	return &payerResolver{data: d}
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
	preferred := strings.TrimSpace(os.Getenv(wechatpay.EnvAppID))
	if preferred == "" {
		preferred = strings.TrimSpace(os.Getenv("WECHAT_MP_APPID"))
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
