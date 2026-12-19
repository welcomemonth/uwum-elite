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

// InstitutionCommission 是机构返点佣金明细表，对应数据库文档 3.11 节 institution_commissions 表。
// 一条订单明细最多生成一笔佣金（order_item_id 唯一），金额以分存储。
type InstitutionCommission struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (InstitutionCommission) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (InstitutionCommission) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "institution_commissions",
			Checks: map[string]string{
				"commission_rate_range":          "commission_rate >= 0 AND commission_rate <= 10000",
				"base_amount_non_negative":       "base_amount >= 0",
				"commission_amount_non_negative": "commission_amount >= 0",
				"reversed_amount_range":          "reversed_amount >= 0 AND reversed_amount <= commission_amount",
				"commission_status_valid":        "status IN ('pending', 'settled', 'canceled', 'partially_reversed', 'reversed')",
			},
		},
	}
}

// Fields 定义 institution_commissions 表业务字段。
func (InstitutionCommission) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("institution_id", uuid.Nil).Comment("所属机构 ID"),
		field.UUID("attribution_id", uuid.Nil).Comment("归属来源 ID"),
		field.UUID("event_id", uuid.Nil).Comment("赛事 ID"),
		field.UUID("registration_id", uuid.Nil).Comment("报名单 ID（可空，仅供查询）").Optional().Nillable(),
		field.UUID("order_id", uuid.Nil).Comment("订单 ID"),
		field.UUID("order_item_id", uuid.Nil).Comment("计佣订单明细 ID（唯一）"),
		field.String("player_name_snapshot").Comment("选手姓名快照").Optional().Nillable(),
		field.Int64("base_amount").Comment("计佣基数（分）").Default(0),
		field.Int("commission_rate").Comment("万分比快照").Default(0),
		field.Int64("commission_amount").Comment("应计佣金（分）").Default(0),
		field.Int64("reversed_amount").Comment("已冲正金额（分）").Default(0),
		field.String("status").
			Comment("状态：pending/settled/canceled/partially_reversed/reversed").
			Default("pending").
			Validate(validateInstitutionCommissionStatus),
		field.Time("settled_at").Comment("结算时间").Optional().Nillable(),
		field.Time("canceled_at").Comment("取消时间").Optional().Nillable(),
		field.String("cancel_reason").Comment("取消原因").Optional().Nillable(),
	}
}

// Indexes 定义 institution_commissions 表索引与唯一约束。
func (InstitutionCommission) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("order_item_id").
			Unique().
			StorageKey("uq_institution_commissions_order_item"),
		index.Fields("institution_id", "status").
			StorageKey("idx_institution_commissions_institution_status"),
		index.Fields("event_id", "status").
			StorageKey("idx_institution_commissions_event_status"),
	}
}

func validateInstitutionCommissionStatus(v string) error {
	switch v {
	case "pending", "settled", "canceled", "partially_reversed", "reversed":
		return nil
	default:
		return fmt.Errorf("invalid institution commission status: %s", v)
	}
}
