package data

import (
	"context"
	"errors"
	"os"
	"strings"

	"entgo.io/ent/dialect/sql"
	orderbiz "github.com/welcomemonth/uwum-elite/internal/biz/order"
	paybiz "github.com/welcomemonth/uwum-elite/internal/biz/payment"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	"github.com/welcomemonth/uwum-elite/internal/data/ent"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/registration"
	"github.com/welcomemonth/uwum-elite/internal/data/ent/userwechatidentity"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// NewWechatPayGateway 按环境变量创建微信支付网关：
//   - WECHAT_PAY_MOCK=1 强制 MockGateway；
//   - APP_ENV=dev 且材料缺失回退 mock（由 wechatpay.NewGatewayFromEnv 处理）；
//   - APP_ENV 非 prod 且未配置支付材料时回退 mock，保证本地/现有测试脚本可直接启动；
//   - APP_ENV=prod 缺配置直接返回错误，不静默降级。
func NewWechatPayGateway() (wechatpay.Gateway, error) {
	cfg := wechatpay.LoadConfigFromEnv()
	if cfg.Mock {
		return wechatpay.NewMockGateway(cfg), nil
	}
	gw, err := wechatpay.NewGatewayFromEnv()
	if err == nil {
		return gw, nil
	}
	if errors.Is(err, wechatpay.ErrNotConfigured) && os.Getenv("APP_ENV") != "prod" {
		return wechatpay.NewMockGateway(cfg), nil
	}
	return nil, err
}

// NewPaymentGateway 将完整 Gateway 适配为支付子接口注入 biz。
func NewPaymentGateway(gw wechatpay.Gateway) wechatpay.PaymentGateway {
	return gw
}

// NewPrepayOptions 从环境变量读取预下单配置。
func NewPrepayOptions() paybiz.PrepayOptions {
	cfg := wechatpay.LoadConfigFromEnv()
	return paybiz.PrepayOptions{NotifyURL: cfg.NotifyURL}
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
