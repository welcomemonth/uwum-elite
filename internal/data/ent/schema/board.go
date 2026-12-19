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

// Board 是赛季榜单表（赛季 × 组别 × 舞种），对应数据库文档 v6 中的 boards 表。
type Board struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Board) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名。
func (Board) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "boards"}}
}

// Fields 定义 boards 表业务字段。
func (Board) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("season_id", uuid.Nil).Comment("所属赛季 ID"),
		field.String("level").Comment("组别：U11/U13/U15").Validate(validateRankingLevel),
		field.String("dance_type").Comment("舞种：classical/folk").Validate(validateRankingDanceType),
		field.String("status").Comment("状态").Default("active"),
		field.Time("published_at").Comment("发布时间").Optional().Nillable(),
	}
}

// Indexes 定义 boards 表索引与唯一约束。
func (Board) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("season_id", "level", "dance_type").
			Unique().StorageKey("uq_boards_season_level_dance"),
	}
}

func validateRankingLevel(v string) error {
	switch v {
	case "U11", "U13", "U15":
		return nil
	default:
		return fmt.Errorf("invalid ranking level: %s", v)
	}
}

func validateRankingDanceType(v string) error {
	switch v {
	case "classical", "folk":
		return nil
	default:
		return fmt.Errorf("invalid ranking dance_type: %s", v)
	}
}
