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

// EventGroup 是赛事组别×舞种配置表，对应数据库文档 v6 中的 event_groups 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type EventGroup struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (EventGroup) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Fields 定义 event_groups 表业务字段。
func (EventGroup) Fields() []ent.Field {
	return []ent.Field{
		// 所属赛事 ID（events.id）
		field.UUID("event_id", uuid.Nil).
			Comment("所属赛事 ID"),

		// 组别：U11 / U13 / U15
		field.String("level").
			Comment("组别：U11/U13/U15").
			Validate(validateGroupLevel),

		// 舞种：classical / folk
		field.String("dance_type").
			Comment("舞种：classical/folk").
			Validate(validateDanceType),

		// 出生年份范围
		field.Int("birth_year_from").
			Comment("出生起始年份").
			Positive(),
		field.Int("birth_year_to").
			Comment("出生结束年份").
			Positive(),

		// 名额上限
		field.Int("quota").
			Comment("名额上限").
			Validate(validatePositiveQuota),

		// 已占名额，原子条件 UPDATE 维护
		field.Int("taken").
			Comment("已占名额").
			Default(0).
			NonNegative(),

		// 是否开放报名
		field.Bool("enabled").
			Comment("是否启用").
			Default(true),
	}
}

// Annotations 定义数据库级 CHECK 约束，作为业务规则的最后一道兜底。
func (EventGroup) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Checks(map[string]string{
			"birth_year_range":   "birth_year_from <= birth_year_to",
			"taken_non_negative": "taken >= 0",
			"taken_within_quota": "taken <= quota",
		}),
	}
}

// Indexes 定义 event_groups 表索引。
func (EventGroup) Indexes() []ent.Index {
	return []ent.Index{
		// 同一赛事下组别×舞种唯一
		index.Fields("event_id", "level", "dance_type").
			Unique().
			StorageKey("uq_event_groups_event_level_dance"),
		index.Fields("event_id").StorageKey("idx_event_groups_event"),
	}
}

// validateGroupLevel 校验组别枚举值。
func validateGroupLevel(v string) error {
	switch v {
	case "U11", "U13", "U15":
		return nil
	default:
		return fmt.Errorf("invalid event group level: %s", v)
	}
}

// validateDanceType 校验舞种枚举值。
func validateDanceType(v string) error {
	switch v {
	case "classical", "folk":
		return nil
	default:
		return fmt.Errorf("invalid dance type: %s", v)
	}
}

// validatePositiveQuota 校验名额为正整数。
func validatePositiveQuota(v int) error {
	if v <= 0 {
		return fmt.Errorf("quota must be positive: %d", v)
	}
	return nil
}
