package schema

import (
	"fmt"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Admin 是后台管理员表，对应数据库文档 v6 中的 admins 表。
type Admin struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Admin) Mixin() []ent.Mixin {
	return []ent.Mixin{IDMixin{}, TimeMixin{}}
}

// Annotations 固定表名。
func (Admin) Annotations() []schema.Annotation {
	return []schema.Annotation{entsql.Annotation{Table: "admins"}}
}

// Fields 定义 admins 表业务字段。
func (Admin) Fields() []ent.Field {
	return []ent.Field{
		field.String("username").Comment("登录账号（唯一）").NotEmpty(),
		field.String("name").Comment("真实姓名").Optional().Nillable(),
		field.String("password_hash").Comment("bcrypt 密码哈希").NotEmpty(),
		field.String("role").Comment("角色：super_admin/admin/cs").Default("admin").Validate(validateAdminRole),
		field.String("status").Comment("状态：active/disabled").Default("active").Validate(validateAdminStatus),
		field.Time("last_login_at").Comment("最近登录时间").Optional().Nillable(),
	}
}

// Indexes 定义 admins 表索引与唯一约束。
func (Admin) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("username").Unique().StorageKey("uq_admins_username"),
	}
}

func validateAdminRole(v string) error {
	switch v {
	case "super_admin", "admin", "cs":
		return nil
	default:
		return fmt.Errorf("invalid admin role: %s", v)
	}
}

func validateAdminStatus(v string) error {
	switch v {
	case "active", "disabled":
		return nil
	default:
		return fmt.Errorf("invalid admin status: %s", v)
	}
}
