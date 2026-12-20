package data

import (
	"strings"

	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/internal/conf"
)

// NewInstitutionWechatOptions 从后端配置装配机构微信 OAuth 选项：
// 门户端地址优先 server.public_base_url，其次 institution_base_url / h5_base_url。
func NewInstitutionWechatOptions(server *conf.Server) institutionbiz.WechatOAuthOptions {
	baseURL := ""
	if server != nil {
		baseURL = firstNonEmpty(server.GetPublicBaseUrl(), server.GetInstitutionBaseUrl(), server.GetH5BaseUrl())
	}
	return institutionbiz.WechatOAuthOptions{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
	}
}
