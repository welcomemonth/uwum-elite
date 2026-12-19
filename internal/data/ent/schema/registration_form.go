package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"github.com/google/uuid"
)

// RegistrationForm 是报名文本资料表，对应数据库文档 v6 中的 registration_forms 表。
// 与报名单 1:1，主键列沿用 registration_id（通过 StorageKey 映射 ent 的 id 字段）。
type RegistrationForm struct {
	ent.Schema
}

// Annotations 固定表名。
func (RegistrationForm) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "registration_forms"},
	}
}

// Fields 定义 registration_forms 表业务字段。
func (RegistrationForm) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("id", uuid.Nil).
			StorageKey("registration_id").
			Comment("报名单 ID（1:1 主键）").
			Immutable(),
		field.String("program_name").
			Comment("节目名称").
			Optional().
			Nillable(),
		field.String("teacher_name").
			Comment("指导教师").
			Optional().
			Nillable(),
		field.String("express_address").
			Comment("快递地址").
			Optional().
			Nillable(),
		field.String("work_intro").
			Comment("作品说明").
			Optional().
			Nillable(),
		field.String("special_req").
			Comment("特殊要求").
			Optional().
			Nillable(),
		field.Time("created_at").
			Comment("创建时间").
			Immutable().
			Default(time.Now),
		field.Time("updated_at").
			Comment("更新时间").
			Default(time.Now).
			UpdateDefault(time.Now),
	}
}
