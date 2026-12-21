import { services } from "../services/index";
import type {
  DanceType,
  EventDetail,
  EventItem,
  EventLevel,
  EventStatus,
  GroupLevel,
} from "../types/models";
import type { PagedList } from "../types/api";
import { nullableString, toNumber } from "../utils/format";
import { absoluteUrl } from "../utils/url";

function mapEventItem(item: {
  id?: string;
  name?: string;
  level?: string;
  city?: string;
  venue?: string;
  eventDate?: string;
  coverUrl?: string;
  fee?: string | number;
  status?: string;
  regEndAt?: string;
  groupSummary?: Array<{
    level?: string;
    danceType?: string;
    registered?: number;
    quota?: number;
    remaining?: number;
  }>;
  registeredByMe?: boolean;
}): EventItem {
  return {
    id: item.id ?? "",
    name: item.name ?? "",
    level: (item.level ?? "grade_a") as EventLevel,
    city: nullableString(item.city),
    venue: nullableString(item.venue),
    event_date: nullableString(item.eventDate),
    cover_url: item.coverUrl ? absoluteUrl(item.coverUrl) : null,
    fee: toNumber(item.fee),
    status: (item.status ?? "upcoming") as EventStatus,
    reg_end_at: nullableString(item.regEndAt),
    group_summary: (item.groupSummary ?? []).map((group) => ({
      level: (group.level ?? "U11") as GroupLevel,
      dance_type: (group.danceType ?? "classical") as DanceType,
      registered: group.registered ?? 0,
      quota: group.quota ?? 0,
      remaining: group.remaining ?? 0,
    })),
    registered_by_me: !!item.registeredByMe,
  };
}

/** 小程序赛事列表（GET /v1/miniapp/events）。 */
export async function listEvents(params: {
  status?: EventStatus;
  page: number;
  page_size: number;
}): Promise<PagedList<EventItem>> {
  const res = await services.miniapp.ListEvents({
    status: params.status ?? "",
    page: params.page,
    pageSize: params.page_size,
  });
  return {
    list: (res.list ?? []).map(mapEventItem),
    total: toNumber(res.total),
    page: res.page ?? params.page,
    page_size: res.pageSize ?? params.page_size,
  };
}

/** 小程序赛事详情（GET /v1/miniapp/events/{id}）。 */
export async function getEventDetail(eventId: string): Promise<EventDetail> {
  const res = await services.miniapp.GetEvent({ id: eventId });
  return {
    id: res.id ?? eventId,
    name: res.name ?? "",
    level: (res.level ?? "grade_a") as EventLevel,
    city: nullableString(res.city),
    venue: nullableString(res.venue),
    event_date: nullableString(res.eventDate),
    cover_url: res.coverUrl ? absoluteUrl(res.coverUrl) : null,
    fee: toNumber(res.fee),
    status: (res.status ?? "upcoming") as EventStatus,
    timeline: {
      reg_start_at: nullableString(res.timeline?.regStartAt),
      reg_end_at: nullableString(res.timeline?.regEndAt),
      lottery_at: nullableString(res.timeline?.lotteryAt),
      material_check_at: nullableString(res.timeline?.materialCheckAt),
      start_at: nullableString(res.timeline?.startAt),
    },
    groups: (res.groups ?? []).map((group) => ({
      group_id: group.groupId ?? "",
      level: (group.level ?? "U11") as GroupLevel,
      dance_type: (group.danceType ?? "classical") as DanceType,
      birth_year_from: group.birthYearFrom ?? 0,
      birth_year_to: group.birthYearTo ?? 0,
      quota: group.quota ?? 0,
      registered: group.registered ?? 0,
      remaining: group.remaining ?? 0,
      enabled: !!group.enabled,
    })),
    refund_policy: nullableString(res.refundPolicy),
    work_duration_limit: nullableString(res.workDurationLimit),
    process_desc: nullableString(res.processDesc),
    honor_desc: nullableString(res.honorDesc),
    registered_by_me: !!res.registeredByMe,
  };
}
