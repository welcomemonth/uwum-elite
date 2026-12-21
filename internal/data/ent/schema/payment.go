package schema

import (
	"fmt"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// Payment 是支付流水表，对应数据库文档 v6 中的 payments 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type Payment struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Payment) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (Payment) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "payments",
			Checks: map[string]string{
				"amount_non_negative": "amount >= 0",
			},
		},
	}
}

// Fields 定义 payments 表业务字段。
func (Payment) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("order_id", uuid.Nil).
			Comment("所属订单 ID"),
		field.String("type").
			Comment("流水类型：pay/refund").
			Validate(validatePaymentType),
		field.String("prepay_id").
			Comment("微信预支付单号").
			Optional().
			Nillable(),
		// 微信支付订单号（回调幂等键）
		field.String("transaction_id").
			Comment("微信支付订单号").
			Optional().
			Nillable(),
		// 微信退款单号
		field.String("refund_id").
			Comment("微信退款单号").
			Optional().
			Nillable(),
		field.Int64("amount").
			Comment("金额（分）").
			NonNegative(),
		field.String("status").
			Comment("流水状态：success/failed/closed").
			Validate(validatePaymentStatus),
		// 微信支付回调原文为完整 JSON（约 900B 以上），必须使用 TEXT 存储，
		// 默认 VARCHAR(255) 会导致回调落库失败（MySQL Error 1406）
		field.Text("raw_callback").
			Comment("微信回调原文（JSON）").
			Optional().
			Nillable(),
		field.Time("notified_at").
			Comment("回调通知时间").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 payments 表索引与唯一约束。
func (Payment) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("transaction_id").Unique().StorageKey("uq_payments_transaction"),
		// 退款单号唯一（为空不约束）
		index.Fields("refund_id").
			Unique().
			StorageKey("uq_payments_refund_id").
			Annotations(entsql.IndexWhere("refund_id IS NOT NULL")),
		index.Fields("order_id").StorageKey("idx_payments_order"),
	}
}

func validatePaymentType(v string) error {
	switch v {
	case "pay", "refund":
		return nil
	default:
		return fmt.Errorf("invalid payment type: %s", v)
	}
}

func validatePaymentStatus(v string) error {
	switch v {
	case "success", "failed", "closed":
		return nil
	default:
		return fmt.Errorf("invalid payment status: %s", v)
	}
}
