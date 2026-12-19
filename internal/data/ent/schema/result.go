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

// Result 是成绩表，对应数据库文档 v6 中的 results 表。
type Result struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Result) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (Result) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "results",
			Checks: map[string]string{
				"points_non_negative":       "points >= 0",
				"prize_amount_non_negative": "prize_amount >= 0",
			},
		},
	}
}

// Fields 定义 results 表业务字段。
func (Result) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("event_id", uuid.Nil).Comment("赛事 ID"),
		field.UUID("board_id", uuid.Nil).Comment("榜单 ID"),
		field.UUID("player_id", uuid.Nil).Comment("选手 ID"),
		field.UUID("institution_id", uuid.Nil).Comment("机构 ID").Optional().Nillable(),
		field.String("institution_name_snapshot").Comment("机构名称快照").Optional().Nillable(),
		field.String("award").Comment("奖项").Validate(validateResultAward),
		field.Float("regular_total").Comment("常规赛总分").Optional().Nillable(),
		field.Float("final_total").Comment("决赛总分").Optional().Nillable(),
		field.Int("points").Comment("积分").Default(0).NonNegative(),
		field.Int64("prize_amount").Comment("奖金（分）").Default(0).NonNegative(),
		field.Bool("advanced_to_final").Comment("是否晋级决赛").Default(false),
		field.String("remark").Comment("备注").Optional().Nillable(),
		field.String("status").Comment("状态：published/corrected/voided").Default("published").Validate(validateResultStatus),
		field.String("import_batch").Comment("导入批次").Optional().Nillable(),
		field.UUID("created_by_admin_id", uuid.Nil).Comment("操作管理员").Optional().Nillable(),
	}
}

// Indexes 定义 results 表索引与部分唯一约束。
func (Result) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("event_id", "board_id", "player_id").
			Unique().StorageKey("uq_results_published").
			Annotations(entsql.IndexWhere("status = 'published'")),
		index.Fields("board_id", "player_id").StorageKey("idx_results_board_player"),
		index.Fields("event_id").StorageKey("idx_results_event"),
		index.Fields("player_id").StorageKey("idx_results_player"),
	}
}

func validateResultAward(v string) error {
	switch v {
	case "champion", "runner_up", "third", "elite_dancer", "special_gold", "gold", "silver":
		return nil
	default:
		return fmt.Errorf("invalid result award: %s", v)
	}
}

func validateResultStatus(v string) error {
	switch v {
	case "published", "corrected", "voided":
		return nil
	default:
		return fmt.Errorf("invalid result status: %s", v)
	}
}
