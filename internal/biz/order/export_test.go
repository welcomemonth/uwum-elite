package order

import (
	"context"
	"testing"
	"time"

	biz "github.com/welcomemonth/uwum-elite/internal/biz"
)

type fakeOrderExportRepo struct {
	rows   []*OrderExportRow
	calls  int
	limits []int
}

func (r *fakeOrderExportRepo) ListOrderExports(_ context.Context, opts ...biz.ListOption) ([]*OrderExportRow, error) {
	r.calls++
	o := biz.ListOptions{}
	for _, opt := range opts {
		opt(&o)
	}
	r.limits = append(r.limits, o.Limit)
	return r.rows, nil
}

func TestOrderExportUsecase_ListPassesOptions(t *testing.T) {
	paidAt := time.Now().UTC()
	repo := &fakeOrderExportRepo{rows: []*OrderExportRow{
		{OrderNo: "20270101093000000001", TransactionID: "4200000001", Amount: 98000, Status: StatusPaid, PaidAt: &paidAt},
	}}
	uc := NewOrderExportUsecase(repo)
	rows, err := uc.ListOrderExports(context.Background(), biz.ListUnlimited())
	if err != nil {
		t.Fatalf("订单导出查询失败: %v", err)
	}
	if repo.calls != 1 || len(repo.limits) != 1 || repo.limits[0] != biz.UnlimitedLimit {
		t.Fatalf("未透传无上限选项: calls=%d limits=%v", repo.calls, repo.limits)
	}
	if len(rows) != 1 || rows[0].OrderNo != "20270101093000000001" || rows[0].Amount != 98000 {
		t.Fatalf("导出结果异常: %+v", rows)
	}
}
