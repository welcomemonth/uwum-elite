package schema

import (
	"fmt"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// Waitlist 是候补队列表，对应数据库文档 v6 中的 waitlists 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type Waitlist struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Waitlist) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Fields 定义 waitlists 表业务字段。
func (Waitlist) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("event_id", uuid.Nil).Comment("赛事 ID"),
		field.UUID("group_id", uuid.Nil).Comment("报名单元 ID"),
		// 提交候补的微信用户（可空 = 人工登记）
		field.UUID("user_id", uuid.Nil).
			Comment("提交候补用户 ID").
			Optional().
			Nillable(),
		// 填了证件号的候补统一匹配/建档到 players
		field.UUID("player_id", uuid.Nil).
			Comment("选手 ID").
			Optional().
			Nillable(),

		field.String("dance_type").
			Comment("舞种快照：classical/folk").
			Validate(validateDanceType),
		field.String("name").
			Comment("姓名快照").
			NotEmpty(),
		field.String("institution").
			Comment("机构").
			Optional().
			Nillable(),
		field.String("phone").
			Comment("通知电话").
			NotEmpty(),

		// 状态：waiting / notified / converted / given_up / removed
		field.String("status").
			Comment("候补状态").
			Default("waiting").
			Validate(validateWaitlistStatus),
		field.Int("position_no").
			Comment("队列序号").
			Positive(),

		field.UUID("converted_registration_id", uuid.Nil).
			Comment("转为正式报名的报名单 ID").
			Optional().
			Nillable(),
		field.String("request_id").
			Comment("客户端幂等键（同用户内唯一）").
			Optional().
			Nillable(),
		field.Time("notified_at").
			Comment("通知时间").
			Optional().
			Nillable(),
		field.Time("handled_at").
			Comment("处理时间").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 waitlists 表索引与部分唯一约束。
func (Waitlist) Indexes() []ent.Index {
	return []ent.Index{
		// 同一赛事同一报名单元同一选手仅一条等待中候补（player_id 为空不约束）
		index.Fields("event_id", "group_id", "player_id").
			Unique().
			StorageKey("uq_waitlists_waiting").
			Annotations(entsql.IndexWhere("status = 'waiting' AND player_id IS NOT NULL")),
		index.Fields("user_id", "request_id").
			Unique().
			StorageKey("uq_waitlists_user_request").
			Annotations(entsql.IndexWhere("request_id IS NOT NULL")),
		index.Fields("event_id", "group_id", "status", "position_no").
			StorageKey("idx_waitlists_queue"),
		index.Fields("user_id").StorageKey("idx_waitlists_user"),
	}
}

// validateWaitlistStatus 校验候补状态枚举。
func validateWaitlistStatus(v string) error {
	switch v {
	case "waiting", "notified", "converted", "given_up", "removed":
		return nil
	default:
		return fmt.Errorf("invalid waitlist status: %s", v)
	}
}
