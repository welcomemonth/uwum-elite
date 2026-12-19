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

// LotteryGroup 是抽签字母分组表，对应数据库文档 v6 中的 lottery_groups 表。
type LotteryGroup struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (LotteryGroup) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名。
func (LotteryGroup) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "lottery_groups"},
	}
}

// Fields 定义 lottery_groups 表业务字段。
func (LotteryGroup) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("session_id", uuid.Nil).Comment("所属抽签会话 ID"),
		field.String("genre").Comment("舞种：classical/folk").Validate(validateDanceType),
		field.String("age_group").Comment("年龄组：U11/U13/U15").Validate(validateGroupLevel),
		field.String("letter").Comment("分组字母").NotEmpty(),
		field.Int("size").Comment("分组容量").Validate(validatePositiveSize),
	}
}

// Indexes 定义 lottery_groups 表索引与唯一约束。
func (LotteryGroup) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("session_id", "genre", "age_group", "letter").
			Unique().
			StorageKey("uq_lottery_groups_session_genre_age_letter"),
		index.Fields("session_id").StorageKey("idx_lottery_groups_session"),
	}
}

func validatePositiveSize(v int) error {
	if v <= 0 {
		return fmt.Errorf("size must be positive: %d", v)
	}
	return nil
}
