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

// InstitutionEventRate 是赛事专属返点比例表，对应数据库文档 3.11 节中的
// institution_event_rates 表。同一 (event_id, institution_id) 唯一，用于可选覆盖
// 机构默认返点比例 institutions.commission_rate。
type InstitutionEventRate struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (InstitutionEventRate) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (InstitutionEventRate) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "institution_event_rates",
			Checks: map[string]string{
				"institution_event_rates_commission_rate_range": "commission_rate >= 0 AND commission_rate <= 10000",
			},
		},
	}
}

// Fields 定义 institution_event_rates 表业务字段。
func (InstitutionEventRate) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("event_id", uuid.Nil).Comment("赛事 ID"),
		field.UUID("institution_id", uuid.Nil).Comment("机构 ID"),
		field.Int("commission_rate").
			Comment("赛事专属返点比例（万分比，0-10000）").
			Validate(validateInstitutionEventRate),
		field.UUID("created_by_admin_id", uuid.Nil).
			Comment("最近一次设置该比例的管理员 ID").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 institution_event_rates 表索引与唯一约束。
func (InstitutionEventRate) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("event_id", "institution_id").
			Unique().
			StorageKey("uq_institution_event_rates_event_institution"),
		index.Fields("institution_id").
			StorageKey("idx_institution_event_rates_institution"),
	}
}

func validateInstitutionEventRate(v int) error {
	if v < 0 || v > 10000 {
		return fmt.Errorf("invalid institution event commission rate: %d", v)
	}
	return nil
}
