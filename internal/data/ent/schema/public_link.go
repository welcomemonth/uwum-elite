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

// PublicLink 是公共访问链接表，对应数据库文档 v6 中的 public_links 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type PublicLink struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (PublicLink) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名。
func (PublicLink) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "public_links"},
	}
}

// Fields 定义 public_links 表业务字段。
func (PublicLink) Fields() []ent.Field {
	return []ent.Field{
		field.String("token").
			Comment("随机访问 token（16 位以上字母数字）").
			NotEmpty(),
		field.String("kind").
			Comment("链接类型").
			Validate(validatePublicLinkKind),
		field.String("title").
			Comment("后台展示名").
			Optional().
			Nillable(),
		field.String("auth_policy").
			Comment("授权策略").
			Validate(validatePublicLinkAuthPolicy),
		field.String("status").
			Comment("状态").
			Default("active").
			Validate(validatePublicLinkStatus),
		field.Time("start_at").
			Comment("访问开始时间").
			Optional().
			Nillable(),
		field.Time("end_at").
			Comment("访问结束时间").
			Optional().
			Nillable(),
		field.String("share_desc").
			Comment("微信分享描述").
			Optional().
			Nillable(),
		field.String("share_image").
			Comment("微信分享缩略图").
			Optional().
			Nillable(),
		field.String("config").
			Comment("kind 专属公共配置（JSON）").
			Optional().
			Nillable(),
		field.UUID("created_by_admin_id", uuid.Nil).
			Comment("创建管理员").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 public_links 表索引与唯一约束。
func (PublicLink) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("token").Unique().StorageKey("uq_public_links_token"),
		index.Fields("kind", "status").StorageKey("idx_public_links_kind_status"),
	}
}

func validatePublicLinkKind(v string) error {
	switch v {
	case "lottery", "audio_review", "judge_score":
		return nil
	default:
		return fmt.Errorf("invalid public link kind: %s", v)
	}
}

func validatePublicLinkAuthPolicy(v string) error {
	switch v {
	case "none", "wechat_oauth":
		return nil
	default:
		return fmt.Errorf("invalid public link auth_policy: %s", v)
	}
}

func validatePublicLinkStatus(v string) error {
	switch v {
	case "active", "disabled":
		return nil
	default:
		return fmt.Errorf("invalid public link status: %s", v)
	}
}
