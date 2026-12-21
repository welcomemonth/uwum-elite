import type { DanceType, EventDetail, GroupLevel } from "../../types/models";
import { danceTypeText } from "../../utils/event";
import { formatDate } from "../../utils/format";

export interface TimelineView {
  label: string;
  dateText: string;
  done: boolean;
}

export interface GroupItemView {
  groupId: string;
  level: GroupLevel;
  danceType: DanceType;
  danceTypeText: string;
  registered: number;
  quota: number;
  remaining: number;
  tagText: string;
  tagClass: string;
  percent: number;
  enabled: boolean;
  canWaitlist: boolean;
}

export interface GroupSectionView {
  level: GroupLevel;
  birthRange: string;
  items: GroupItemView[];
}

const LEVEL_ORDER: GroupLevel[] = ["U11", "U13", "U15"];

export function timelineView(event: EventDetail): TimelineView[] {
  const nodes: Array<{ label: string; value: string | null }> = [
    { label: "开放报名", value: event.timeline.reg_start_at },
    { label: "报名截止", value: event.timeline.reg_end_at },
    { label: "线下抽签", value: event.timeline.lottery_at },
    { label: "正式比赛", value: event.timeline.start_at },
  ];
  const now = Date.now();
  return nodes.map((node) => {
    const time = node.value ? new Date(node.value).getTime() : 0;
    return {
      label: node.label,
      dateText: node.value ? formatDate(node.value, "MM.DD") : "—",
      done: time > 0 && time <= now,
    };
  });
}

export function groupSections(event: EventDetail): GroupSectionView[] {
  const byLevel = new Map<GroupLevel, GroupItemView[]>();
  const ranges = new Map<GroupLevel, string>();
  for (const group of event.groups) {
    const remaining = Math.max(0, group.remaining);
    const percent =
      group.quota > 0 ? Math.min(100, Math.round((group.registered / group.quota) * 100)) : 0;
    const full = group.enabled && remaining === 0;
    const item: GroupItemView = {
      groupId: group.group_id,
      level: group.level,
      danceType: group.dance_type,
      danceTypeText: danceTypeText(group.dance_type),
      registered: group.registered,
      quota: group.quota,
      remaining,
      tagText: remaining === 0 ? "已满" : `剩余 ${remaining} 席`,
      tagClass: !group.enabled
        ? "app-tag--muted"
        : remaining === 0
          ? "app-tag--muted"
          : remaining <= 3
            ? "app-tag--yellow"
            : "",
      percent,
      enabled: group.enabled,
      canWaitlist: full && event.status === "registering",
    };
    const items = byLevel.get(group.level) ?? [];
    items.push(item);
    byLevel.set(group.level, items);
    ranges.set(group.level, `${group.birth_year_from}–${group.birth_year_to} 年出生`);
  }
  return LEVEL_ORDER.filter((level) => byLevel.has(level)).map((level) => ({
    level,
    birthRange: ranges.get(level) ?? "",
    items: byLevel.get(level) ?? [],
  }));
}
