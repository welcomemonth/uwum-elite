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

// UserWechatIdentity 是微信子身份表，对应数据库文档 v6 中的 user_wechat_identities 表。
// 一个主用户可绑定多个 AppID 下的 openid。
type UserWechatIdentity struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (UserWechatIdentity) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名。
func (UserWechatIdentity) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "user_wechat_identities"},
	}
}

// Fields 定义 user_wechat_identities 表业务字段。
func (UserWechatIdentity) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("user_id", uuid.Nil).
			Comment("所属主用户 ID"),
		field.String("app_type").
			Comment("端类型：miniapp/official_account").
			Validate(validateWechatAppType),
		field.String("app_id").
			Comment("微信 AppID").
			NotEmpty(),
		field.String("openid").
			Comment("该 AppID 下的 openid").
			NotEmpty(),
		field.String("union_id").
			Comment("对账冗余 UnionID，主值以 users.union_id 为准").
			Optional().
			Nillable(),
		field.String("nickname").
			Comment("该端授权返回的昵称").
			Optional().
			Nillable(),
		field.String("avatar_url").
			Comment("该端授权返回的头像").
			Optional().
			Nillable(),
		field.String("meta").
			Comment("端特有信息（JSON）").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 user_wechat_identities 表索引与唯一约束。
func (UserWechatIdentity) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("app_id", "openid").Unique().StorageKey("uq_user_wechat_identities_app_openid"),
		index.Fields("user_id").StorageKey("idx_user_wechat_identities_user"),
		index.Fields("union_id").StorageKey("idx_user_wechat_identities_union_id"),
	}
}

func validateWechatAppType(v string) error {
	switch v {
	case "miniapp", "official_account":
		return nil
	default:
		return fmt.Errorf("invalid wechat app_type: %s", v)
	}
}
