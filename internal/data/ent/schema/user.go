package schema

import (
	"fmt"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// User 是主用户表，对应数据库文档 v6 中的 users 表。
// 以微信 UnionID 为主身份跨 AppID 唯一；unionid 为空时仅由子身份定位。
type User struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (User) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名。
func (User) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "users"},
	}
}

// Fields 定义 users 表业务字段。
func (User) Fields() []ent.Field {
	return []ent.Field{
		field.String("union_id").
			Comment("微信开放平台 UnionID（主身份）").
			Optional().
			Nillable(),
		field.String("nickname").
			Comment("跨端共享最新昵称").
			Default(""),
		field.String("avatar_url").
			Comment("跨端共享最新头像").
			Default(""),
		field.String("phone").
			Comment("绑定手机号（明文）").
			Optional().
			Nillable(),
		field.String("status").
			Comment("状态：active/blocked").
			Default("active").
			Validate(validateUserStatus),
		field.Time("last_login_at").
			Comment("最近登录时间").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 users 表索引与唯一约束。
func (User) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("union_id").Unique().StorageKey("uq_users_union_id"),
		index.Fields("phone").StorageKey("idx_users_phone"),
	}
}

func validateUserStatus(v string) error {
	switch v {
	case "active", "blocked":
		return nil
	default:
		return fmt.Errorf("invalid user status: %s", v)
	}
}
