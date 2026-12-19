package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
	"github.com/google/uuid"
)

// 赛事默认状态：草稿
const eventStatusDraft = "draft"

// Event 是赛事表的 Ent schema，对应数据库文档 v6 中的 events 表。
// 主键与审计时间复用 IDMixin、TimeMixin。
type Event struct {
	ent.Schema
}

// Mixin 复用标准 UUID 主键与时间戳字段。
func (Event) Mixin() []ent.Mixin {
	return []ent.Mixin{
		IDMixin{},
		TimeMixin{},
	}
}

// Fields 定义 events 表业务字段。
func (Event) Fields() []ent.Field {
	return []ent.Field{
		// 所属赛季 ID（seasons.id）
		field.UUID("season_id", uuid.Nil).
			Comment("所属赛季 ID"),

		// 赛事名称
		field.String("name").
			Comment("赛事名称").
			Default(""),

		// 赛事级别：grade_a / super / final
		field.String("level").
			Comment("赛事级别：grade_a/super/final").
			Default(""),

		// 举办城市与比赛地点
		field.String("city").
			Comment("举办城市").
			Default(""),
		field.String("venue").
			Comment("比赛地点").
			Default(""),

		// 比赛日期，可空
		field.Time("event_date").
			Comment("比赛日期").
			Optional().
			Nillable(),

		// 报名费，单位分，非负
		field.Int64("fee").
			Comment("报名费（分）").
			Default(0).
			NonNegative(),

		field.String("cover_path").
			Comment("封面图路径").
			Default(""),

		// 时间线 5 节点，可空；先后顺序在 biz 层校验
		field.Time("reg_start_at").
			Comment("报名开始时间").
			Optional().
			Nillable(),
		field.Time("reg_end_at").
			Comment("报名截止时间").
			Optional().
			Nillable(),
		field.Time("lottery_at").
			Comment("抽签时间").
			Optional().
			Nillable(),
		field.Time("material_check_at").
			Comment("资料/音频核对截止时间").
			Optional().
			Nillable(),
		field.Time("start_at").
			Comment("开始比赛时间").
			Optional().
			Nillable(),

		// 赛事状态：draft/unpublished/registering/reg_closed/ongoing/finished/offline
		field.String("status").
			Comment("赛事状态").
			Default(eventStatusDraft),

		// 积分规则 / 奖金规则 JSON
		field.String("score_rules").
			Comment("赛事积分规则（JSON）").
			Default(""),
		field.String("prize_rules").
			Comment("赛事奖金规则（JSON）").
			Default(""),

		// 退费与展示文案
		field.String("refund_policy").
			Comment("退费政策").
			Default(""),
		field.String("work_duration_limit").
			Comment("作品时长要求").
			Default(""),
		field.String("process_desc").
			Comment("比赛流程说明").
			Default(""),
		field.String("honor_desc").
			Comment("荣誉与奖金说明").
			Default(""),

		// 不自动核算奖金开关
		field.Bool("exclude_from_prize").
			Comment("不自动核算奖金").
			Default(false),

		// 赛后媒体清理时间
		field.Time("materials_cleaned_at").
			Comment("媒体清理时间").
			Optional().
			Nillable(),
	}
}

// Indexes 定义 events 表索引。
func (Event) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("season_id").StorageKey("idx_events_season"),
		index.Fields("status").StorageKey("idx_events_status"),
	}
}
