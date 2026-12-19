package wechatpay

import (
	"context"
	"fmt"
)

// disabledProfitSharingGateway 是分账能力关闭时的兜底实现：所有操作直接返回 ErrProfitSharingDisabled。
type disabledProfitSharingGateway struct{}

var _ ProfitSharingGateway = disabledProfitSharingGateway{}

// NewProfitSharingGateway 按配置开关装配分账网关：
//   - enabled=false（默认）返回禁用实现，任何分账调用返回 ErrProfitSharingDisabled；
//   - enabled=true 返回底层真实/mock 网关实现。
//
// 分账能力仅按开关预留，机构返点默认仍采用站内佣金 + 提现，不默认走支付分账。
func NewProfitSharingGateway(gw ProfitSharingGateway, enabled bool) ProfitSharingGateway {
	if enabled && gw != nil {
		return gw
	}
	return disabledProfitSharingGateway{}
}

func (disabledProfitSharingGateway) AddReceiver(context.Context, *ProfitReceiverRequest) (*ProfitReceiverResult, error) {
	return nil, fmt.Errorf("%w: 添加分账接收方", ErrProfitSharingDisabled)
}

func (disabledProfitSharingGateway) DeleteReceiver(context.Context, *ProfitReceiverRequest) error {
	return fmt.Errorf("%w: 删除分账接收方", ErrProfitSharingDisabled)
}

func (disabledProfitSharingGateway) RequestProfitSharing(context.Context, *ProfitSharingRequest) (*ProfitSharingResult, error) {
	return nil, fmt.Errorf("%w: 请求分账", ErrProfitSharingDisabled)
}

func (disabledProfitSharingGateway) QueryProfitSharing(context.Context, string, string) (*ProfitSharingResult, error) {
	return nil, fmt.Errorf("%w: 查询分账", ErrProfitSharingDisabled)
}

func (disabledProfitSharingGateway) FinishProfitSharing(context.Context, *FinishProfitSharingRequest) (*ProfitSharingResult, error) {
	return nil, fmt.Errorf("%w: 完结分账", ErrProfitSharingDisabled)
}
