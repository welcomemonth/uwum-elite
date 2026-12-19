package order

import (
	"context"
	"time"

	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

// OrderExportRow 是订单导出的聚合行。
// 赛事/组别/舞种/选手信息取自订单报名费明细关联的报名单，
// 微信支付单号取自该订单成功支付流水。
type OrderExportRow struct {
	OrderNo       string
	TransactionID string
	EventName     string
	Level         string
	DanceType     string
	PlayerNo      string
	PlayerName    string
	IDType        string
	Amount        int64
	Status        OrderStatus
	Source        string
	PaidAt        *time.Time
	CreatedAt     time.Time
}

// OrderExportRepo 是订单导出的只读聚合查询接口，由 data 层实现。
type OrderExportRepo interface {
	// ListOrderExports 复用列表筛选/排序条件查询订单并补充导出所需字段（不分页）。
	ListOrderExports(context.Context, ...biz.ListOption) ([]*OrderExportRow, error)
}

// OrderExportUsecase 负责订单导出查询。
type OrderExportUsecase struct {
	repo OrderExportRepo
}

// NewOrderExportUsecase 创建订单导出用例。
func NewOrderExportUsecase(repo OrderExportRepo) *OrderExportUsecase {
	return &OrderExportUsecase{repo: repo}
}

// ListOrderExports 按筛选、排序条件查询订单导出数据（不分页）。
func (uc *OrderExportUsecase) ListOrderExports(ctx context.Context, opts ...biz.ListOption) ([]*OrderExportRow, error) {
	return uc.repo.ListOrderExports(ctx, opts...)
}
