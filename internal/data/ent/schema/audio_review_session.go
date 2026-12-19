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

// AudioReviewSession 是音频核对会话表，对应数据库文档 v6 中的 audio_review_sessions 表。
// 1:1 关联 public_links（kind='audio_review'、auth_policy='none'）。
type AudioReviewSession struct {
	ent.Schema
}

// Mixin 仅复用标准 UUID 主键；文档该表未定义 created_at/updated_at。
func (AudioReviewSession) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
	}
}

// Annotations 固定表名。
func (AudioReviewSession) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "audio_review_sessions"},
	}
}

// Fields 定义 audio_review_sessions 表业务字段。
func (AudioReviewSession) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("link_id", uuid.Nil).
			Comment("关联 public_links ID（1:1）"),
		field.UUID("event_id", uuid.Nil).
			Comment("关联赛事 ID（registration 来源必填）").
			Optional().
			Nillable(),
		field.String("title").
			Comment("H5 顶部标题").
			NotEmpty(),
		field.String("source").
			Comment("来源：registration/upload").
			Validate(validateAudioReviewSource),
		field.String("cover_image_path").
			Comment("自定义封面路径").
			Optional().
			Nillable(),
		field.UUID("created_by_admin_id", uuid.Nil).
			Comment("创建管理员").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 audio_review_sessions 表索引与唯一约束。
func (AudioReviewSession) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("link_id").Unique().StorageKey("uq_audio_review_sessions_link_id"),
		index.Fields("event_id").StorageKey("idx_audio_review_sessions_event"),
	}
}

func validateAudioReviewSource(v string) error {
	switch v {
	case "registration", "upload":
		return nil
	default:
		return fmt.Errorf("invalid audio review source: %s", v)
	}
}
