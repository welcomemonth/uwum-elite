package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
)

// Settings 是键值配置表，对应数据库文档 v6 中的 settings 表。
// 主键列为 key（通过 StorageKey 将 ent 的 id 字段映射到 key 列）。
type Settings struct {
	ent.Schema
}

// Mixin 复用标准时间戳字段。
func (Settings) Mixin() []ent.Mixin {
	return []ent.Mixin{TimeMixin{}}
}

// Annotations 固定表名。
func (Settings) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "settings"}}
}

// Fields 定义 settings 表业务字段。
func (Settings) Fields() []ent.Field {
	return []ent.Field{
		field.String("id").
			StorageKey("key").
			Comment("配置键").
			Immutable().
			NotEmpty(),
		field.String("value").
			Comment("JSON 值").
			NotEmpty(),
	}
}
