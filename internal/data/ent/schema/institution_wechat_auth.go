package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// InstitutionWechatAuth 是机构已授权的微信收款账号（通过公众号网页授权获取 openid）。
// 用于机构端新增/编辑微信收款账户时引用，避免用户手动填写 AppID / OpenID。
type InstitutionWechatAuth struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (InstitutionWechatAuth) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名。
func (InstitutionWechatAuth) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "institution_wechat_auths"},
	}
}

// Fields 定义 institution_wechat_auths 表业务字段。
func (InstitutionWechatAuth) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("institution_id", uuid.Nil).
			Comment("所属机构 ID"),
		field.UUID("account_id", uuid.Nil).
			Comment("执行授权的机构账号 ID"),
		field.String("app_id").
			Comment("微信公众号 AppID").
			NotEmpty(),
		field.String("openid").
			Comment("收款人微信 openid").
			NotEmpty(),
		field.String("union_id").
			Comment("微信 unionid").
			Optional().
			Nillable(),
		field.String("nickname").
			Comment("微信昵称").
			Optional().
			Nillable(),
		field.String("avatar_url").
			Comment("微信头像").
			Optional().
			Nillable(),
	}
}

// Indexes 定义机构内微信授权唯一约束与查询索引。
func (InstitutionWechatAuth) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("institution_id", "app_id", "openid").
			Unique().
			StorageKey("uq_institution_wechat_auths_institution_openid"),
		index.Fields("institution_id").
			StorageKey("idx_institution_wechat_auths_institution"),
	}
}
