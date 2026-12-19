package system

import "strings"

// settings 表中系统配置键约定。
const (
	// SettingSensitiveWords 是资料文本敏感词过滤配置，值为 JSON 字符串数组。
	SettingSensitiveWords = "sensitive_words"
	// SettingAdvanceQuota 是公开配置展示的积分晋级名额，值为 JSON 正整数。
	SettingAdvanceQuota = "advance_quota"
	// SettingCommissionBillableItemTypes 是可计佣订单明细类型配置，值为 JSON 字符串数组，默认 ["registration_fee"]。
	SettingCommissionBillableItemTypes = "commission_billable_item_types"
	// SettingCommissionSettleEventStatus 是允许佣金结算的赛事状态配置，默认 "finished"。
	SettingCommissionSettleEventStatus = "commission_settle_event_status"
	// SettingCommissionRefundWindowHours 是赛事结束（finished）后的退款窗口小时数，默认 168（7 天），0 表示立即结算。
	SettingCommissionRefundWindowHours = "commission_refund_window_hours"
	// SettingWithdrawalFee 是单笔提现手续费（分），默认 0；实际到账 actual_amount = amount - fee。
	SettingWithdrawalFee = "withdrawal_fee"
)

// SeasonScoreRulesKey 返回赛季级积分规则在 settings 中的键：season:{season_id}:score_rules。
func SeasonScoreRulesKey(seasonID string) string {
	return "season:" + strings.TrimSpace(seasonID) + ":score_rules"
}

// SeasonPrizeRulesKey 返回赛季级奖金规则在 settings 中的键：season:{season_id}:prize_rules。
func SeasonPrizeRulesKey(seasonID string) string {
	return "season:" + strings.TrimSpace(seasonID) + ":prize_rules"
}
