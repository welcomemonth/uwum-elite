/** 机构端枚举中文展示与标签样式；业务规则以后端为准。 */

export type LabelMap = Record<string, string>;

export const INSTITUTION_STATUS_LABELS: LabelMap = {
  pending: "待审核",
  active: "正常",
  disabled: "停用"
};

export const ACCOUNT_STATUS_LABELS: LabelMap = {
  active: "启用",
  disabled: "停用"
};

export const CLAIM_STATUS_LABELS: LabelMap = {
  pending: "待审核",
  approved: "已通过",
  rejected: "已驳回",
  canceled: "已取消"
};

export const ATTRIBUTION_STATUS_LABELS: LabelMap = {
  active: "生效中",
  revoked: "已撤销"
};

export const ATTRIBUTION_SOURCE_LABELS: LabelMap = {
  self_selected: "家长自选",
  institution_referral: "机构推荐",
  claim_approved: "认领通过",
  admin: "后台指定"
};

export const COMMISSION_STATUS_LABELS: LabelMap = {
  pending: "待结算",
  settled: "已结算",
  canceled: "已取消",
  partially_reversed: "部分冲正",
  reversed: "已冲正"
};

export const PAYOUT_CHANNEL_LABELS: LabelMap = {
  wx_transfer: "微信转账",
  bank_transfer: "对公转账"
};

export const PAYOUT_STATUS_LABELS: LabelMap = {
  active: "启用",
  disabled: "停用"
};

export const WITHDRAWAL_STATUS_LABELS: LabelMap = {
  pending: "待审核",
  approved: "已通过",
  paying: "打款中",
  paid: "已到账",
  failed: "打款失败",
  rejected: "已驳回"
};

export const BALANCE_LOG_TYPE_LABELS: LabelMap = {
  commission: "佣金计提",
  settle: "佣金结算",
  commission_cancel: "佣金取消",
  commission_reverse: "佣金冲正",
  withdraw_freeze: "提现冻结",
  withdraw_success: "提现到账",
  withdraw_unfreeze: "提现解冻",
  adjust: "人工调账"
};

export const REF_TYPE_LABELS: LabelMap = {
  commission: "佣金",
  withdrawal: "提现",
  admin: "后台调账"
};

export const ID_TYPE_LABELS: LabelMap = {
  id_card: "身份证",
  passport: "护照",
  hk_macau: "港澳台证件",
  other: "其他"
};

export function labelOf(map: LabelMap, value?: string | null): string {
  if (value === undefined || value === null || value === "") return "-";
  return map[value] ?? value;
}

export function toOptions(map: LabelMap): Array<{ value: string; label: string }> {
  return Object.entries(map).map(([value, label]) => ({ value, label }));
}

const SUCCESS_VALUES = new Set([
  "active",
  "approved",
  "settled",
  "paid",
  "verified"
]);
const PURPLE_VALUES = new Set(["paying", "partially_reversed"]);
const DARK_VALUES = new Set(["rejected", "failed", "reversed"]);
const MUTED_VALUES = new Set(["canceled", "disabled", "revoked"]);

/** 根据状态值返回设计语言标签变体类名。 */
export function statusTagClass(value?: string | null): string {
  if (!value) return "uw-tag--muted";
  if (SUCCESS_VALUES.has(value)) return "uw-tag--success";
  if (PURPLE_VALUES.has(value)) return "uw-tag--purple";
  if (DARK_VALUES.has(value)) return "uw-tag--dark";
  if (MUTED_VALUES.has(value)) return "uw-tag--muted";
  if (value === "pending") return "uw-tag--yellow";
  return "";
}
