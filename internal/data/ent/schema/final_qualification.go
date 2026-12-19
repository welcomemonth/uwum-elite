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

// FinalQualification 是总决赛资格名单表，对应数据库文档 v6 中的 final_qualifications 表。
type FinalQualification struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (FinalQualification) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名。
func (FinalQualification) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "final_qualifications"}}
}

// Fields 定义 final_qualifications 表业务字段。
func (FinalQualification) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("season_id", uuid.Nil).Comment("赛季 ID"),
		field.UUID("board_id", uuid.Nil).Comment("榜单 ID"),
		field.UUID("player_id", uuid.Nil).Comment("选手 ID"),
		field.String("source").Comment("来源：auto_direct/manual_direct/points/manual").Validate(validateQualificationSource),
		field.String("reason").Comment("原因").Optional().Nillable(),
		field.String("status").Comment("状态：valid/canceled").Default("valid").Validate(validateQualificationStatus),
		field.UUID("created_by_admin_id", uuid.Nil).Comment("操作管理员").Optional().Nillable(),
	}
}

// Indexes 定义 final_qualifications 表部分唯一约束。
func (FinalQualification) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("season_id", "board_id", "player_id").
			Unique().StorageKey("uq_final_qualifications_valid").
			Annotations(entsql.IndexWhere("status = 'valid'")),
	}
}

func validateQualificationSource(v string) error {
	switch v {
	case "auto_direct", "manual_direct", "points", "manual":
		return nil
	default:
		return fmt.Errorf("invalid qualification source: %s", v)
	}
}

func validateQualificationStatus(v string) error {
	switch v {
	case "valid", "canceled":
		return nil
	default:
		return fmt.Errorf("invalid qualification status: %s", v)
	}
}
