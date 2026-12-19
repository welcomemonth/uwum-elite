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

// MessageLog 是统一通知发送记录表，对应数据库文档 v6 中的 message_logs 表。
type MessageLog struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (MessageLog) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (MessageLog) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "message_logs",
			Checks: map[string]string{
				"attempts_non_negative": "attempts >= 0",
			},
		},
	}
}

// Fields 定义 message_logs 表业务字段。
func (MessageLog) Fields() []ent.Field {
	return []ent.Field{
		field.String("scene").Comment("场景：lottery_remind/lottery_result/refund_result 等").NotEmpty(),
		field.String("target_type").Comment("目标类型").NotEmpty(),
		field.UUID("target_id", uuid.Nil).Comment("目标 ID"),
		field.UUID("user_id", uuid.Nil).Comment("关联用户 ID").Optional().Nillable(),
		field.String("phone").Comment("发送目标手机号（明文）").NotEmpty(),
		field.String("template").Comment("短信模板 CODE").Optional().Nillable(),
		field.String("dedupe_key").Comment("幂等键").Optional().Nillable(),
		field.String("status").Comment("状态：pending/sent/failed").Default("pending").Validate(validateMessageStatus),
		field.Int("attempts").Comment("已尝试次数").Default(0).NonNegative(),
		field.String("last_error").Comment("最近一次失败原因").Optional().Nillable(),
		field.Time("scheduled_at").Comment("计划发送时间").Optional().Nillable(),
		field.Time("sent_at").Comment("发送成功时间").Optional().Nillable(),
	}
}

// Indexes 定义 message_logs 表索引与唯一约束。
func (MessageLog) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("dedupe_key").Unique().StorageKey("uq_message_logs_dedupe_key"),
		index.Fields("target_type", "target_id").StorageKey("idx_message_logs_target"),
		index.Fields("status", "scheduled_at").StorageKey("idx_message_logs_status_scheduled"),
	}
}

func validateMessageStatus(v string) error {
	switch v {
	case "pending", "sent", "failed":
		return nil
	default:
		return fmt.Errorf("invalid message status: %s", v)
	}
}
