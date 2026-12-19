package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
)

// InstitutionBalance 是机构余额表（一个机构一行），对应数据库文档 3.11 节 institution_balances 表。
// 主键列名为 institution_id（以 UUID 作为主键），金额均以分存储。
type InstitutionBalance struct {
	ent.Schema
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (InstitutionBalance) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "institution_balances",
			Checks: map[string]string{
				"institution_balance_pending_non_negative":     "pending_amount >= 0",
				"institution_balance_withdrawing_non_negative": "withdrawing_amount >= 0",
			},
		},
	}
}

// Fields 定义 institution_balances 表业务字段。
// institution_id 作为唯一主键列（不产生额外的自增 id 列）。
func (InstitutionBalance) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.Nil).
			Comment("机构 ID（主键，列名 institution_id）").
			StorageKey("institution_id").
			Default(newUUID).
			Immutable(),
		field.Int64("pending_amount").Comment("未结算佣金（冻结，不可提现）").Default(0),
		field.Int64("available_amount").Comment("可提现余额（结算后冲正可为负）").Default(0),
		field.Int64("withdrawing_amount").Comment("提现审核/转账中冻结").Default(0),
		field.Int64("total_earned").Comment("累计已结算生效佣金净额（含冲正）").Default(0),
		field.Int64("total_withdrawn").Comment("累计已到账提现金额（实际到账）").Default(0),
		field.Time("created_at").Immutable().Default(time.Now),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}
