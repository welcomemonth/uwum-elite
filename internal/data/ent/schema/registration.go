package schema

import (
	"fmt"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// inFlightCondition 是「进行中报名」的 SQL 条件，用于部分唯一索引。
const inFlightCondition = "status IN ('pending_payment', 'active')"

// Registration 是报名单表，对应数据库文档 v6 中的 registrations 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type Registration struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Registration) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Fields 定义 registrations 表业务字段。
func (Registration) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("event_id", uuid.Nil).
			Comment("赛事 ID"),
		field.UUID("group_id", uuid.Nil).
			Comment("报名单元 ID"),
		field.UUID("player_id", uuid.Nil).
			Comment("选手 ID"),
		// 提交人；人工报名为空
		field.UUID("user_id", uuid.Nil).
			Comment("提交用户 ID").
			Optional().
			Nillable(),

		// 冗余快照自 event_groups，供唯一约束使用
		field.String("level").
			Comment("组别快照：U11/U13/U15").
			Validate(validateGroupLevel),
		field.String("dance_type").
			Comment("舞种快照：classical/folk").
			Validate(validateDanceType),

		field.String("contact_phone").
			Comment("本场联系电话").
			Optional().
			Nillable(),

		// 状态：pending_payment / active / canceled / withdrawn
		field.String("status").
			Comment("报名状态").
			Default("pending_payment").
			Validate(validateRegistrationStatus),

		// 来源：miniapp / manual
		field.String("source").
			Comment("报名来源").
			Default("miniapp").
			Validate(validateRegistrationSource),

		field.UUID("created_by_admin_id", uuid.Nil).
			Comment("人工报名操作人").
			Optional().
			Nillable(),

		field.Time("submitted_at").
			Comment("提交时间").
			Default(time.Now),
		field.Time("confirmed_at").
			Comment("确认时间").
			Optional().
			Nillable(),
		field.Time("canceled_at").
			Comment("取消时间").
			Optional().
			Nillable(),
		field.Time("withdrawn_at").
			Comment("退赛时间").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 registrations 表索引与部分唯一约束。
func (Registration) Indexes() []ent.Index {
	return []ent.Index{
		// 同一赛事同一选手同一组别级别仅一条进行中报名
		index.Fields("event_id", "player_id", "level").
			Unique().
			StorageKey("uq_registrations_level_in_flight").
			Annotations(entsql.IndexWhere(inFlightCondition)),
		// 同一报名单元不可重复
		index.Fields("event_id", "player_id", "group_id").
			Unique().
			StorageKey("uq_registrations_group_in_flight").
			Annotations(entsql.IndexWhere(inFlightCondition)),
		index.Fields("event_id", "status").StorageKey("idx_registrations_event_status"),
		index.Fields("group_id", "status").StorageKey("idx_registrations_group_status"),
		index.Fields("user_id").StorageKey("idx_registrations_user"),
		index.Fields("player_id").StorageKey("idx_registrations_player"),
	}
}

// validateRegistrationStatus 校验报名状态枚举。
func validateRegistrationStatus(v string) error {
	switch v {
	case "pending_payment", "active", "canceled", "withdrawn":
		return nil
	default:
		return fmt.Errorf("invalid registration status: %s", v)
	}
}

// validateRegistrationSource 校验报名来源枚举。
func validateRegistrationSource(v string) error {
	switch v {
	case "miniapp", "manual":
		return nil
	default:
		return fmt.Errorf("invalid registration source: %s", v)
	}
}
