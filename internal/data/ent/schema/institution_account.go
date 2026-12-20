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

// InstitutionAccount 是机构登录账号表，对应数据库文档 3.11 节 institution_accounts 表。
// 机构实体与登录账号分离，支持一个机构多个操作员。
type InstitutionAccount struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (InstitutionAccount) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名。
func (InstitutionAccount) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "institution_accounts"},
	}
}

// Fields 定义 institution_accounts 表业务字段。
func (InstitutionAccount) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("institution_id", uuid.Nil).
			Comment("所属机构 ID（FK 语义，必填）"),
		field.String("login_phone").
			Comment("登录手机号（唯一）").
			NotEmpty(),
		field.String("password_hash").
			Comment("bcrypt 密码哈希").
			NotEmpty(),
		field.String("display_name").
			Comment("操作员称呼").
			Optional().
			Nillable(),
		field.String("status").
			Comment("状态：active/disabled").
			Default("active").
			Validate(validateInstitutionAccountStatus),
		field.Time("last_login_at").
			Comment("最近登录时间").
			Optional().
			Nillable(),
		field.String("wechat_app_id").
			Comment("已绑定的微信公众号 AppID").
			Optional().
			Nillable(),
		field.String("wechat_openid").
			Comment("已绑定的微信公众号 openid").
			Optional().
			Nillable(),
		field.String("wechat_union_id").
			Comment("已绑定的微信公众号 unionid").
			Optional().
			Nillable(),
		field.String("wechat_nickname").
			Comment("已绑定微信昵称").
			Optional().
			Nillable(),
		field.String("wechat_avatar_url").
			Comment("已绑定微信头像").
			Optional().
			Nillable(),
		field.Time("wechat_bound_at").
			Comment("微信绑定时间").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 institution_accounts 表索引与唯一约束。
func (InstitutionAccount) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("login_phone").Unique().StorageKey("uq_institution_accounts_phone"),
		index.Fields("wechat_app_id", "wechat_openid").Unique().StorageKey("uq_institution_accounts_wechat"),
		index.Fields("institution_id").StorageKey("idx_institution_accounts_institution"),
	}
}

func validateInstitutionAccountStatus(v string) error {
	switch v {
	case "active", "disabled":
		return nil
	default:
		return fmt.Errorf("invalid institution account status: %s", v)
	}
}
