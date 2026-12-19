package schema

import (
	"fmt"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// ResultScore 是评委打分表（只追加，仅 created_at），对应数据库文档 v6 中的 result_scores 表。
type ResultScore struct {
	ent.Schema
}

// Mixin 仅复用标准 UUID 主键；只追加表不包含 updated_at。
func (ResultScore) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (ResultScore) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "result_scores",
			Checks: map[string]string{
				"judge_no_positive": "judge_no > 0",
			},
		},
	}
}

// Fields 定义 result_scores 表业务字段。
func (ResultScore) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("result_id", uuid.Nil).Comment("所属成绩 ID"),
		field.String("round").Comment("轮次：regular/final").Validate(validateScoreRound),
		field.Int("judge_no").Comment("评委序号").Positive(),
		field.Float("score").Comment("打分"),
		field.Time("created_at").Comment("创建时间").Immutable().Default(time.Now),
	}
}

// Indexes 定义 result_scores 表索引与唯一约束。
func (ResultScore) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("result_id", "round", "judge_no").
			Unique().StorageKey("uq_result_scores_result_round_judge"),
		index.Fields("result_id").StorageKey("idx_result_scores_result"),
	}
}

func validateScoreRound(v string) error {
	switch v {
	case "regular", "final":
		return nil
	default:
		return fmt.Errorf("invalid score round: %s", v)
	}
}
