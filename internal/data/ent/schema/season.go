package schema

import (
	"fmt"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// 赛季状态常量，与接口层/数据库中的 lowercase 字符串保持一致。
const (
	seasonStatusUpcoming = "upcoming"
	seasonStatusActive   = "active"
	seasonStatusArchived = "archived"
)

// Season 是赛季表的 Ent schema，对应数据库文档 v6 中的 seasons 表。
// 主键 id 与审计列 created_at / updated_at 由 IDMixin、TimeMixin 提供。
type Season struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Season) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Fields 定义 seasons 表业务字段。
func (Season) Fields() []ent.Field {
	return []ent.Field{
		// 赛季名称，不允许为空
		field.String("name").
			Comment("赛季名称").
			NotEmpty(),

		// 赛季开始日期，允许为空
		field.Time("start_date").
			Comment("赛季开始日期").
			Optional().
			Nillable(),

		// 赛季结束日期，允许为空；与开始日期的先后关系在 biz 层校验
		field.Time("end_date").
			Comment("赛季结束日期").
			Optional().
			Nillable(),

		// 赛季状态：upcoming / active / archived，默认 upcoming
		field.String("status").
			Comment("赛季状态：upcoming/active/archived").
			Default(seasonStatusUpcoming).
			Validate(validateSeasonStatus),

		// 系统级组别年龄规则（JSON），只读，由服务端维护；空字符串表示未配置
		field.String("group_rules").
			Comment("系统级组别年龄规则（JSON，只读）").
			Default(""),

		// 归档时间，仅归档后的赛季有值
		field.Time("archived_at").
			Comment("归档时间").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 seasons 表索引。
func (Season) Indexes() []ent.Index {
	return []ent.Index{
		// 部分唯一索引：同一时间最多只有一个 active 状态的赛季。
		// 迁移后会生成 uq_seasons_single_active ON seasons(status) WHERE status = 'active'。
		index.Fields("status").
			Unique().
			StorageKey("uq_seasons_single_active").
			Annotations(entsql.IndexWhere("status = 'active'")),
	}
}

// validateSeasonStatus 校验状态值只能是预定义枚举之一。
func validateSeasonStatus(s string) error {
	switch s {
	case seasonStatusUpcoming, seasonStatusActive, seasonStatusArchived:
		return nil
	default:
		return fmt.Errorf("invalid season status: %s", s)
	}
}
