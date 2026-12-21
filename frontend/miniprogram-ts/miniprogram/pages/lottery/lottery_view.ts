import type { LotteryEntry, LotterySession } from "../../types/models";
import { danceTypeText } from "../../utils/event";
import { formatDate } from "../../utils/format";
import { formatLotteryWindow } from "../../api/lottery";

export interface EntryView extends LotteryEntry {
  genreText: string;
  ageGroup: string;
  slotText: string;
  actionHint: string;
  buttonText: string;
  canDraw: boolean;
}

export interface SessionView extends LotterySession {
  statusText: string;
  statusTone: string;
  windowText: string;
  entries: EntryView[];
}

export interface DrawResultView {
  title: string;
  name: string;
  genreText: string;
  ageGroup: string;
  slotText: string;
}

const STATUS_LABELS: Record<LotterySession["status"], string> = {
  not_started: "未开始",
  ongoing: "抽签中",
  ended: "已截止",
};

const STATUS_TONES: Record<LotterySession["status"], string> = {
  not_started: "app-tag--muted",
  ongoing: "app-tag--purple",
  ended: "",
};

export function slotText(slot: { letter: string; no: number } | null): string {
  return slot ? `${slot.letter} 组第 ${slot.no} 号` : "";
}

function entryHint(session: LotterySession, entry: LotteryEntry): string {
  if (entry.drawn) {
    return entry.drawn_at
      ? `已于 ${formatDate(entry.drawn_at, "MM.DD HH:mm")} 完成抽签`
      : "已完成抽签";
  }
  if (session.status === "not_started") {
    return session.start_at ? `${formatDate(session.start_at, "MM.DD HH:mm")} 开始` : "等待开放";
  }
  if (session.status === "ended") {
    return "自动分配中，请稍后刷新";
  }
  return "待抽签";
}

function entryButtonText(session: LotterySession): string {
  if (session.status === "not_started") {
    return "未开始";
  }
  if (session.status === "ended") {
    return "已截止";
  }
  return "待抽签";
}

export function toSessionView(session: LotterySession): SessionView {
  return {
    ...session,
    statusText: STATUS_LABELS[session.status],
    statusTone: STATUS_TONES[session.status],
    windowText: formatLotteryWindow(session.start_at, session.end_at),
    entries: session.entries.map((entry) => ({
      ...entry,
      genreText: danceTypeText(entry.genre),
      ageGroup: entry.age_group,
      slotText: slotText(entry.slot),
      actionHint: entryHint(session, entry),
      buttonText: entryButtonText(session),
      canDraw: session.status === "ongoing" && !entry.drawn,
    })),
  };
}
