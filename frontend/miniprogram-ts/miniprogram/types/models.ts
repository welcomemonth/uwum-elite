/** 小程序端用户信息（`POST /v1/auth/wx-login` 返回的 user）。 */
export interface User {
  id: string;
  nickname: string;
  avatar_url: string | null;
  /** 绑定手机号（脱敏），未绑定为 null。 */
  phone: string | null;
  /** 兼容模板示例页的字段；新版后端不再返回。 */
  player_no?: string | null;
}

export interface LoginResult {
  token: string;
  expires_in: number;
  user: User;
  is_new: boolean;
}

export interface Session {
  token: string;
  user: User;
}

/** 小程序端展示状态（后端按时间线推导）。 */
export type EventStatus = "upcoming" | "registering" | "reg_closed" | "finished";

/** 赛事级别枚举（events.level）。 */
export type EventLevel = "grade_a" | "super" | "final";

/** 年龄组别枚举（event_groups.level）。 */
export type GroupLevel = "U11" | "U13" | "U15";

/** 舞种枚举。 */
export type DanceType = "classical" | "folk";

/** 赛事列表中的组别报名热度。 */
export interface GroupSummary {
  level: GroupLevel;
  dance_type: DanceType;
  registered: number;
  quota: number;
  remaining?: number;
}

/** 赛事列表项（GET /v1/miniapp/events）。 */
export interface EventItem {
  id: string;
  name: string;
  level: EventLevel;
  city: string | null;
  venue: string | null;
  event_date: string | null;
  cover_url: string | null;
  /** 单位：分 */
  fee: number;
  status: EventStatus;
  reg_end_at: string | null;
  group_summary: GroupSummary[];
  registered_by_me: boolean;
}

/** 赛事详情时间线。 */
export interface EventTimeline {
  reg_start_at: string | null;
  reg_end_at: string | null;
  lottery_at: string | null;
  material_check_at: string | null;
  start_at: string | null;
}

/** 赛事详情中的报名单元（赛事 × 组别 × 舞种）。 */
export interface EventGroup {
  group_id: string;
  level: GroupLevel;
  dance_type: DanceType;
  birth_year_from: number;
  birth_year_to: number;
  quota: number;
  registered: number;
  remaining: number;
  enabled: boolean;
}

/** 赛事详情（GET /v1/miniapp/events/{id}）。 */
export interface EventDetail {
  id: string;
  name: string;
  level: EventLevel;
  city: string | null;
  venue: string | null;
  event_date: string | null;
  cover_url: string | null;
  /** 单位：分 */
  fee: number;
  status: EventStatus;
  timeline: EventTimeline;
  groups: EventGroup[];
  refund_policy: string | null;
  work_duration_limit: string | null;
  process_desc: string | null;
  honor_desc: string | null;
  registered_by_me?: boolean;
}

/** 提交报名请求（POST /v1/miniapp/registrations）。 */
export interface SubmitRegistrationPayload {
  group_id: string;
  dance_type: DanceType;
  player_name: string;
  id_type?: string;
  id_card_no: string;
  institution?: string;
  /** 联系电话；未传时服务端回退用户已绑定的微信手机号。 */
  contact_phone?: string;
  idempotency_key: string;
  /** 增值服务 ID（UUID）列表，由服务端按目录单价计价。 */
  add_on_ids?: string[];
}

/** 提交报名响应。 */
export interface SubmitRegistrationResult {
  order_no: string;
  order_id: string;
  registration_id: string;
  /** 单位：分，含增值服务 */
  amount: number;
  level: GroupLevel;
  dance_type: DanceType;
  material_deadline: string | null;
  reused?: boolean;
}

/** 微信支付参数（微信协议字段为 camelCase）。 */
export interface WxPayParams {
  timeStamp: string;
  nonceStr: string;
  package: string;
  signType: string;
  paySign: string;
}

/** 支付预下单响应（POST /v1/miniapp/orders/{id}/prepay）。 */
export interface PrepayResult {
  order_id: string;
  order_no: string;
  pay_params: WxPayParams;
}

/** 订单状态查询响应（GET /v1/miniapp/orders/{id}）。 */
export interface OrderStatusResult {
  order_id: string;
  order_no: string;
  status: "pending_payment" | "paid" | "canceled" | "refunding" | "refunded";
  /** 单位：分 */
  amount: number;
  paid_at: string | null;
  registration_id: string;
}

/** 取消订单响应（POST /v1/miniapp/orders/{id}/cancel）。 */
export interface CancelOrderResult {
  order_id: string;
  order_no: string;
  status: "canceled";
  cancel_reason: "user_cancel" | "pay_failed" | "system";
  canceled_at: string;
}

/** 绑定手机号响应。 */
export interface BindPhoneResult {
  phone: string;
}

/** 「我的报名」展示状态（由后端 publicStatus / orderStatus 映射）。 */
export type RegistrationStatus =
  | "paid"
  | "pending_payment"
  | "refunding"
  | "refunded"
  | "withdrawn"
  | "canceled";

/** 资料完成度（服务端实时计算，missing 为空即资料已齐）。 */
export interface MaterialStatus {
  total: number;
  completed: number;
  missing: string[];
}

/** 「我的报名」列表项（GET /v1/miniapp/registrations/mine）。 */
export interface RegistrationListItem {
  registration_id: string;
  event_id: string;
  event_name: string;
  level_group: GroupLevel;
  dance_type: DanceType;
  player_name: string;
  player_no: string;
  order_no: string;
  /** 单位：分 */
  amount: number;
  status: RegistrationStatus;
  material_status: MaterialStatus;
  material_deadline: string | null;
  submitted_at: string | null;
}

/** 报名详情中的赛事摘要。 */
export interface RegistrationEventSummary {
  id: string;
  name: string;
  level: EventLevel | "";
  event_date: string | null;
}

/** 报名详情中的退款信息。 */
export interface RegistrationRefund {
  ticket_no: string;
  status: "processing" | "refunded";
  reason: string;
}

/** 报名资料快照（未传字段为 null）。 */
export interface Materials {
  photo_url: string | null;
  audio_url: string | null;
  audio_filename: string | null;
  program_name: string | null;
  teacher_name: string | null;
  contact_phone: string | null;
  express_address: string | null;
  work_intro: string | null;
  special_req: string | null;
  updated_at: string | null;
}

/** 报名详情（GET /v1/miniapp/registrations/{id}）。 */
export interface RegistrationDetail {
  status: RegistrationStatus;
  status_desc: string;
  material_readonly: boolean;
  material_status: MaterialStatus;
  event: RegistrationEventSummary;
  level_group: GroupLevel;
  dance_type: DanceType;
  player_name: string;
  player_no: string;
  institution: string | null;
  order_no: string;
  /** 单位：分 */
  amount: number;
  paid_at: string | null;
  refund: RegistrationRefund | null;
  materials: Materials;
}

/** 文本资料更新请求体（PUT /v1/miniapp/registrations/{id}/materials）。 */
export interface UpdateMaterialsPayload {
  program_name?: string;
  teacher_name?: string;
  contact_phone?: string;
  express_address?: string;
  work_intro?: string;
  special_req?: string;
}

/** 资料更新响应。 */
export interface UpdateMaterialsResult {
  material_status: MaterialStatus;
  materials: Materials;
}

/** 候补展示状态。 */
export type WaitlistStatus = "waiting" | "notified" | "converted" | "given_up" | "removed";

/** 「我的候补」列表项（GET /v1/miniapp/waitlists/mine）。 */
export interface WaitlistItem {
  waitlist_id: string;
  event_id: string;
  event_name: string;
  level: GroupLevel;
  dance_type: DanceType;
  position_no: number;
  status: WaitlistStatus;
  created_at: string;
}

/** 提交候补请求体（POST /v1/miniapp/waitlists）。 */
export interface SubmitWaitlistPayload {
  group_id: string;
  name: string;
  id_card_no?: string;
  institution?: string;
  phone: string;
}

/** 提交候补响应。 */
export interface SubmitWaitlistResult {
  waitlist_id: string;
  position_no: number;
  status: "waiting";
}

/** 榜单选项（年龄段/舞种）。 */
export interface RankingOption {
  value: string;
  label: string;
}

/** 榜单首页配置（GET /v1/config）。 */
export interface RankingConfig {
  season: string;
  title: string;
  subtitle: string;
  levels: RankingOption[];
  dance_styles: RankingOption[];
  advance_quota: number;
  updated_at: string | null;
}

/** 直通榜条目。 */
export interface RankingDirectEntry {
  id: string;
  name: string;
  avatar_url: string;
  total_points: number;
}

/** 积分榜条目。 */
export interface RankingEntry {
  id: string;
  rank: number;
  name: string;
  avatar_url: string;
  total_points: number;
  is_direct: boolean;
}

export interface RankingBoard {
  board_id: string;
  updated_at: string | null;
  direct: RankingDirectEntry[];
  ranking: RankingEntry[];
}

/** 机构榜条目。 */
export interface InstitutionRankEntry {
  rank: number;
  name: string;
  total_points: number;
  player_count: number;
  honor: string | null;
}

export interface InstitutionRanking {
  updated_at: string | null;
  institutions: InstitutionRankEntry[];
}

/** 选手积分详情。 */
export interface DancerEventItem {
  event_name: string;
  event_date: string | null;
  level: string;
  award: string;
  points: number;
}

export interface DancerDetail {
  id: string;
  name: string;
  avatar_url: string;
  board: { level: string; dance_type: string };
  rank: number;
  total_points: number;
  counted_events: DancerEventItem[];
  history: DancerEventItem[];
  honors: string[];
  qualification: { type: string; source: string } | null;
}

/** 公开内容配置 key。 */
export type ContentKey =
  | "points_rules_desc"
  | "event_faq"
  | "official_account"
  | "announcement";

/** 公开内容值：文案 + 可选图片与上下线时间（公告）。 */
export interface ContentValue {
  text: string;
  image_url?: string;
  online_at?: string;
  offline_at?: string;
}

export interface ContentEntry {
  key: ContentKey;
  value: ContentValue;
  updated_at: string;
}

/** 增值项目（GET /v1/miniapp/add-ons）。 */
export interface AddOnOption {
  id: string;
  name: string;
  /** 单位：分，按每位展演选手计 */
  price: number;
  summary: string;
  detail: string;
  /** 是否可购买（服务端只返回启用项，默认视为可购买） */
  enabled?: boolean;
}

/** 抽签场次（小程序暂无后端用户接口，沿用本地 mock 视图模型）。 */
export interface LotterySession {
  session_id: string;
  title: string;
  event_id: string | null;
  start_at: string | null;
  end_at: string | null;
  status: "not_started" | "ongoing" | "ended";
  entries: LotteryEntry[];
}

/** 抽签记录（抽签场次 × 选手 × 舞种）。 */
export interface LotteryEntry {
  entry_id: string;
  name: string;
  genre: DanceType;
  age_group: GroupLevel;
  program: string | null;
  institution: string | null;
  slot: { letter: string; no: number } | null;
  drawn_at: string | null;
  auto_drawn: boolean;
  drawn: boolean;
}
