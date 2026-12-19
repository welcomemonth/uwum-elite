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

// LotterySession 是抽签会话表，对应数据库文档 v6 中的 lottery_sessions 表。
type LotterySession struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (LotterySession) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (LotterySession) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "lottery_sessions",
			Checks: map[string]string{
				"remind_before_minutes_non_negative": "remind_before_minutes >= 0",
			},
		},
	}
}

// Fields 定义 lottery_sessions 表业务字段。
func (LotterySession) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("link_id", uuid.Nil).Comment("关联 public_links ID（1:1）"),
		field.UUID("event_id", uuid.Nil).Comment("关联赛事 ID").Optional().Nillable(),
		field.String("event_name").Comment("赛事名称快照").NotEmpty(),
		field.String("source").Comment("来源：excel/event").Validate(validateLotterySource),
		field.Time("start_at").Comment("抽签开始时间").Optional().Nillable(),
		field.Time("end_at").Comment("抽签结束时间").Optional().Nillable(),
		field.Int("remind_before_minutes").
			Comment("截止前提醒分钟数").
			Default(120).
			Validate(validateNonNegative),
		field.String("sms_remind_template").Comment("提醒短信模板").Optional().Nillable(),
		field.String("sms_result_template").Comment("结果短信模板").Optional().Nillable(),
		field.String("competition_time").Comment("比赛时间（Excel 来源）").Optional().Nillable(),
		field.String("competition_venue").Comment("比赛场馆（Excel 来源）").Optional().Nillable(),
		field.UUID("created_by_admin_id", uuid.Nil).Comment("创建管理员").Optional().Nillable(),
	}
}

// Indexes 定义 lottery_sessions 表索引与唯一约束。
func (LotterySession) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("link_id").Unique().StorageKey("uq_lottery_sessions_link_id"),
		index.Fields("event_id").StorageKey("idx_lottery_sessions_event"),
		index.Fields("end_at").StorageKey("idx_lottery_sessions_end"),
	}
}

func validateLotterySource(v string) error {
	switch v {
	case "excel", "event":
		return nil
	default:
		return fmt.Errorf("invalid lottery source: %s", v)
	}
}

func validateNonNegative(v int) error {
	if v < 0 {
		return fmt.Errorf("value must be non-negative: %d", v)
	}
	return nil
}
