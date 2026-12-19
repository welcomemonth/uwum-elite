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

// AudioReviewItem 是上传来源的音频条目表（只追加，仅 created_at），
// 对应数据库文档 v6 中的 audio_review_items 表。
type AudioReviewItem struct {
	ent.Schema
}

// Mixin 仅复用标准 UUID 主键；只追加表不包含 updated_at。
func (AudioReviewItem) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
	}
}

// Annotations 固定表名。
func (AudioReviewItem) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "audio_review_items"},
	}
}

// Fields 定义 audio_review_items 表业务字段。
func (AudioReviewItem) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("session_id", uuid.Nil).
			Comment("所属会话 ID"),
		field.String("group_name").
			Comment("组别").
			Optional().
			Nillable(),
		field.String("entry_no").
			Comment("编号").
			Optional().
			Nillable(),
		field.String("player_name").
			Comment("选手姓名").
			Optional().
			Nillable(),
		field.String("program_name").
			Comment("节目名").
			Optional().
			Nillable(),
		field.String("original_filename").
			Comment("原始文件名").
			NotEmpty(),
		field.String("audio_path").
			Comment("音频相对路径").
			NotEmpty(),
		field.Int("sort_order").
			Comment("排序序号").
			Default(0),
		field.Time("created_at").
			Comment("创建时间").
			Immutable().
			Default(time.Now),
	}
}

// Indexes 定义 audio_review_items 表索引。
func (AudioReviewItem) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("session_id", "sort_order", "id").StorageKey("idx_audio_review_items_session"),
	}
}
