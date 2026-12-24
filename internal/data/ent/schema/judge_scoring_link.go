package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// JudgeScoringLink 是赛事评委评分链接表：每个赛事唯一一条，关联一条 public_links。
type JudgeScoringLink struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (JudgeScoringLink) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名。
func (JudgeScoringLink) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "judge_scoring_links"},
	}
}

// Fields 定义 judge_scoring_links 表业务字段。
func (JudgeScoringLink) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("event_id", uuid.Nil).
			Comment("赛事 ID（一赛事一条）"),
		field.UUID("link_id", uuid.Nil).
			Comment("关联 public_links ID（1:1）"),
		field.UUID("created_by_admin_id", uuid.Nil).
			Comment("创建管理员").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 judge_scoring_links 表索引与唯一约束。
func (JudgeScoringLink) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("event_id").Unique().StorageKey("uq_judge_scoring_links_event_id"),
		index.Fields("link_id").Unique().StorageKey("uq_judge_scoring_links_link_id"),
	}
}
