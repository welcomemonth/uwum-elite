package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// AddOnService 是增值服务目录表，对应数据库文档 v6 中的 add_on_services 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type AddOnService struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (AddOnService) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名，避免依赖默认复数规则。
func (AddOnService) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "add_on_services",
			Checks: map[string]string{
				"price_non_negative": "price >= 0",
			},
		},
	}
}

// Fields 定义 add_on_services 表业务字段。
func (AddOnService) Fields() []ent.Field {
	return []ent.Field{
		field.String("name").
			Comment("增值服务名称").
			NotEmpty(),
		field.Int64("price").
			Comment("单价（分）").
			Default(0).
			NonNegative(),
		field.String("summary").
			Comment("摘要").
			Default(""),
		field.String("detail").
			Comment("详细说明").
			Default(""),
		field.Bool("enabled").
			Comment("是否启用").
			Default(true),
	}
}

// Indexes 定义 add_on_services 表索引。
func (AddOnService) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("enabled").StorageKey("idx_add_on_services_enabled"),
	}
}
