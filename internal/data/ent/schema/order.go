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

// Order 是订单表，对应数据库文档 v6 中的 orders 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type Order struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Order) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (Order) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "orders",
			Checks: map[string]string{
				"amount_non_negative": "amount >= 0",
			},
		},
	}
}

// Fields 定义 orders 表业务字段。
func (Order) Fields() []ent.Field {
	return []ent.Field{
		field.String("order_no").
			Comment("商户订单号").
			NotEmpty(),
		field.UUID("user_id", uuid.Nil).
			Comment("下单用户 ID").
			Optional().
			Nillable(),
		field.String("source").
			Comment("订单来源：miniapp/manual").
			Default("miniapp").
			Validate(validateOrderSource),
		field.String("status").
			Comment("订单状态").
			Default("pending_payment").
			Validate(validateOrderStatus),
		field.Int64("amount").
			Comment("订单金额（分）").
			Default(0).
			NonNegative(),
		field.String("request_id").
			Comment("小程序提交幂等键").
			Optional().
			Nillable(),
		field.String("prepay_id").
			Comment("微信预支付单号").
			Optional().
			Nillable(),
		field.Time("expire_at").
			Comment("待支付有效期").
			Optional().
			Nillable(),
		field.Time("paid_at").
			Comment("支付时间").
			Optional().
			Nillable(),
		field.Time("canceled_at").
			Comment("取消时间").
			Optional().
			Nillable(),
		field.String("cancel_reason").
			Comment("取消原因：user_cancel/pay_failed/system").
			Optional().
			Nillable().
			Validate(validateCancelReason),
		field.UUID("created_by_admin_id", uuid.Nil).
			Comment("人工录入管理员").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 orders 表索引与部分唯一约束。
func (Order) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("order_no").Unique().StorageKey("uq_orders_order_no"),
		// 同用户同幂等键唯一（request_id 为空不约束）
		index.Fields("user_id", "request_id").
			Unique().
			StorageKey("uq_orders_request").
			Annotations(entsql.IndexWhere("request_id IS NOT NULL")),
		index.Fields("user_id").StorageKey("idx_orders_user"),
		index.Fields("status").StorageKey("idx_orders_status"),
		index.Fields("status", "expire_at").StorageKey("idx_orders_status_expire"),
	}
}

func validateOrderSource(v string) error {
	switch v {
	case "miniapp", "manual":
		return nil
	default:
		return fmt.Errorf("invalid order source: %s", v)
	}
}

func validateOrderStatus(v string) error {
	switch v {
	case "pending_payment", "paid", "canceled", "refunding", "refunded":
		return nil
	default:
		return fmt.Errorf("invalid order status: %s", v)
	}
}

func validateCancelReason(v string) error {
	switch v {
	case "user_cancel", "pay_failed", "system":
		return nil
	default:
		return fmt.Errorf("invalid cancel reason: %s", v)
	}
}
