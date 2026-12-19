package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// PlayerPoint 是选手积分快照表，对应数据库文档 v6 中的 player_points 表。
type PlayerPoint struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (PlayerPoint) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (PlayerPoint) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "player_points",
			Checks: map[string]string{
				"total_points_non_negative": "total_points >= 0",
			},
		},
	}
}

// Fields 定义 player_points 表业务字段。
func (PlayerPoint) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("season_id", uuid.Nil).Comment("赛季 ID"),
		field.UUID("board_id", uuid.Nil).Comment("榜单 ID"),
		field.UUID("player_id", uuid.Nil).Comment("选手 ID"),
		field.Int("total_points").Comment("年度总积分").Default(0).NonNegative(),
		field.String("used_event_ids").Comment("计入场次 JSON").Default("[]"),
		field.Int("rank").Comment("排名（隐藏为空）").Optional().Nillable(),
		field.String("display_name").Comment("展示名").Optional().Nillable(),
		field.Bool("hidden").Comment("是否隐藏").Default(false),
		field.Time("computed_at").Comment("计算时间").Optional().Nillable(),
	}
}

// Indexes 定义 player_points 表索引与唯一约束。
func (PlayerPoint) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("season_id", "board_id", "player_id").
			Unique().StorageKey("uq_player_points_season_board_player"),
		index.Fields("board_id", "total_points").StorageKey("idx_player_points_board_total"),
	}
}
