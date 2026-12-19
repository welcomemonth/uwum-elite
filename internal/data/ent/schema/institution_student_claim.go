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

// InstitutionStudentClaim 是机构申请学生（后台审核）表，对应数据库文档 3.11 节
// institution_student_claims 表。同机构同赛事同选手仅允许一条 pending 申请。
type InstitutionStudentClaim struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (InstitutionStudentClaim) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (InstitutionStudentClaim) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "institution_student_claims",
			Checks: map[string]string{
				"claim_status_valid": "status IN ('pending', 'approved', 'rejected', 'canceled')",
			},
		},
	}
}

// Fields 定义 institution_student_claims 表业务字段。
func (InstitutionStudentClaim) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("institution_id", uuid.Nil).Comment("申请机构 ID"),
		field.UUID("event_id", uuid.Nil).Comment("申请代表机构参加的赛事 ID"),
		field.UUID("player_id", uuid.Nil).Comment("按证件号哈希匹配到的选手档案 ID"),
		field.String("name_snapshot").Comment("提交时的选手姓名快照").NotEmpty(),
		field.String("status").
			Comment("状态：pending/approved/rejected/canceled").
			Default("pending").
			Validate(validateInstitutionStudentClaimStatus),
		field.UUID("applied_by_account_id", uuid.Nil).Comment("提交申请的机构操作员账号 ID"),
		field.UUID("reviewed_by_admin_id", uuid.Nil).
			Comment("审核管理员 ID").
			Optional().
			Nillable(),
		field.Time("reviewed_at").
			Comment("审核时间").
			Optional().
			Nillable(),
		field.String("reject_reason").
			Comment("驳回原因").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 institution_student_claims 表索引与部分唯一约束。
func (InstitutionStudentClaim) Indexes() []ent.Index {
	return []ent.Index{
		// 同机构同赛事同选手仅允许一条 pending 申请；非 pending 记录保留历史。
		index.Fields("institution_id", "event_id", "player_id").
			Unique().
			StorageKey("uq_claims_pending").
			Annotations(entsql.IndexWhere("status = 'pending'")),
		index.Fields("event_id", "status").
			StorageKey("idx_institution_student_claims_event_status"),
		index.Fields("institution_id", "status").
			StorageKey("idx_institution_student_claims_institution_status"),
		index.Fields("player_id").
			StorageKey("idx_institution_student_claims_player"),
	}
}

func validateInstitutionStudentClaimStatus(v string) error {
	switch v {
	case "pending", "approved", "rejected", "canceled":
		return nil
	default:
		return fmt.Errorf("invalid institution student claim status: %s", v)
	}
}
