package data

import (
	"context"
	"fmt"
	"strings"

	institutionbiz "github.com/welcomemonth/uwum-elite/internal/biz/institution"
	"github.com/welcomemonth/uwum-elite/pkg/wechatpay"
)

// wechatTransferGateway 将微信支付网关（mock 或 gopay 真实实现）适配为机构提现转账网关。
// 机构提现单号 wx_transfer_no 直接作为微信 out_bill_no（失败重试复用同一单号幂等）。
type wechatTransferGateway struct {
	gw wechatpay.Gateway
}

var _ institutionbiz.TransferGateway = (*wechatTransferGateway)(nil)

// NewTransferGateway 创建机构提现微信商家转账网关：
// 底层由 WECHAT_PAY_MOCK / 真实配置决定使用 MockGateway 或 RealGateway。
func NewTransferGateway(gw wechatpay.Gateway) institutionbiz.TransferGateway {
	return &wechatTransferGateway{gw: gw}
}

func transferResultToBiz(res *wechatpay.TransferResult) *institutionbiz.TransferResult {
	if res == nil {
		return nil
	}
	return &institutionbiz.TransferResult{
		TransferID: res.TransferBillNo,
		State:      res.State,
		FailReason: res.FailReason,
	}
}

// Transfer 发起微信商家转账（gopay V3 商家转账 / mock）。
func (g *wechatTransferGateway) Transfer(
	ctx context.Context,
	req *institutionbiz.TransferRequest,
) (*institutionbiz.TransferResult, error) {
	if g == nil || g.gw == nil {
		return nil, fmt.Errorf("wechatpay: 转账网关未配置")
	}
	if req == nil || strings.TrimSpace(req.WxTransferNo) == "" || req.Amount <= 0 || strings.TrimSpace(req.OpenID) == "" {
		return nil, fmt.Errorf("wechatpay: 转账参数不合法")
	}
	remark := strings.TrimSpace(req.Remark)
	if remark == "" {
		remark = "机构提现打款"
	}
	res, err := g.gw.Transfer(ctx, &wechatpay.TransferRequest{
		OutBillNo: req.WxTransferNo,
		OpenID:    req.OpenID,
		Amount:    req.Amount,
		Remark:    remark,
		// 真实模式使用平台公钥加密收款人姓名；mock 模式用于 fail_once/fail_ 触发失败
		UserName: req.PayeeName,
	})
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("wechatpay: 转账返回为空")
	}
	return transferResultToBiz(res), nil
}

// QueryTransfer 按商户转账单号（wx_transfer_no）查询微信转账单状态。
func (g *wechatTransferGateway) QueryTransfer(
	ctx context.Context,
	wxTransferNo string,
) (*institutionbiz.TransferResult, error) {
	if g == nil || g.gw == nil {
		return nil, fmt.Errorf("wechatpay: 转账网关未配置")
	}
	wxTransferNo = strings.TrimSpace(wxTransferNo)
	if wxTransferNo == "" {
		return nil, fmt.Errorf("wechatpay: wx_transfer_no 不能为空")
	}
	res, err := g.gw.QueryTransfer(ctx, wxTransferNo)
	if err != nil {
		return nil, err
	}
	if res == nil {
		return nil, fmt.Errorf("wechatpay: 查询转账返回为空")
	}
	return transferResultToBiz(res), nil
}
