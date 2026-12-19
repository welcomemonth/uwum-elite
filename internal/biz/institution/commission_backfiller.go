package institution

import (
	"context"

	"github.com/google/uuid"
)

// CommissionBackfiller 是认领审批通过后的佣金补建钩子，由 T07 提供真实实现。
//
// 语义约定：
//   - 在审批通过的同一数据库事务内被调用（ctx 携带事务）；
//   - 负责为该选手在该赛事中已支付、可计佣且尚无佣金的订单明细补建 pending 佣金；
//   - 依赖 order_item_id 唯一约束保证幂等，因此重复调用安全；
//   - 返回错误时认领审批事务整体回滚（claim 状态与归属写入均回滚），调用方可重试。
//
// T07 的 CommissionUsecase 实现该接口，并由 ProviderSet 中的 NewCommissionBackfiller 注入。
type CommissionBackfiller interface {
	BackfillPaidOrderCommissions(
		ctx context.Context,
		eventID, playerID, institutionID, attributionID uuid.UUID,
	) error
}

// NoopCommissionBackfiller 是佣金补建的空实现（T07 接入前的默认实现）。
type NoopCommissionBackfiller struct{}

// BackfillPaidOrderCommissions 空实现直接返回 nil。
func (NoopCommissionBackfiller) BackfillPaidOrderCommissions(
	context.Context, uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID,
) error {
	return nil
}

// NewCommissionBackfiller 提供真实的佣金补建实现（由 CommissionUsecase 实现）。
func NewCommissionBackfiller(uc *CommissionUsecase) CommissionBackfiller {
	return uc
}
