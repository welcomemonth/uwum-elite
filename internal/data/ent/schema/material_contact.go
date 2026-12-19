package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// MaterialContact 是资料催收联系记录表（只追加，仅 created_at），
// 对应数据库文档 v6 中的 material_contacts 表。
type MaterialContact struct {
	ent.Schema
}

// Mixin 仅复用标准 UUID 主键；只追加表不包含 updated_at。
func (MaterialContact) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
	}
}

// Annotations 固定表名。
func (MaterialContact) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "material_contacts"},
	}
}

// Fields 定义 material_contacts 表业务字段。
func (MaterialContact) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("registration_id", uuid.Nil).
			Comment("报名单 ID"),
		field.String("note").
			Comment("催收备注（≤200 字）").
			Optional().
			Nillable(),
		field.UUID("created_by_admin_id", uuid.Nil).
			Comment("操作管理员 ID").
			Optional().
			Nillable(),
		field.Time("created_at").
			Comment("催收时间").
			Immutable().
			Default(time.Now),
	}
}

// Indexes 定义 material_contacts 表索引。
func (MaterialContact) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("registration_id").StorageKey("idx_material_contacts_registration"),
	}
}
