import { services } from "../services/index";
import type { MyRegistration } from "../shared/services/miniapp/v1/index";
import type { materialv1_MaterialSnapshot } from "../shared/services/admin/v1/index";
import type { PagedList } from "../types/api";
import type {
  DanceType,
  EventLevel,
  GroupLevel,
  Materials,
  MaterialStatus,
  RegistrationDetail,
  RegistrationListItem,
  RegistrationStatus,
  SubmitRegistrationPayload,
  SubmitRegistrationResult,
  UpdateMaterialsPayload,
  UpdateMaterialsResult,
} from "../types/models";
import { nullableString, toNumber } from "../utils/format";
import { requestJson } from "../utils/request";
import { uploadFile } from "../utils/upload";
import { getEventDetail } from "./events";

const DEFAULT_MATERIAL_STATUS: MaterialStatus = { total: 8, completed: 0, missing: [] };

function pickString(...values: Array<string | null | undefined>): string | null {
  for (const value of values) {
    if (typeof value === "string" && value.trim()) {
      return value;
    }
  }
  return null;
}

function mapMaterialStatus(
  status:
    | {
        total?: number;
        completed?: number;
        missing?: string[];
      }
    | undefined,
  fallback: MaterialStatus = DEFAULT_MATERIAL_STATUS,
): MaterialStatus {
  return {
    total: status?.total ?? fallback.total,
    completed: status?.completed ?? fallback.completed,
    missing: status?.missing ?? fallback.missing,
  };
}

function mapMaterials(
  snapshot?: materialv1_MaterialSnapshot,
  fallback?: {
    programName?: string;
    teacherName?: string;
    contactPhone?: string;
    photoUrl?: string;
    audioUrl?: string;
    audioFilename?: string;
  },
): Materials {
  return {
    photo_url: pickString(snapshot?.photo?.url, fallback?.photoUrl),
    audio_url: pickString(snapshot?.audio?.url, fallback?.audioUrl),
    audio_filename: pickString(snapshot?.audio?.originalName, fallback?.audioFilename),
    program_name: pickString(snapshot?.programName, fallback?.programName),
    teacher_name: pickString(snapshot?.teacherName, fallback?.teacherName),
    contact_phone: pickString(snapshot?.contactPhone, fallback?.contactPhone),
    express_address: pickString(snapshot?.expressAddress),
    work_intro: pickString(snapshot?.workIntro),
    special_req: pickString(snapshot?.specialReq),
    updated_at: pickString(snapshot?.updatedAt),
  };
}

function mapUpdateResult(snapshot: materialv1_MaterialSnapshot): UpdateMaterialsResult {
  return {
    material_status: mapMaterialStatus(snapshot.materialStatus),
    materials: mapMaterials(snapshot),
  };
}

function mapRegistrationStatus(item: MyRegistration): RegistrationStatus {
  const publicStatus = item.publicStatus ?? "";
  const orderStatus = item.orderStatus ?? "";
  if (publicStatus === "paid") {
    return "paid";
  }
  if (publicStatus === "refunded") {
    return "refunded";
  }
  if (publicStatus === "withdrawn") {
    return "withdrawn";
  }
  if (publicStatus === "pending_payment") {
    return "pending_payment";
  }
  if (publicStatus === "canceled") {
    return "canceled";
  }
  if (orderStatus === "refunding") {
    return "refunding";
  }
  return "paid";
}

function toRegistrationListItem(item: MyRegistration): RegistrationListItem {
  return {
    registration_id: item.id ?? "",
    event_id: item.eventId ?? "",
    event_name: item.eventName ?? "",
    level_group: (item.level ?? "U11") as GroupLevel,
    dance_type: (item.danceType ?? "classical") as DanceType,
    player_name: item.playerName ?? "",
    player_no: item.playerNo ?? "",
    order_no: item.orderNo ?? "",
    amount: toNumber(item.orderAmount),
    status: mapRegistrationStatus(item),
    material_status: {
      total: item.materialTotal ?? 0,
      completed: item.materialCompleted ?? 0,
      missing: item.missingItems ?? [],
    },
    material_deadline: nullableString(item.materialDeadline),
    submitted_at: nullableString(item.submittedAt),
  };
}

/** 提交报名（POST /v1/miniapp/registrations）。 */
export async function submitRegistration(
  eventId: string,
  payload: SubmitRegistrationPayload,
): Promise<SubmitRegistrationResult> {
  const res = await services.miniappRegistration.SubmitRegistration({
    eventId,
    groupId: payload.group_id,
    danceType: payload.dance_type,
    playerName: payload.player_name,
    idType: payload.id_type ?? "id_card",
    idCardNo: payload.id_card_no,
    institution: payload.institution ?? "",
    contactPhone: payload.contact_phone ?? "",
    addOnIds: payload.add_on_ids ?? [],
    requestId: payload.idempotency_key,
  });
  const registration = res.registration;
  const order = res.order;
  return {
    order_no: order?.orderNo ?? "",
    order_id: order?.orderId ?? "",
    registration_id: registration?.registrationId ?? "",
    amount: toNumber(order?.amount),
    level: (registration?.level ?? "U11") as GroupLevel,
    dance_type: (registration?.danceType ?? payload.dance_type) as DanceType,
    material_deadline: nullableString(res.materialDeadline),
    reused: !!res.reused,
  };
}

/** 我的报名列表（GET /v1/miniapp/registrations/mine）。 */
export async function listRegistrations(params: {
  page: number;
  page_size: number;
}): Promise<PagedList<RegistrationListItem>> {
  const res = await services.miniappAccount.ListMyRegistrations({
    page: params.page,
    pageSize: params.page_size,
  });
  return {
    list: (res.list ?? []).map(toRegistrationListItem),
    total: toNumber(res.total),
    page: res.page ?? params.page,
    page_size: res.pageSize ?? params.page_size,
  };
}

/**
 * 一次拉取本人全部报名：「我的」页角标与报名列表筛选需要完整数据，避免分页筛选缺项。
 */
export async function listAllRegistrations(): Promise<RegistrationListItem[]> {
  const pageSize = 100;
  const first = await listRegistrations({ page: 1, page_size: pageSize });
  const all = [...first.list];
  while (all.length < first.total) {
    const next = await listRegistrations({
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

async function fetchMaterialSnapshot(registrationId: string): Promise<materialv1_MaterialSnapshot> {
  return requestJson<materialv1_MaterialSnapshot>(
    `v1/miniapp/registrations/${registrationId}/materials`,
    "GET",
  );
}

/** 报名详情（GET /v1/miniapp/registrations/{id} + 资料快照）。 */
export async function getRegistrationDetail(registrationId: string): Promise<RegistrationDetail> {
  const res = await services.miniappAccount.GetMyRegistration({ id: registrationId });
  const reg = res.registration;
  if (!reg) {
    throw new Error("报名单不存在");
  }

  const [snapshot, event, order] = await Promise.all([
    fetchMaterialSnapshot(registrationId).catch(() => undefined),
    reg.eventId
      ? getEventDetail(reg.eventId).catch(() => null)
      : Promise.resolve(null),
    reg.orderId
      ? services.miniappAccount.GetMyOrder({ id: reg.orderId }).catch(() => null)
      : Promise.resolve(null),
  ]);

  const fallbackMaterialStatus: MaterialStatus = {
    total: reg.materialTotal ?? 0,
    completed: reg.materialCompleted ?? 0,
    missing: reg.missingItems ?? [],
  };
  const refundStatus = res.refundStatus ?? "";
  const refund = res.refundTicketNo
    ? {
        ticket_no: res.refundTicketNo,
        status:
          refundStatus === "refunded" || refundStatus === "completed"
            ? ("refunded" as const)
            : ("processing" as const),
        reason: res.refundReason ?? "",
      }
    : null;

  return {
    status: mapRegistrationStatus(reg),
    status_desc: res.statusDesc || reg.statusDesc || "",
    material_readonly: !!(res.materialReadonly || snapshot?.readonly),
    material_status: mapMaterialStatus(snapshot?.materialStatus, fallbackMaterialStatus),
    event: {
      id: reg.eventId ?? "",
      name: reg.eventName ?? "",
      level: (event?.level ?? "") as EventLevel | "",
      event_date: event?.event_date ?? null,
    },
    level_group: (reg.level ?? "U11") as GroupLevel,
    dance_type: (reg.danceType ?? "classical") as DanceType,
    player_name: reg.playerName ?? "",
    player_no: reg.playerNo ?? "",
    institution: null,
    order_no: reg.orderNo ?? "",
    amount: toNumber(reg.orderAmount),
    paid_at: nullableString(order?.paidAt),
    refund,
    materials: mapMaterials(snapshot, res.materials),
  };
}

/** 更新 6 项文本资料（PUT /v1/miniapp/registrations/{id}/materials）。 */
export async function updateMaterials(
  registrationId: string,
  payload: UpdateMaterialsPayload,
): Promise<UpdateMaterialsResult> {
  const body: Record<string, unknown> = {};
  if (payload.program_name !== undefined) body.programName = payload.program_name;
  if (payload.teacher_name !== undefined) body.teacherName = payload.teacher_name;
  if (payload.contact_phone !== undefined) body.contactPhone = payload.contact_phone;
  if (payload.express_address !== undefined) body.expressAddress = payload.express_address;
  if (payload.work_intro !== undefined) body.workIntro = payload.work_intro;
  if (payload.special_req !== undefined) body.specialReq = payload.special_req;
  const snapshot = await requestJson<materialv1_MaterialSnapshot>(
    `v1/miniapp/registrations/${registrationId}/materials`,
    "PUT",
    body,
  );
  return mapUpdateResult(snapshot);
}

/** 上传/替换证件照（POST /v1/miniapp/registrations/{id}/materials/photo）。 */
export async function uploadMaterialPhoto(
  registrationId: string,
  filePath: string,
): Promise<UpdateMaterialsResult> {
  const snapshot = await uploadFile<materialv1_MaterialSnapshot>({
    path: `/v1/miniapp/registrations/${registrationId}/materials/photo`,
    filePath,
    name: "photo",
  });
  return mapUpdateResult(snapshot);
}

/** 上传/替换舞蹈音频（POST /v1/miniapp/registrations/{id}/materials/audio）。 */
export async function uploadMaterialAudio(
  registrationId: string,
  filePath: string,
): Promise<UpdateMaterialsResult> {
  const snapshot = await uploadFile<materialv1_MaterialSnapshot>({
    path: `/v1/miniapp/registrations/${registrationId}/materials/audio`,
    filePath,
    name: "audio",
  });
  return mapUpdateResult(snapshot);
}
