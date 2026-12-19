package schema

import (
	"fmt"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// OrderItem 是订单明细表（只追加，仅 created_at），对应数据库文档 v6 中的 order_items 表。
type OrderItem struct {
	ent.Schema
}

// Mixin 仅复用标准 UUID 主键；明细只追加，不包含 updated_at。
func (OrderItem) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
	}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (OrderItem) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "order_items",
			Checks: map[string]string{
				"unit_price_non_negative": "unit_price >= 0",
				"quantity_positive":       "quantity > 0",
				"amount_non_negative":     "amount >= 0",
			},
		},
	}
}

// Fields 定义 order_items 表业务字段。
func (OrderItem) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("order_id", uuid.Nil).
			Comment("所属订单 ID"),
		field.String("item_type").
			Comment("明细类型：registration_fee/add_on").
			Validate(validateOrderItemType),
		field.UUID("ref_id", uuid.Nil).
			Comment("关联业务 ID").
			Optional().
			Nillable(),
		field.String("name_snapshot").
			Comment("下单时名称快照").
			NotEmpty(),
		field.Int64("unit_price").
			Comment("下单时单价（分）").
			NonNegative(),
		field.Int("quantity").
			Comment("数量").
			Default(1).
			Positive(),
		field.Int64("amount").
			Comment("明细金额（分）").
			NonNegative(),
		field.Time("created_at").
			Comment("创建时间").
			Immutable().
			Default(time.Now),
	}
}

// Indexes 定义 order_items 表索引与部分唯一约束。
func (OrderItem) Indexes() []ent.Index {
	return []ent.Index{
		// 同一订单内相同明细类型与 ref_id 唯一（ref_id 为空不约束）
		index.Fields("order_id", "item_type", "ref_id").
			Unique().
			StorageKey("uq_order_items_ref").
			Annotations(entsql.IndexWhere("ref_id IS NOT NULL")),
		index.Fields("order_id").StorageKey("idx_order_items_order"),
		index.Fields("item_type", "ref_id").StorageKey("idx_order_items_item_ref"),
	}
}

func validateOrderItemType(v string) error {
	switch v {
	case "registration_fee", "add_on":
		return nil
	default:
		return fmt.Errorf("invalid order item type: %s", v)
	}
}
