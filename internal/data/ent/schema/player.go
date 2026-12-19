package schema

import (
	"fmt"

	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// Player 是选手档案表，对应数据库文档 v6 中的 players 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type Player struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Player) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Fields 定义 players 表业务字段。
func (Player) Fields() []ent.Field {
	return []ent.Field{
		// 8 位字母数字随机编号，系统内对外主标识
		field.String("player_no").
			Comment("选手编号（8 位字母数字）").
			NotEmpty(),

		// 姓名
		field.String("name").
			Comment("姓名").
			NotEmpty(),

		// 证件号 HMAC-SHA256，判重/匹配唯一依据，不存明文
		field.String("id_card_hash").
			Comment("证件号 HMAC-SHA256").
			Optional().
			Nillable(),

		// 证件类型：id_card / passport / hk_macau / other
		field.String("id_type").
			Comment("证件类型：id_card/passport/hk_macau/other").
			Default("id_card").
			Validate(validatePlayerIDType),

		// 性别：male / female，可空
		field.String("gender").
			Comment("性别：male/female").
			Optional().
			Nillable().
			Validate(validatePlayerGender),

		// 出生日期，组别判定依据
		field.Time("birth_date").
			Comment("出生日期").
			Optional().
			Nillable(),

		// 国籍/地区
		field.String("nationality").
			Comment("国籍/地区").
			Optional().
			Nillable(),

		// 最近一次证件照压缩副本路径
		field.String("avatar_path").
			Comment("证件照副本路径").
			Optional().
			Nillable(),

		// 重复档案合并指向
		field.UUID("merged_into", uuid.Nil).
			Comment("合并目标档案 ID").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 players 表索引与唯一约束。
func (Player) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("player_no").Unique().StorageKey("uq_players_player_no"),
		index.Fields("id_card_hash").Unique().StorageKey("uq_players_id_card_hash"),
		index.Fields("merged_into").StorageKey("idx_players_merged_into"),
	}
}

// validatePlayerIDType 校验证件类型枚举。
func validatePlayerIDType(v string) error {
	switch v {
	case "id_card", "passport", "hk_macau", "other":
		return nil
	default:
		return fmt.Errorf("invalid player id_type: %s", v)
	}
}

// validatePlayerGender 校验性别枚举。
func validatePlayerGender(v string) error {
	switch v {
	case "male", "female":
		return nil
	default:
		return fmt.Errorf("invalid player gender: %s", v)
	}
}
