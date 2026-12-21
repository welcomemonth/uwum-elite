import type {
  DanceType,
  EventItem,
  GroupLevel,
  LotteryEntry,
  LotterySession,
  RegistrationListItem,
} from "../types/models";
import { formatDate } from "../utils/format";
import { listEvents } from "./events";
import { listAllRegistrations } from "./registrations";

/**
 * 小程序抽签（后端暂未提供按用户查询/抽签的小程序接口，当前沿用本地 mock）：
 * - 场次由「我的有效报名 + 对应赛事」推导，便于联调时看到真实数据；
 * - 抽签结果按 entry_id 存在本地缓存（不含证件号），重复抽签返回原结果；
 * - 抽签名单与真实抽签能力以 H5（public_links token）为准，待小程序接口上线后替换。
 */
const SLOT_STORAGE_KEY = "de.lottery.slots";

interface StoredSlot {
  letter: string;
  no: number;
  drawn_at: string;
}

export interface MyLotteryResult {
  sessions: LotterySession[];
  pending_count: number;
  server_time: string;
}

export interface DrawResult {
  status: "drawn" | "already_drawn";
  slot: { letter: string; no: number };
  drawn_at: string;
  auto_drawn: boolean;
}

function readSlots(): Record<string, StoredSlot> {
  try {
    const value = wx.getStorageSync(SLOT_STORAGE_KEY);
    return value && typeof value === "object" ? (value as Record<string, StoredSlot>) : {};
  } catch {
    return {};
  }
}

function writeSlot(entryId: string, slot: StoredSlot): void {
  try {
    const slots = readSlots();
    slots[entryId] = slot;
    wx.setStorageSync(SLOT_STORAGE_KEY, slots);
  } catch {
    // 本地缓存失败不影响本次抽签结果的展示。
  }
}

function entryKey(eventId: string, danceType: string): string {
  return `${eventId}:${danceType}`;
}

function sessionStatus(event: EventItem): LotterySession["status"] {
  if (event.status === "finished") {
    return "ended";
  }
  if (event.status === "reg_closed") {
    return "ongoing";
  }
  return "not_started";
}

function mockWindow(
  status: LotterySession["status"],
  now: number,
): { start_at: string; end_at: string } {
  if (status === "ongoing") {
    return {
      start_at: new Date(now - 24 * 3600 * 1000).toISOString(),
      end_at: new Date(now + 3 * 24 * 3600 * 1000).toISOString(),
    };
  }
  if (status === "ended") {
    return {
      start_at: new Date(now - 7 * 24 * 3600 * 1000).toISOString(),
      end_at: new Date(now - 24 * 3600 * 1000).toISOString(),
    };
  }
  return {
    start_at: new Date(now + 3 * 24 * 3600 * 1000).toISOString(),
    end_at: new Date(now + 7 * 24 * 3600 * 1000).toISOString(),
  };
}

function toEntry(
  registration: RegistrationListItem,
  slots: Record<string, StoredSlot>,
): LotteryEntry {
  const entryId = entryKey(registration.event_id, registration.dance_type);
  const stored = slots[entryId];
  return {
    entry_id: entryId,
    name: registration.player_name,
    genre: registration.dance_type as DanceType,
    age_group: registration.level_group as GroupLevel,
    program: null,
    institution: null,
    slot: stored ? { letter: stored.letter, no: stored.no } : null,
    drawn_at: stored?.drawn_at ?? null,
    auto_drawn: false,
    drawn: !!stored,
  };
}

function buildSessions(
  registrations: RegistrationListItem[],
  events: EventItem[],
): LotterySession[] {
  const now = Date.now();
  const slots = readSlots();
  const eventMap = new Map(events.map((event) => [event.id, event]));
  const byEvent = new Map<string, RegistrationListItem[]>();

  for (const registration of registrations) {
    if (registration.status !== "paid") {
      continue;
    }
    if (!eventMap.has(registration.event_id)) {
      continue;
    }
    const list = byEvent.get(registration.event_id) ?? [];
    list.push(registration);
    byEvent.set(registration.event_id, list);
  }

  const sessions: LotterySession[] = [];
  for (const [eventId, items] of byEvent) {
    const event = eventMap.get(eventId);
    if (!event) {
      continue;
    }
    const status = sessionStatus(event);
    const window = mockWindow(status, now);
    sessions.push({
      session_id: eventId,
      title: event.name,
      event_id: eventId,
      start_at: window.start_at,
      end_at: window.end_at,
      status,
      entries: items.map((item) => toEntry(item, slots)),
    });
  }

  const rank = { ongoing: 0, not_started: 1, ended: 2 };
  return sessions.sort((a, b) => rank[a.status] - rank[b.status]);
}

/** 我的抽签场次（本地 mock，由我的有效报名推导）。 */
export async function listMyLotteries(): Promise<MyLotteryResult> {
  const [registrations, events] = await Promise.all([
    listAllRegistrations(),
    listEvents({ page: 1, page_size: 100 }),
  ]);
  const sessions = buildSessions(registrations, events.list);
  const pending = sessions.reduce(
    (sum, session) =>
      sum +
      (session.status === "ongoing"
        ? session.entries.filter((entry) => !entry.drawn).length
        : 0),
    0,
  );
  return {
    sessions,
    pending_count: pending,
    server_time: new Date().toISOString(),
  };
}

/** 从姓名 + 证件号生成本地稳定的假随机槽位（演示用）。 */
function mockSlot(seedText: string): { letter: string; no: number } {
  const seed = seedText
    .split("")
    .reduce((total, char) => (total * 31 + char.charCodeAt(0)) % 100000, 7);
  const letter = String.fromCharCode(65 + (seed % 4));
  const no = (Math.floor(seed / 4) % 10) + 1;
  return { letter, no };
}

/** 我的抽签路径：按记录 ID 抽签（本地 mock，幂等）。 */
export function drawEntry(entry: LotteryEntry, title: string): DrawResult {
  const slots = readSlots();
  const stored = slots[entry.entry_id];
  if (stored) {
    return {
      status: "already_drawn",
      slot: { letter: stored.letter, no: stored.no },
      drawn_at: stored.drawn_at,
      auto_drawn: false,
    };
  }
  const slot = mockSlot(`${title}:${entry.name}:${entry.entry_id}`);
  const drawnAt = new Date().toISOString();
  writeSlot(entry.entry_id, { ...slot, drawn_at: drawnAt });
  return { status: "drawn", slot, drawn_at: drawnAt, auto_drawn: false };
}

/**
 * 手动抽签路径：姓名 + 证件号（本地 mock）。
 * 证件号只参与本地种子计算，不落缓存。
 */
export function drawByCredentials(
  session: LotterySession,
  name: string,
  idCard: string,
): DrawResult {
  const entryId = entryKey(session.session_id, `${name}:${idCard}`);
  const slots = readSlots();
  const stored = slots[entryId];
  if (stored) {
    return {
      status: "already_drawn",
      slot: { letter: stored.letter, no: stored.no },
      drawn_at: stored.drawn_at,
      auto_drawn: false,
    };
  }
  const slot = mockSlot(`${session.session_id}:${name}:${idCard}`);
  const drawnAt = new Date().toISOString();
  writeSlot(entryId, { ...slot, drawn_at: drawnAt });
  return { status: "drawn", slot, drawn_at: drawnAt, auto_drawn: false };
}

/** 场次时间窗展示（MM.DD HH:mm – MM.DD HH:mm）。 */
export function formatLotteryWindow(startAt: string | null, endAt: string | null): string {
  if (!startAt && !endAt) {
    return "不限制时间";
  }
  const start = startAt ? formatDate(startAt, "MM.DD HH:mm") : "不限";
  const end = endAt ? formatDate(endAt, "MM.DD HH:mm") : "不限";
  return `${start} – ${end}`;
}
