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

// InstitutionPayoutAccount 是机构收款账户表，对应数据库文档 3.11 节 institution_payout_accounts 表。
// 支持微信商家转账（wx_transfer）与对公转账（bank_transfer）两类渠道；
// 同一机构最多仅有一条 active 默认收款账户。
type InstitutionPayoutAccount struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (InstitutionPayoutAccount) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (InstitutionPayoutAccount) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "institution_payout_accounts",
			Checks: map[string]string{
				"payout_account_channel_valid": "channel IN ('wx_transfer', 'bank_transfer')",
				"payout_account_wx_fields_required": "channel <> 'wx_transfer' OR (" +
					"wx_app_id IS NOT NULL AND wx_app_id <> '' AND " +
					"wx_openid IS NOT NULL AND wx_openid <> '' AND " +
					"payee_name IS NOT NULL AND payee_name <> '')",
				"payout_account_bank_fields_required": "channel <> 'bank_transfer' OR (" +
					"bank_name IS NOT NULL AND bank_name <> '' AND " +
					"bank_account IS NOT NULL AND bank_account <> '' AND " +
					"bank_holder IS NOT NULL AND bank_holder <> '')",
				"payout_account_status_valid": "status IN ('active', 'disabled')",
			},
		},
	}
}

// Fields 定义 institution_payout_accounts 表业务字段。
func (InstitutionPayoutAccount) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("institution_id", uuid.Nil).Comment("所属机构 ID（FK 语义，必填）"),
		field.String("channel").
			Comment("收款渠道：wx_transfer/bank_transfer").
			NotEmpty().
			Validate(validatePayoutChannel),
		field.String("wx_app_id").
			Comment("微信转账所用 AppID（wx_transfer 必填）").
			Optional().
			Nillable(),
		field.String("wx_openid").
			Comment("收款人 openid（wx_transfer 必填，须为同一 AppID 下）").
			Optional().
			Nillable(),
		field.String("payee_name").
			Comment("收款人实名姓名").
			NotEmpty(),
		field.String("bank_name").
			Comment("开户行（bank_transfer 必填）").
			Optional().
			Nillable(),
		field.String("bank_account").
			Comment("对公账号（bank_transfer 必填）").
			Optional().
			Nillable(),
		field.String("bank_holder").
			Comment("对公户名（bank_transfer 必填）").
			Optional().
			Nillable(),
		field.Bool("verified").
			Comment("后台是否已核验").
			Default(false),
		field.Bool("is_default").
			Comment("是否默认收款账户").
			Default(false),
		field.String("status").
			Comment("状态：active/disabled").
			Default("active").
			Validate(validatePayoutStatus),
	}
}

// Indexes 定义 institution_payout_accounts 表索引与部分唯一约束。
func (InstitutionPayoutAccount) Indexes() []ent.Index {
	return []ent.Index{
		// 同一机构仅允许一条 active 默认收款账户；停用或非默认记录不参与唯一约束。
		index.Fields("institution_id").
			Unique().
			StorageKey("uq_payout_account_default").
			Annotations(entsql.IndexWhere("is_default = 1 AND status = 'active'")),
		index.Fields("institution_id").
			StorageKey("idx_institution_payout_accounts_institution"),
	}
}

func validatePayoutChannel(v string) error {
	switch v {
	case "wx_transfer", "bank_transfer":
		return nil
	default:
		return fmt.Errorf("invalid payout channel: %s", v)
	}
}

func validatePayoutStatus(v string) error {
	switch v {
	case "active", "disabled":
		return nil
	default:
		return fmt.Errorf("invalid payout account status: %s", v)
	}
}
