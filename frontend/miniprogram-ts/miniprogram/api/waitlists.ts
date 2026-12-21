import { services } from "../services/index";
import type { PagedList } from "../types/api";
import type {
  DanceType,
  GroupLevel,
  SubmitWaitlistPayload,
  SubmitWaitlistResult,
  WaitlistItem,
  WaitlistStatus,
} from "../types/models";
import { nullableString, toNumber } from "../utils/format";
import { createIdempotencyKey } from "../utils/id";

function mapWaitlistItem(item: {
  id?: string;
  eventId?: string;
  eventName?: string;
  level?: string;
  danceType?: string;
  positionNo?: number;
  status?: string;
  createdAt?: string;
}): WaitlistItem {
  return {
    waitlist_id: item.id ?? "",
    event_id: item.eventId ?? "",
    event_name: item.eventName ?? "",
    level: (item.level ?? "U11") as GroupLevel,
    dance_type: (item.danceType ?? "classical") as DanceType,
    position_no: item.positionNo ?? 0,
    status: (item.status ?? "waiting") as WaitlistStatus,
    created_at: nullableString(item.createdAt) ?? "",
  };
}

/** 提交候补（POST /v1/miniapp/waitlists）。 */
export async function submitWaitlist(
  eventId: string,
  payload: SubmitWaitlistPayload,
): Promise<SubmitWaitlistResult> {
  const res = await services.miniappAccount.SubmitMyWaitlist({
    eventId,
    groupId: payload.group_id,
    name: payload.name,
    phone: payload.phone,
    idCardNo: payload.id_card_no ?? "",
    requestId: createIdempotencyKey(),
    institution: payload.institution ?? "",
  });
  const waitlist = res.waitlist;
  return {
    waitlist_id: waitlist?.id ?? "",
    position_no: waitlist?.positionNo ?? 0,
    status: "waiting",
  };
}

/** 我的候补列表（GET /v1/miniapp/waitlists/mine）。 */
export async function listWaitlists(params: {
  page: number;
  page_size: number;
}): Promise<PagedList<WaitlistItem>> {
  const res = await services.miniappAccount.ListMyWaitlists({
    page: params.page,
    pageSize: params.page_size,
  });
  return {
    list: (res.list ?? []).map(mapWaitlistItem),
    total: toNumber(res.total),
    page: res.page ?? params.page,
    page_size: res.pageSize ?? params.page_size,
  };
}

/** 一次拉取本人全部候补，供「我的」页角标与候补列表使用。 */
export async function listAllWaitlists(): Promise<WaitlistItem[]> {
  const pageSize = 100;
  const first = await listWaitlists({ page: 1, page_size: pageSize });
  const all = [...first.list];
  while (all.length < first.total) {
    const next = await listWaitlists({
      page: Math.floor(all.length / pageSize) + 1,
      page_size: pageSize,
    });
    if (next.list.length === 0) {
      break;
    }
    all.push(...next.list);
  }
  return all;
}

/** 取消候补（POST /v1/miniapp/waitlists/{id}/cancel；仅排队中可取消）。 */
export async function cancelWaitlist(waitlistId: string): Promise<null> {
  await services.miniappAccount.CancelMyWaitlist({ id: waitlistId });
  return null;
}
