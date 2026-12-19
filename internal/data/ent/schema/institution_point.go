package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// InstitutionPoint 是机构年度榜快照表，对应数据库文档 v6 中的 institution_points 表。
type InstitutionPoint struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (InstitutionPoint) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名。
func (InstitutionPoint) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "institution_points"}}
}

// Fields 定义 institution_points 表业务字段。
func (InstitutionPoint) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("season_id", uuid.Nil).Comment("赛季 ID"),
		field.String("institution_name").Comment("机构名称").NotEmpty(),
		field.Int("total_points").Comment("年度总积分").Default(0).NonNegative(),
		field.Int("player_count").Comment("旗下上榜选手数").Default(0),
		field.Int("rank").Comment("排名").Optional().Nillable(),
		field.Time("computed_at").Comment("计算时间").Optional().Nillable(),
	}
}

// Indexes 定义 institution_points 表索引与唯一约束。
func (InstitutionPoint) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("season_id", "institution_name").
			Unique().StorageKey("uq_institution_points_season_name"),
		index.Fields("season_id", "total_points").StorageKey("idx_institution_points_season_total"),
	}
}
