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

// JudgeDevice 是在线评分设备与进度表：只保存在线（60s 内有心跳）的设备，每场赛事最多 3 行。
type JudgeDevice struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (JudgeDevice) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (JudgeDevice) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "judge_devices",
			Checks: map[string]string{
				"slot_no_range":              "slot_no BETWEEN 1 AND 3",
				"current_index_non_negative": "current_index >= 0",
			},
		},
	}
}

// Fields 定义 judge_devices 表业务字段。
func (JudgeDevice) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("event_id", uuid.Nil).
			Comment("所属赛事 ID"),
		field.String("device_id").
			Comment("前端 localStorage 设备标识").
			NotEmpty(),
		field.Int("slot_no").
			Comment("评委席位号 1/2/3").
			Validate(validateJudgeSlotNo),
		field.Time("last_seen_at").
			Comment("最近心跳时间").
			Default(time.Now),
		field.String("current_level").
			Comment("当前组别：U11/U13/U15").
			Optional().
			Nillable().
			Validate(validateGroupLevel),
		field.String("current_dance_type").
			Comment("当前舞种：classical/folk").
			Optional().
			Nillable().
			Validate(validateDanceType),
		field.String("current_round").
			Comment("当前轮次：regular/final").
			Optional().
			Nillable().
			Validate(validateScoreRound),
		field.Int("current_index").
			Comment("当前选手序号：0=未进入评分页；1..N=当前第几位；N+1=本轮已完成").
			Default(0).
			NonNegative(),
		field.Bool("pending").
			Comment("当前选手已提交但受进度偏差约束，等待其他评委同步").
			Default(false),
	}
}

// Indexes 定义 judge_devices 表索引与唯一约束。
func (JudgeDevice) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("event_id", "slot_no").Unique().StorageKey("uq_judge_devices_event_slot"),
		index.Fields("event_id", "device_id").Unique().StorageKey("uq_judge_devices_event_device"),
		index.Fields("last_seen_at").StorageKey("idx_judge_devices_last_seen_at"),
	}
}

// validateJudgeSlotNo 校验评委席位号范围。
func validateJudgeSlotNo(v int) error {
	if v < 1 || v > 3 {
		return fmt.Errorf("invalid judge slot_no: %d", v)
	}
	return nil
}
