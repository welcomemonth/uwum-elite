package data

import (
	"context"

	"github.com/welcomemonth/uwum-elite/internal/data/ent"
)

// txKey 是事务上下文键：仓储通过 client(ctx) 感知当前事务并加入同一事务。
// 供跨仓储事务方法（如认领审批同事务写归属、T07 佣金补建）使用。
type txKey struct{}

func withTx(ctx context.Context, tx *ent.Tx) context.Context {
	return context.WithValue(ctx, txKey{}, tx)
}

func txFromContext(ctx context.Context) (*ent.Tx, bool) {
	tx, ok := ctx.Value(txKey{}).(*ent.Tx)
	return tx, ok
}

// client 返回当前上下文绑定的 Ent Client：ctx 携带事务时返回事务 Client，
// 否则返回 Data 的默认客户端。仓储方法应统一通过该方法取客户端以参与事务。
func (d *Data) client(ctx context.Context) *ent.Client {
	if tx, ok := txFromContext(ctx); ok {
		return tx.Client()
	}
	return d.db
}
