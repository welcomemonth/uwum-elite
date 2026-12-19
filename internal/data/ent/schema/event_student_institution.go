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

// EventStudentInstitution 是赛事×选手的机构归属表，对应数据库文档 3.11 节。
// 该表是某次赛事机构归属的唯一事实来源；换机构保留旧记录仅将状态置为 revoked。
type EventStudentInstitution struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (EventStudentInstitution) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (EventStudentInstitution) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "event_student_institutions",
			Checks: map[string]string{
				"attribution_source_valid": "source IN ('self_selected', 'institution_referral', 'claim_approved', 'admin')",
				"attribution_status_valid": "status IN ('active', 'revoked')",
			},
		},
	}
}

// Fields 定义 event_student_institutions 表业务字段。
func (EventStudentInstitution) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("event_id", uuid.Nil).Comment("赛事 ID"),
		field.UUID("player_id", uuid.Nil).Comment("选手 ID"),
		field.UUID("institution_id", uuid.Nil).Comment("机构 ID"),
		field.String("source").
			Comment("来源：self_selected/institution_referral/claim_approved/admin").
			Validate(validateAttributionSource),
		field.UUID("claim_id", uuid.Nil).
			Comment("审批来源申请单 ID（source=claim_approved 时）").
			Optional().
			Nillable(),
		field.String("status").
			Comment("状态：active/revoked").
			Default("active").
			Validate(validateAttributionStatus),
		field.UUID("created_by_user_id", uuid.Nil).
			Comment("家长自助选择时的用户 ID").
			Optional().
			Nillable(),
		field.UUID("created_by_admin_id", uuid.Nil).
			Comment("后台指定时的管理员 ID").
			Optional().
			Nillable(),
		field.Time("revoked_at").
			Comment("撤销时间").
			Optional().
			Nillable(),
		field.String("revoke_reason").
			Comment("撤销原因").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 event_student_institutions 表索引与部分唯一约束。
func (EventStudentInstitution) Indexes() []ent.Index {
	return []ent.Index{
		// 同一选手在同一赛事只能代表一家机构；仅 active 记录参与唯一约束。
		index.Fields("event_id", "player_id").
			Unique().
			StorageKey("uq_event_student_institution_active").
			Annotations(entsql.IndexWhere("status = 'active'")),
		index.Fields("institution_id", "event_id").
			StorageKey("idx_event_student_institutions_institution_event"),
		index.Fields("player_id").
			StorageKey("idx_event_student_institutions_player"),
	}
}

// validateAttributionSource 校验归属来源枚举。
func validateAttributionSource(v string) error {
	switch v {
	case "self_selected", "institution_referral", "claim_approved", "admin":
		return nil
	default:
		return fmt.Errorf("invalid attribution source: %s", v)
	}
}

// validateAttributionStatus 校验归属状态枚举。
func validateAttributionStatus(v string) error {
	switch v {
	case "active", "revoked":
		return nil
	default:
		return fmt.Errorf("invalid attribution status: %s", v)
	}
}
