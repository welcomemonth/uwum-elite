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

// InstitutionWithdrawal 是机构提现申请表，对应数据库文档 3.11 节 institution_withdrawals 表。
// 状态机：pending → approved → paying → paid / failed，pending → rejected。
type InstitutionWithdrawal struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (InstitutionWithdrawal) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (InstitutionWithdrawal) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "institution_withdrawals",
			Checks: map[string]string{
				"withdrawal_amount_positive":       "amount > 0",
				"withdrawal_fee_non_negative":      "fee >= 0",
				"withdrawal_actual_non_negative":   "actual_amount >= 0",
				"withdrawal_actual_equals_amount":  "actual_amount = amount - fee",
				"withdrawal_attempts_non_negative": "attempts >= 0",
				"withdrawal_channel_valid":         "payout_channel IN ('wx_transfer', 'bank_transfer')",
				"withdrawal_status_valid":          "status IN ('pending', 'approved', 'paying', 'paid', 'failed', 'rejected')",
				"withdrawal_payout_name_required":  "payout_name IS NOT NULL AND payout_name <> ''",
				"withdrawal_wx_fields_required":    "payout_channel <> 'wx_transfer' OR (payout_openid IS NOT NULL AND payout_openid <> '')",
				"withdrawal_bank_info_required":    "payout_channel <> 'bank_transfer' OR (payout_info IS NOT NULL AND payout_info <> '')",
			},
		},
	}
}

// Fields 定义 institution_withdrawals 表业务字段。
func (InstitutionWithdrawal) Fields() []ent.Field {
	return []ent.Field{
		field.String("withdrawal_no").Comment("提现单号（唯一）").NotEmpty(),
		field.UUID("institution_id", uuid.Nil).Comment("所属机构 ID"),
		field.UUID("account_id", uuid.Nil).Comment("申请人机构账号 ID"),
		field.String("request_id").Comment("客户端幂等键（同机构内部分唯一）").Optional().Nillable(),
		field.Int64("amount").Comment("申请提现金额（分）"),
		field.Int64("fee").Comment("手续费（分）").Default(0),
		field.Int64("actual_amount").Comment("实际到账金额 = amount - fee（分）"),
		field.String("payout_channel").
			Comment("收款渠道：wx_transfer/bank_transfer").
			Validate(validateWithdrawalChannel),
		field.String("payout_openid").Comment("微信收款 openid 快照").Optional().Nillable(),
		field.String("payout_name").Comment("收款人姓名快照").NotEmpty(),
		field.String("payout_info").Comment("对公收款信息 JSON 快照").Optional().Nillable(),
		field.String("status").
			Comment("状态：pending/approved/paying/paid/failed/rejected").
			Default("pending").
			Validate(validateWithdrawalStatus),
		field.String("wx_transfer_no").Comment("商户转账单号（唯一，对微信幂等键）").NotEmpty(),
		field.String("wx_transfer_id").Comment("微信返回转账单号（唯一）").Optional().Nillable(),
		field.Int("attempts").Comment("转账尝试次数").Default(0),
		field.String("last_error").Comment("最近一次失败原因").Optional().Nillable(),
		field.UUID("approved_by_admin_id", uuid.Nil).Comment("审核管理员 ID").Optional().Nillable(),
		field.Time("approved_at").Comment("审核通过时间").Optional().Nillable(),
		field.Time("paid_at").Comment("打款成功时间").Optional().Nillable(),
		field.Time("failed_at").Comment("转账失败时间").Optional().Nillable(),
		field.String("reject_reason").Comment("驳回原因").Optional().Nillable(),
		field.String("fail_reason").Comment("转账失败原因").Optional().Nillable(),
		field.String("remark").Comment("备注").Optional().Nillable(),
	}
}

// Indexes 定义 institution_withdrawals 表索引与唯一约束。
func (InstitutionWithdrawal) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("withdrawal_no").
			Unique().
			StorageKey("uq_institution_withdrawals_withdrawal_no"),
		index.Fields("wx_transfer_no").
			Unique().
			StorageKey("uq_institution_withdrawals_wx_transfer_no"),
		index.Fields("wx_transfer_id").
			Unique().
			StorageKey("uq_institution_withdrawals_wx_transfer_id").
			Annotations(entsql.IndexWhere("wx_transfer_id IS NOT NULL")),
		index.Fields("institution_id", "request_id").
			Unique().
			StorageKey("uq_institution_withdrawals_request").
			Annotations(entsql.IndexWhere("request_id IS NOT NULL")),
		index.Fields("institution_id", "status").
			StorageKey("idx_institution_withdrawals_institution_status"),
		index.Fields("status", "created_at").
			StorageKey("idx_institution_withdrawals_status_created"),
	}
}

func validateWithdrawalChannel(v string) error {
	switch v {
	case "wx_transfer", "bank_transfer":
		return nil
	default:
		return fmt.Errorf("invalid institution withdrawal payout channel: %s", v)
	}
}

func validateWithdrawalStatus(v string) error {
	switch v {
	case "pending", "approved", "paying", "paid", "failed", "rejected":
		return nil
	default:
		return fmt.Errorf("invalid institution withdrawal status: %s", v)
	}
}
