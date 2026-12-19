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

// Prize 是奖金明细单表，对应数据库文档 v6 中的 prizes 表。
type Prize struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Prize) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束（选手奖与机构奖二选一）。
func (Prize) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "prizes",
			Checks: map[string]string{
				"amount_non_negative":      "amount >= 0",
				"prize_grantee_exclusive": "((player_id IS NOT NULL AND institution_name IS NULL) OR (player_id IS NULL AND institution_name IS NOT NULL))",
			},
		},
	}
}

// Fields 定义 prizes 表业务字段。
func (Prize) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("season_id", uuid.Nil).Comment("赛季 ID"),
		field.UUID("event_id", uuid.Nil).Comment("赛事 ID").Optional().Nillable(),
		field.UUID("board_id", uuid.Nil).Comment("榜单 ID").Optional().Nillable(),
		field.UUID("player_id", uuid.Nil).Comment("选手 ID（选手奖）").Optional().Nillable(),
		field.String("institution_name").Comment("机构名称（机构奖）").Optional().Nillable(),
		field.String("award").Comment("奖项").NotEmpty(),
		field.Int64("amount").Comment("金额（分）").NonNegative(),
		field.String("status").Comment("状态：pending/granted/skipped").Default("pending").Validate(validatePrizeStatus),
		field.Time("granted_at").Comment("发放时间").Optional().Nillable(),
		field.String("grantee_note").Comment("领取备注/调整原因").Optional().Nillable(),
	}
}

// Indexes 定义 prizes 表索引。
func (Prize) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("season_id", "status").StorageKey("idx_prizes_season_status"),
		index.Fields("event_id").StorageKey("idx_prizes_event"),
	}
}

func validatePrizeStatus(v string) error {
	switch v {
	case "pending", "granted", "skipped":
		return nil
	default:
		return fmt.Errorf("invalid prize status: %s", v)
	}
}
