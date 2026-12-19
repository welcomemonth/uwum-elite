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

// InstitutionBalanceLog 是机构余额流水表，对应数据库文档 3.11 节 institution_balance_logs 表。
// 只追加，仅包含 created_at，不含 updated_at。
type InstitutionBalanceLog struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键。
func (InstitutionBalanceLog) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (InstitutionBalanceLog) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "institution_balance_logs",
			Checks: map[string]string{
				"institution_balance_log_amount_positive": "amount > 0",
				"institution_balance_log_type_valid": "type IN ('commission', 'settle', 'commission_cancel', 'commission_reverse', 'withdraw_freeze', 'withdraw_success', 'withdraw_unfreeze', 'adjust')",
				"institution_balance_log_ref_type_valid": "ref_type IS NULL OR ref_type IN ('commission', 'withdrawal', 'admin')",
			},
		},
	}
}

// Fields 定义 institution_balance_logs 表业务字段。
func (InstitutionBalanceLog) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("institution_id", uuid.Nil).Comment("所属机构 ID"),
		field.String("type").Comment("动账类型").Validate(validateBalanceLogType),
		field.Int64("amount").Comment("本次业务变动金额（分，正数）"),
		field.Int64("pending_before").Comment("变动前未结算余额").Default(0),
		field.Int64("pending_after").Comment("变动后未结算余额").Default(0),
		field.Int64("available_before").Comment("变动前可提现余额").Default(0),
		field.Int64("available_after").Comment("变动后可提现余额").Default(0),
		field.Int64("withdrawing_before").Comment("变动前提现中余额").Default(0),
		field.Int64("withdrawing_after").Comment("变动后提现中余额").Default(0),
		field.String("ref_type").Comment("关联类型：commission/withdrawal/admin").Optional().Nillable().Validate(validateBalanceRefType),
		field.UUID("ref_id", uuid.Nil).Comment("关联佣金或提现单 ID").Optional().Nillable(),
		field.String("idempotency_key").Comment("幂等键").NotEmpty().Unique(),
		field.UUID("operator_admin_id", uuid.Nil).Comment("adjust 操作管理员 ID").Optional().Nillable(),
		field.String("remark").Comment("备注").Optional().Nillable(),
		field.Time("created_at").Immutable().Default(time.Now),
	}
}

// Indexes 定义 institution_balance_logs 表索引。
func (InstitutionBalanceLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("institution_id", "created_at").
			StorageKey("idx_institution_balance_logs_institution_created"),
		index.Fields("ref_type", "ref_id").
			StorageKey("idx_institution_balance_logs_ref"),
	}
}

func validateBalanceLogType(v string) error {
	switch v {
	case "commission", "settle", "commission_cancel", "commission_reverse",
		"withdraw_freeze", "withdraw_success", "withdraw_unfreeze", "adjust":
		return nil
	default:
		return fmt.Errorf("invalid institution balance log type: %s", v)
	}
}

func validateBalanceRefType(v string) error {
	if v == "" {
		return nil
	}
	switch v {
	case "commission", "withdrawal", "admin":
		return nil
	default:
		return fmt.Errorf("invalid institution balance log ref type: %s", v)
	}
}
