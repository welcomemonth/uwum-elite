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

// RefundTicket 是退款工单表，对应数据库文档 v6 中的 refund_tickets 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type RefundTicket struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (RefundTicket) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (RefundTicket) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "refund_tickets",
			Checks: map[string]string{
				"amount_non_negative": "amount >= 0",
			},
		},
	}
}

// Fields 定义 refund_tickets 表业务字段。
func (RefundTicket) Fields() []ent.Field {
	return []ent.Field{
		field.String("ticket_no").
			Comment("工单号").
			NotEmpty(),
		field.UUID("order_id", uuid.Nil).
			Comment("关联订单 ID"),
		field.String("reason").
			Comment("退款诉求").
			NotEmpty(),
		field.String("applicant").
			Comment("登记来源/申请人").
			Optional().
			Nillable(),
		field.Int64("amount").
			Comment("申请退款金额（分）").
			NonNegative(),
		field.String("status").
			Comment("工单状态").
			Default("pending").
			Validate(validateRefundTicketStatus),
		field.UUID("handler_id", uuid.Nil).
			Comment("处理管理员").
			Optional().
			Nillable(),
		field.String("reject_reason").
			Comment("驳回原因").
			Optional().
			Nillable(),
		field.Time("handled_at").
			Comment("处理时间").
			Optional().
			Nillable(),
		field.String("refund_id").
			Comment("微信退款单号（申请退款受理后持久化）").
			Optional().
			Nillable(),
		field.UUID("created_by_admin_id", uuid.Nil).
			Comment("登记管理员").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 refund_tickets 表索引与唯一约束。
func (RefundTicket) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("ticket_no").Unique().StorageKey("uq_refund_tickets_ticket_no"),
		// 微信退款单号唯一（为空不约束）
		index.Fields("refund_id").
			Unique().
			StorageKey("uq_refund_tickets_refund_id").
			Annotations(entsql.IndexWhere("refund_id IS NOT NULL")),
		index.Fields("order_id").StorageKey("idx_refund_tickets_order"),
		index.Fields("status").StorageKey("idx_refund_tickets_status"),
	}
}

func validateRefundTicketStatus(v string) error {
	switch v {
	case "pending", "processing", "approved", "rejected", "refunded", "refund_failed":
		return nil
	default:
		return fmt.Errorf("invalid refund ticket status: %s", v)
	}
}
