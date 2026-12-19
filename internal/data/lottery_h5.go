package data

import (
	"os"
	"strings"

	lotbiz "github.com/welcomemonth/uwum-elite/internal/biz/lottery"
	userbiz "github.com/welcomemonth/uwum-elite/internal/biz/user"
	wechatofficialbiz "github.com/welcomemonth/uwum-elite/internal/biz/wechatofficial"
	"github.com/welcomemonth/uwum-elite/internal/conf"
	"github.com/welcomemonth/uwum-elite/internal/infrastructure/wechatofficial"
)

// NewWechatOfficialProvider 按环境变量创建公众号网页授权/JS-SDK Provider。
func NewWechatOfficialProvider() wechatofficialbiz.Provider {
	return wechatofficial.NewFromEnv()
}

// NewOfficialIdentityResolver 将统一用户用例适配为抽签 H5 公众号身份解析接口。
func NewOfficialIdentityResolver(uc *userbiz.UserUsecase) lotbiz.OfficialIdentityResolver {
	return uc
}

// NewLotteryH5Options 从后端配置与环境变量装配抽签 H5 选项：
//   - BaseURL 优先 server.h5_base_url，其次 server.public_base_url；
//   - AuthMode 由 LOTTERY_AUTH_MODE 指定，缺省 dev 且未配置公众号凭据时回退 open，其余强制 wechat；
//   - CookieSecret 读取 LOTTERY_AUTH_SECRET / KRATOS_AUTH_SECRET。
func NewLotteryH5Options(server *conf.Server) lotbiz.H5Options {
	baseURL := ""
	if server != nil {
		baseURL = firstNonEmpty(server.GetH5BaseUrl(), server.GetPublicBaseUrl())
	}
	return lotbiz.H5Options{
		BaseURL:      strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		AuthMode:     resolveLotteryH5AuthMode(),
		CookieSecret: firstNonEmpty(os.Getenv("LOTTERY_AUTH_SECRET"), os.Getenv("KRATOS_AUTH_SECRET")),
	}
}

func resolveLotteryH5AuthMode() string {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("LOTTERY_AUTH_MODE")))
	appEnv := strings.ToLower(strings.TrimSpace(os.Getenv("APP_ENV")))
	if mode == lotbiz.H5AuthModeOpen {
		if appEnv == "prod" || appEnv == "production" {
			return lotbiz.H5AuthModeWechat
		}
		return lotbiz.H5AuthModeOpen
	}
	if mode == lotbiz.H5AuthModeWechat {
		return lotbiz.H5AuthModeWechat
	}
	// 仅 dev 且缺少公众号凭据时回退 open（本地联调）
	if appEnv == "dev" &&
		strings.TrimSpace(os.Getenv("WECHAT_OFFICIAL_APPID")) == "" &&
		strings.TrimSpace(os.Getenv("WECHAT_OFFICIAL_SECRET")) == "" {
		return lotbiz.H5AuthModeOpen
	}
	return lotbiz.H5AuthModeWechat
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
