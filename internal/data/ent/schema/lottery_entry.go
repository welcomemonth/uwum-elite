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

// LotteryEntry 是抽签条目表，对应数据库文档 v6 中的 lottery_entries 表。
type LotteryEntry struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (LotteryEntry) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Annotations 固定表名并声明数据库级 CHECK 约束。
func (LotteryEntry) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{
			Table: "lottery_entries",
			Checks: map[string]string{
				"slot_no_positive": "slot_no IS NULL OR slot_no > 0",
			},
		},
	}
}

// Fields 定义 lottery_entries 表业务字段。
func (LotteryEntry) Fields() []ent.Field {
	return []ent.Field{
		field.UUID("session_id", uuid.Nil).Comment("所属抽签会话 ID"),
		field.UUID("player_id", uuid.Nil).Comment("统一选手 ID"),
		field.UUID("registration_id", uuid.Nil).Comment("赛事报名来源 ID").Optional().Nillable(),
		field.String("genre").Comment("舞种：classical/folk").Validate(validateDanceType),
		field.String("age_group").Comment("年龄组：U11/U13/U15").Validate(validateGroupLevel),
		field.String("name_snapshot").Comment("展示姓名快照").NotEmpty(),
		field.String("institution_snapshot").Comment("机构快照").Optional().Nillable(),
		field.String("program_snapshot").Comment("剧目快照").Optional().Nillable(),
		field.String("contact_phone").Comment("通知电话快照").Optional().Nillable(),
		field.String("group_letter").Comment("已分配字母组").Optional().Nillable(),
		field.Int("slot_no").Comment("已分配槽位").Optional().Nillable().Validate(validateSlotNo),
		field.Time("drawn_at").Comment("抽签时间").Optional().Nillable(),
		field.Bool("auto_drawn").Comment("系统自动分配").Default(false),
		field.UUID("drawn_by_user_id", uuid.Nil).Comment("手动抽签用户").Optional().Nillable(),
		field.UUID("drawn_by_identity_id", uuid.Nil).Comment("手动抽签公众号身份").Optional().Nillable(),
	}
}

// Indexes 定义 lottery_entries 表索引与唯一约束。
func (LotteryEntry) Indexes() []ent.Index {
	return []ent.Index{
		// 同一场次同一选手同一舞种仅一条
		index.Fields("session_id", "player_id", "genre").
			Unique().
			StorageKey("uq_lottery_entries_session_player_genre"),
		// 槽位唯一（未抽签时不约束）
		index.Fields("session_id", "genre", "age_group", "group_letter", "slot_no").
			Unique().
			StorageKey("uq_lottery_entries_slot").
			Annotations(entsql.IndexWhere("slot_no IS NOT NULL")),
		// 报名来源条目唯一（无报名来源时不约束）
		index.Fields("session_id", "registration_id").
			Unique().
			StorageKey("uq_lottery_entries_registration").
			Annotations(entsql.IndexWhere("registration_id IS NOT NULL")),
		index.Fields("session_id").StorageKey("idx_lottery_entries_session"),
		index.Fields("player_id").StorageKey("idx_lottery_entries_player"),
		index.Fields("drawn_by_user_id").StorageKey("idx_lottery_entries_drawn_by"),
	}
}

func validateSlotNo(v int) error {
	if v <= 0 {
		return fmt.Errorf("slot_no must be positive: %d", v)
	}
	return nil
}
