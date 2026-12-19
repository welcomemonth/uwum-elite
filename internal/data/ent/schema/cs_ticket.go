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

// CSTicket 是客服工单表，对应数据库文档 v6 中的 cs_tickets 表。
type CSTicket struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (CSTicket) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名。
func (CSTicket) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "cs_tickets"}}
}

// Fields 定义 cs_tickets 表业务字段。
func (CSTicket) Fields() []ent.Field {
	return []ent.Field{
		field.String("type").Comment("类型：refund/no_id_card/waitlist/other").Validate(validateCSTicketType),
		field.String("user_name").Comment("用户标识姓名").Optional().Nillable(),
		field.String("phone").Comment("联系电话").NotEmpty(),
		field.String("content").Comment("诉求内容").NotEmpty(),
		field.UUID("related_order_id", uuid.Nil).Comment("关联订单 ID").Optional().Nillable(),
		field.UUID("related_registration_id", uuid.Nil).Comment("关联报名单 ID").Optional().Nillable(),
		field.String("status").Comment("状态：pending/processing/done").Default("pending").Validate(validateCSTicketStatus),
		field.String("remark").Comment("跟进备注").Optional().Nillable(),
		field.UUID("created_by_admin_id", uuid.Nil).Comment("登记管理员").Optional().Nillable(),
	}
}

// Indexes 定义 cs_tickets 表索引。
func (CSTicket) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("status").StorageKey("idx_cs_tickets_status"),
		index.Fields("related_order_id").StorageKey("idx_cs_tickets_order"),
		index.Fields("related_registration_id").StorageKey("idx_cs_tickets_registration"),
	}
}

func validateCSTicketType(v string) error {
	switch v {
	case "refund", "no_id_card", "waitlist", "other":
		return nil
	default:
		return fmt.Errorf("invalid cs ticket type: %s", v)
	}
}

func validateCSTicketStatus(v string) error {
	switch v {
	case "pending", "processing", "done":
		return nil
	default:
		return fmt.Errorf("invalid cs ticket status: %s", v)
	}
}
