import {
  services,
  type Admin,
  type eventv1_EventGroup,
  type orderv1_Order,
  type playerv1_Player,
  type refundv1_RefundTicket,
  type registrationv1_Registration,
  type userv1_User,
} from '../services'
import { formatMoney } from './format'
import {
  DANCE_TYPE_LABELS,
  ORDER_STATUS_LABELS,
  REGISTRATION_STATUS_LABELS,
  labelOf,
} from './labels'

/** 汇总分页查询结果，最多拉取 max 条，避免下拉选项无限增长。 */
async function collectPages<T>(
  fetchPage: (pageToken?: string) => Promise<{ items: T[]; next?: string }>,
  max = 500,
): Promise<T[]> {
  const all: T[] = []
  let pageToken: string | undefined
  for (let i = 0; i < 20 && all.length < max; i += 1) {
    const res = await fetchPage(pageToken)
    all.push(...res.items)
    pageToken = res.next
    if (!pageToken) break
  }
  return all.slice(0, max)
}

/** 加载全部选手（用于下拉选择，显示姓名与选手编号）。 */
export function loadAllPlayers(max = 500): Promise<playerv1_Player[]> {
  return collectPages(async (pageToken) => {
    const res = await services.player.ListPlayers({
      pageSize: 100,
      pageToken,
      filter: undefined,
      orderBy: 'name',
    })
    return { items: res.players ?? [], next: res.nextPageToken }
  }, max)
}

/** 加载小程序用户（用于提交人/用户下拉选择）。 */
export function loadAllUsers(max = 300): Promise<userv1_User[]> {
  return collectPages(async (pageToken) => {
    const res = await services.user.ListUsers({
      pageSize: 100,
      pageToken,
      keyword: '',
      status: undefined,
    })
    return { items: res.users ?? [], next: res.nextPageToken }
  }, max)
}

/** 加载订单（用于客服工单/消息等关联订单下拉选择）。 */
export function loadAllOrders(max = 500): Promise<orderv1_Order[]> {
  return collectPages(async (pageToken) => {
    const res = await services.order.ListOrders({
      pageSize: 100,
      pageToken,
      filter: undefined,
      orderBy: 'created_at desc',
    })
    return { items: res.orders ?? [], next: res.nextPageToken }
  }, max)
}

/** 加载报名单（可按过滤条件，用于候补转报名、客服工单关联等）。 */
export function loadAllRegistrations(filter?: string, max = 500): Promise<registrationv1_Registration[]> {
  return collectPages(async (pageToken) => {
    const res = await services.registration.ListRegistrations({
      pageSize: 100,
      pageToken,
      filter,
      orderBy: 'created_at desc',
    })
    return { items: res.registrations ?? [], next: res.nextPageToken }
  }, max)
}

/** 加载退款工单（用于消息目标等下拉选择）。 */
export function loadAllRefundTickets(max = 300): Promise<refundv1_RefundTicket[]> {
  return collectPages(async (pageToken) => {
    const res = await services.refund.ListRefundTickets({
      pageSize: 100,
      pageToken,
      filter: undefined,
      orderBy: 'created_at desc',
    })
    return { items: res.refundTickets ?? [], next: res.nextPageToken }
  }, max)
}

/** 加载全部管理员/客服账号（用于操作日志筛选等）。 */
export function loadAllAdmins(max = 200): Promise<Admin[]> {
  return collectPages(async (pageToken) => {
    const res = await services.admin.ListAdmins({
      pageSize: 100,
      pageToken,
      filter: undefined,
      orderBy: 'created_at desc',
    })
    return { items: res.admins ?? [], next: res.nextPageToken }
  }, max)
}

/** 加载赛事全部组别（用于人工报名/候补的组别下拉选择）。 */
export async function loadEventGroups(eventId: string): Promise<eventv1_EventGroup[]> {
  const res = await services.eventGroup.ListEventGroups({ eventId })
  return res.groups ?? []
}

export function playerLabel(p: playerv1_Player): string {
  const name = p.name || '未命名选手'
  return p.playerNo ? `${name}（${p.playerNo}）` : `${name}（${p.id || '-'}）`
}

export function userLabel(u: userv1_User): string {
  const name = u.nickname || '未命名用户'
  const extra = u.phoneMasked || (u.id ? u.id.slice(0, 8) : '')
  return extra ? `${name} · ${extra}` : name
}

export function orderLabel(o: orderv1_Order): string {
  const no = o.orderNo || o.id || '-'
  return `${no} · ${formatMoney(o.amount)} · ${labelOf(ORDER_STATUS_LABELS, o.status)}`
}

export function registrationLabel(r: registrationv1_Registration, playerName?: string): string {
  const who = playerName ? `${playerName} · ` : ''
  const phone = r.contactPhone ? ` · ${r.contactPhone}` : ''
  const shortId = r.id ? ` · ${r.id.slice(0, 8)}` : ''
  return `${who}${r.level || '-'} · ${labelOf(DANCE_TYPE_LABELS, r.danceType)} · ${labelOf(REGISTRATION_STATUS_LABELS, r.status)}${phone}${shortId}`
}
