/** 枚举中文展示与标签色。前端只做展示转换，业务规则以后端为准。 */

export type LabelMap = Record<string, string>

export const ROLE_LABELS: LabelMap = {
  super_admin: '超级管理员',
  admin: '管理员',
  cs: '客服',
}

export const ADMIN_STATUS_LABELS: LabelMap = { active: '启用', disabled: '停用' }

export const EVENT_STATUS_LABELS: LabelMap = {
  draft: '草稿',
  unpublished: '未发布',
  registering: '报名中',
  reg_closed: '报名截止',
  ongoing: '比赛中',
  finished: '已结束',
  offline: '已下架',
}

export const EVENT_STATUS_COLORS: LabelMap = {
  draft: 'default',
  unpublished: 'warning',
  registering: 'success',
  reg_closed: 'processing',
  ongoing: 'processing',
  finished: 'default',
  offline: 'error',
}

export const EVENT_LEVEL_LABELS: LabelMap = {
  grade_a: '甲级赛',
  super: '超级赛',
  final: '年度总决赛',
}

export const DANCE_TYPE_LABELS: LabelMap = {
  classical: '古典舞',
  folk: '民族民间舞',
}

export const GROUP_LEVELS = ['U11', 'U13', 'U15']

export const ORDER_STATUS_LABELS: LabelMap = {
  pending_payment: '待支付',
  paid: '已支付',
  canceled: '已取消',
  refunding: '退款处理中',
  refunded: '已退款',
}

export const ORDER_STATUS_COLORS: LabelMap = {
  pending_payment: 'warning',
  paid: 'success',
  canceled: 'default',
  refunding: 'processing',
  refunded: 'default',
}

export const ORDER_SOURCE_LABELS: LabelMap = { miniapp: '小程序', manual: '后台人工' }

export const ORDER_ITEM_TYPE_LABELS: LabelMap = { registration_fee: '报名费', add_on: '增值服务' }

export const REGISTRATION_STATUS_LABELS: LabelMap = {
  pending_payment: '待支付',
  active: '有效',
  canceled: '已取消',
  withdrawn: '已退赛',
}

export const REGISTRATION_STATUS_COLORS: LabelMap = {
  pending_payment: 'warning',
  active: 'success',
  canceled: 'default',
  withdrawn: 'error',
}

export const REFUND_STATUS_LABELS: LabelMap = {
  pending: '待处理',
  processing: '处理中',
  approved: '已同意',
  rejected: '已驳回',
  refunded: '已退款',
  refund_failed: '退款失败',
}

export const REFUND_STATUS_COLORS: LabelMap = {
  pending: 'warning',
  processing: 'processing',
  approved: 'processing',
  rejected: 'default',
  refunded: 'success',
  refund_failed: 'error',
}

export const WAITLIST_STATUS_LABELS: LabelMap = {
  waiting: '候补中',
  notified: '已通知',
  converted: '已转报名',
  given_up: '已放弃',
  removed: '已移出',
}

export const WAITLIST_STATUS_COLORS: LabelMap = {
  waiting: 'warning',
  notified: 'processing',
  converted: 'success',
  given_up: 'default',
  removed: 'default',
}

export const MISSING_ITEM_LABELS: LabelMap = {
  photo: '证件照',
  audio: '音频',
  program_name: '节目名称',
  teacher_name: '指导老师',
  contact_phone: '联系电话',
  express_address: '邮寄地址',
  work_intro: '作品简介',
  special_req: '特殊要求',
}

export const MESSAGE_STATUS_LABELS: LabelMap = {
  pending: '待发送',
  sent: '已发送',
  failed: '发送失败',
}

export const MESSAGE_STATUS_COLORS: LabelMap = {
  pending: 'warning',
  sent: 'success',
  failed: 'error',
}

export const SEASON_STATUS_LABELS: LabelMap = {
  upcoming: '未开始',
  active: '进行中',
  archived: '已归档',
}

export const SEASON_STATUS_COLORS: LabelMap = {
  upcoming: 'default',
  active: 'success',
  archived: 'default',
}

export const AWARD_LABELS: LabelMap = {
  champion: '冠军',
  runner_up: '亚军',
  third: '季军',
  elite_dancer: '菁英舞者',
  special_gold: '特金奖',
  gold: '金奖',
  silver: '银奖',
}

export const RESULT_STATUS_LABELS: LabelMap = {
  published: '已发布',
  corrected: '已纠错',
  voided: '已作废',
}

export const PRIZE_STATUS_LABELS: LabelMap = {
  pending: '待发放',
  granted: '已发放',
  skipped: '已跳过',
}

export const PRIZE_STATUS_COLORS: LabelMap = {
  pending: 'warning',
  granted: 'success',
  skipped: 'default',
}

export const QUALIFICATION_SOURCE_LABELS: LabelMap = {
  auto_direct: '自动直通',
  manual_direct: '手动直通',
  points: '积分晋级',
  manual: '手动增补',
}

export const QUALIFICATION_STATUS_LABELS: LabelMap = {
  valid: '有效',
  canceled: '已取消',
}

export const USER_STATUS_LABELS: LabelMap = { active: '正常', blocked: '已封禁' }
export const USER_STATUS_COLORS: LabelMap = { active: 'success', blocked: 'error' }

export const PLAYER_ID_TYPE_LABELS: LabelMap = {
  id_card: '身份证',
  passport: '护照',
  hk_macau: '港澳台证件',
  other: '其他',
}

export const GENDER_LABELS: LabelMap = { male: '男', female: '女' }

export const CS_TICKET_TYPE_LABELS: LabelMap = {
  refund: '退款诉求',
  no_id_card: '无身份证号报名',
  waitlist: '候补咨询',
  other: '其他',
}

export const CS_TICKET_STATUS_LABELS: LabelMap = {
  pending: '待处理',
  processing: '处理中',
  done: '已完成',
}

export const CS_TICKET_STATUS_COLORS: LabelMap = {
  pending: 'warning',
  processing: 'processing',
  done: 'success',
}

export const INSTITUTION_STATUS_LABELS: LabelMap = {
  pending: '待审核',
  active: '正常',
  disabled: '停用',
}

export const INSTITUTION_STATUS_COLORS: LabelMap = {
  pending: 'warning',
  active: 'success',
  disabled: 'default',
}

export const INSTITUTION_ACCOUNT_STATUS_LABELS: LabelMap = {
  active: '启用',
  disabled: '停用',
}

export const CLAIM_STATUS_LABELS: LabelMap = {
  pending: '待审核',
  approved: '已通过',
  rejected: '已驳回',
  canceled: '已取消',
}

export const CLAIM_STATUS_COLORS: LabelMap = {
  pending: 'warning',
  approved: 'success',
  rejected: 'error',
  canceled: 'default',
}

export const ATTRIBUTION_STATUS_LABELS: LabelMap = { active: '生效中', revoked: '已撤销' }

export const ATTRIBUTION_SOURCE_LABELS: LabelMap = {
  self_selected: '家长自选',
  institution_referral: '机构推荐',
  claim_approved: '认领通过',
  admin: '后台指定',
}

export const COMMISSION_STATUS_LABELS: LabelMap = {
  pending: '待结算',
  settled: '已结算',
  canceled: '已取消',
  partially_reversed: '部分冲正',
  reversed: '已冲正',
}

export const COMMISSION_STATUS_COLORS: LabelMap = {
  pending: 'warning',
  settled: 'success',
  canceled: 'default',
  partially_reversed: 'processing',
  reversed: 'error',
}

export const PAYOUT_CHANNEL_LABELS: LabelMap = {
  wx_transfer: '微信转账',
  bank_transfer: '对公转账',
}

export const WITHDRAWAL_STATUS_LABELS: LabelMap = {
  pending: '待审核',
  approved: '已通过',
  paying: '打款中',
  paid: '已到账',
  failed: '打款失败',
  rejected: '已驳回',
}

export const WITHDRAWAL_STATUS_COLORS: LabelMap = {
  pending: 'warning',
  approved: 'processing',
  paying: 'processing',
  paid: 'success',
  failed: 'error',
  rejected: 'default',
}

export const LOTTERY_SOURCE_LABELS: LabelMap = {
  event: '赛事报名',
  excel: 'Excel 导入',
}

export const AUDIO_REVIEW_SOURCE_LABELS: LabelMap = {
  upload: '上传音频',
  registration: '赛事报名',
}

export const AUDIO_REVIEW_SOURCE_COLORS: LabelMap = {
  upload: 'purple',
  registration: 'blue',
}

export const PUBLIC_LINK_KIND_LABELS: LabelMap = {
  lottery: '抽签',
  audio_review: '音频核对',
  judge_score: '评委评分',
}

export const PUBLIC_LINK_KIND_COLORS: LabelMap = {
  lottery: 'purple',
  audio_review: 'blue',
  judge_score: 'green',
}

export const PUBLIC_LINK_AUTH_LABELS: LabelMap = {
  none: '免登录',
  wechat_oauth: '微信网页授权',
}

export const PUBLIC_LINK_STATUS_LABELS: LabelMap = {
  active: '启用',
  disabled: '停用',
}

export const CONTENT_KEYS: Array<{ key: string; label: string }> = [
  { key: 'points_rules_desc', label: '积分规则说明' },
  { key: 'event_faq', label: '赛事规则 / FAQ' },
  { key: 'official_account', label: '公众号配置' },
  { key: 'announcement', label: '公告' },
]

/** 生成 a-select 选项。 */
export function toOptions(map: LabelMap) {
  return Object.entries(map).map(([value, label]) => ({ value, label }))
}

/** 安全取中文标签。 */
export function labelOf(map: LabelMap, value?: string | null) {
  if (value === undefined || value === null || value === '') return '-'
  return map[value] ?? value
}

/** 标签色。 */
export function colorOf(map: LabelMap, value?: string | null) {
  return (value && map[value]) || 'default'
}
