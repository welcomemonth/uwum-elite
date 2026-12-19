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

// AdminLog 是操作日志表（只追加，仅 created_at），对应数据库文档 v6 中的 admin_logs 表。
type AdminLog struct {
	ent.Schema
}

// Mixin 仅复用标准 UUID 主键；只追加表不包含 updated_at。
func (AdminLog) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}}
}

// Annotations 固定表名。
func (AdminLog) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "admin_logs"}}
}

// Fields 定义 admin_logs 表业务字段。
func (AdminLog) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("admin_id", uuid.Nil).Comment("操作管理员 ID（空=系统动作）").Optional().Nillable(),
		field.String("action").Comment("操作类型").NotEmpty(),
		field.String("target_type").Comment("目标类型").Optional().Nillable(),
		field.String("target_id").Comment("目标 ID（UUID 或 settings key）").Optional().Nillable(),
		field.String("detail").Comment("操作详情 JSON").Optional().Nillable(),
		field.Time("created_at").Comment("创建时间").Immutable().Default(time.Now),
	}
}

// Indexes 定义 admin_logs 表索引。
func (AdminLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("admin_id").StorageKey("idx_admin_logs_admin"),
		index.Fields("target_type", "target_id").StorageKey("idx_admin_logs_target"),
	}
}
