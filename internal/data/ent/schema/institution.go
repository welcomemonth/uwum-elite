package schema

import (
	"fmt"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Institution 是机构实体表，对应数据库文档 3.11 节中的 institutions 表。
// 机构是独立于 users / admins 的第三类主体。
type Institution struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Institution) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (Institution) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "institutions",
			Checks: map[string]string{
				"commission_rate_range": "commission_rate >= 0 AND commission_rate <= 10000",
			},
		},
	}
}

// Fields 定义 institutions 表业务字段。
func (Institution) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").Comment("机构全称（唯一）").NotEmpty(),
		field.String("short_name").Comment("机构简称").Optional().Nillable(),
		field.String("contact_name").Comment("联系人").Optional().Nillable(),
		field.String("contact_phone").Comment("联系电话（明文）").Optional().Nillable(),
		field.String("referral_code").Comment("机构专属推荐码（唯一，可空）").Optional().Nillable(),
		field.Int("commission_rate").
			Comment("默认返点比例（万分比，0-10000）").
			Default(1000).
			Validate(validateInstitutionCommissionRate),
		field.String("status").
			Comment("状态：pending/active/disabled").
			Default("pending").
			Validate(validateInstitutionStatus),
	}
}

// Indexes 定义 institutions 表索引与唯一约束。
func (Institution) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("name").Unique().StorageKey("uq_institutions_name"),
		index.Fields("referral_code").Unique().StorageKey("uq_institutions_referral_code"),
	}
}

func validateInstitutionCommissionRate(v int) error {
	if v < 0 || v > 10000 {
		return fmt.Errorf("invalid institution commission rate: %d", v)
	}
	return nil
}

func validateInstitutionStatus(v string) error {
	switch v {
	case "pending", "active", "disabled":
		return nil
	default:
		return fmt.Errorf("invalid institution status: %s", v)
	}
}
