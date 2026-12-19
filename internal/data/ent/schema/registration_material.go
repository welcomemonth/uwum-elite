package schema

import (
	"fmt"
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// RegistrationMaterial 是报名资料文件表，对应数据库文档 v6 中的 registration_materials 表。
// 上传/替换保留历史记录：旧行置 deleted，赛后清理置 cleaned。
type RegistrationMaterial struct {
	ent.Schema
}

// Mixin 仅复用标准 UUID 主键；表内使用业务上传时间而非 created_at/updated_at。
func (RegistrationMaterial) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
	}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (RegistrationMaterial) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "registration_materials",
			Checks: map[string]string{
				"size_bytes_non_negative": "size_bytes >= 0",
			},
		},
	}
}

// Fields 定义 registration_materials 表业务字段。
func (RegistrationMaterial) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("registration_id", uuid.Nil).
			Comment("报名单 ID"),
		field.String("kind").
			Comment("资料类型：photo/audio").
			Validate(validateMaterialKind),
		field.String("path").
			Comment("相对存储路径").
			NotEmpty(),
		field.String("original_name").
			Comment("上传时原始文件名").
			NotEmpty(),
		field.Int64("size_bytes").
			Comment("文件大小（字节）").
			NonNegative(),
		field.String("mime_type").
			Comment("文件 MIME 类型").
			NotEmpty(),
		field.UUID("uploaded_by_user_id", uuid.Nil).
			Comment("上传用户 ID").
			Optional().
			Nillable(),
		field.UUID("uploaded_by_admin_id", uuid.Nil).
			Comment("人工补录管理员 ID").
			Optional().
			Nillable(),
		field.String("status").
			Comment("状态：active/deleted/cleaned").
			Default("active").
			Validate(validateMaterialStatus),
		field.Time("uploaded_at").
			Comment("上传时间").
			Default(time.Now),
		field.Time("deleted_at").
			Comment("替换/删除时间").
			Optional().
			Nillable(),
		field.Time("cleaned_at").
			Comment("清理时间").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 registration_materials 表索引与部分唯一约束。
func (RegistrationMaterial) Indexes() []ent.Index {
	return []ent.Index{
		// 同一报名同一资料类型仅一份有效文件
		index.Fields("registration_id", "kind").
			Unique().
			StorageKey("uq_registration_materials_active").
			Annotations(entsql.IndexWhere("status = 'active'")),
		index.Fields("registration_id", "status").
			StorageKey("idx_registration_materials_registration"),
	}
}

func validateMaterialKind(v string) error {
	switch v {
	case "photo", "audio":
		return nil
	default:
		return fmt.Errorf("invalid material kind: %s", v)
	}
}

func validateMaterialStatus(v string) error {
	switch v {
	case "active", "deleted", "cleaned":
		return nil
	default:
		return fmt.Errorf("invalid material status: %s", v)
	}
}
