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

// JudgeScore 是现场评委评分采集表（只追加，确认后不可修改）。
type JudgeScore struct {
	ent.Schema
}

// Mixin 仅复用标准 UUID 主键；只追加表不包含 updated_at。
func (JudgeScore) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (JudgeScore) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "judge_scores",
			Checks: map[string]string{
				"judge_no_range": "judge_no BETWEEN 1 AND 3",
				"score_range":    "score >= 1 AND score <= 100",
			},
		},
	}
}

// Fields 定义 judge_scores 表业务字段。
func (JudgeScore) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("event_id", uuid.Nil).Comment("赛事 ID"),
		field.String("level").Comment("组别：U11/U13/U15").Validate(validateGroupLevel),
		field.String("dance_type").Comment("舞种：classical/folk").Validate(validateDanceType),
		field.String("round").Comment("轮次：regular/final").Validate(validateScoreRound),
		field.UUID("player_id", uuid.Nil).Comment("选手 ID"),
		field.Int("judge_no").Comment("评委序号 1/2/3").Validate(validateJudgeSlotNo),
		field.Float("score").Comment("评分 1.0-100.0（一位小数）").Validate(validateJudgeScoreValue),
		field.String("device_id").Comment("提交设备标识").NotEmpty(),
		field.Time("created_at").Comment("提交时间").Immutable().Default(time.Now),
	}
}

// Indexes 定义 judge_scores 表索引与唯一约束。
func (JudgeScore) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("event_id", "level", "dance_type", "round", "player_id", "judge_no").
			Unique().
			StorageKey("uq_judge_scores_event_scope_player_judge"),
		index.Fields("player_id").StorageKey("idx_judge_scores_player_id"),
	}
}

// validateJudgeScoreValue 校验评分范围（1.0-100.0）。
func validateJudgeScoreValue(v float64) error {
	if v < 1 || v > 100 {
		return fmt.Errorf("invalid judge score: %v", v)
	}
	return nil
}
