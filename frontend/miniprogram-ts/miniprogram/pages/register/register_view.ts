import type { AddOnOption, DanceType, EventDetail, RegistrationListItem } from "../../types/models";
import { danceTypeText } from "../../utils/event";
import type { IdentityGroup } from "../../utils/identity";

export interface DanceOptionView {
  value: DanceType;
  label: string;
  hint: string;
  disabled: boolean;
}

export interface HistoryOption {
  key: string;
  label: string;
  playerName: string;
  registrationId: string;
}

export interface AddOnView extends AddOnOption {
  priceText: string;
  selected: boolean;
  showDetail: boolean;
}

export function groupTextOf(info: IdentityGroup | null, idCard: string): string {
  if (!idCard.trim()) {
    return "填写身份证号后显示组别";
  }
  if (!info) {
    return "未匹配到年龄组，请核对身份证号出生年份";
  }
  return `所属组别：${info.level}（${info.birthYear} 年出生，${info.birthFrom}–${info.birthTo} 年区间）`;
}

export function danceOptionsOf(
  event: EventDetail,
  info: IdentityGroup | null,
  registered: DanceType[],
): DanceOptionView[] {
  return (["classical", "folk"] as DanceType[]).map((value) => {
    const already = registered.includes(value);
    const group = info
      ? event.groups.find((item) => item.level === info.level && item.dance_type === value)
      : undefined;
    let hint = "填写身份证号后显示名额";
    if (already) {
      hint = "已报名，请勿重复提交";
    } else if (info) {
      if (!group) {
        hint = "该组别未开放";
      } else if (!group.enabled) {
        hint = "该组别已关闭";
      } else if (group.remaining <= 0) {
        hint = "名额已满，可提交候补";
      } else {
        hint = `剩余 ${Math.max(0, group.remaining)} 席`;
      }
    }
    return {
      value,
      label: danceTypeText(value),
      hint,
      disabled: already,
    };
  });
}

export function historyOptionsOf(list: RegistrationListItem[]): HistoryOption[] {
  const seen = new Set<string>();
  const options: HistoryOption[] = [];
  for (const item of list) {
    const key = item.player_name;
    if (seen.has(key) || !item.player_name) {
      continue;
    }
    seen.add(key);
    options.push({
      key,
      label: `${item.player_name} · ${item.event_name}`,
      playerName: item.player_name,
      registrationId: item.registration_id,
    });
    if (options.length >= 6) {
      break;
    }
  }
  return options;
}

export function addOnViewsOf(
  addOns: AddOnOption[],
  selectedIds: string[],
  detailAddOnId: string,
): AddOnView[] {
  return addOns.map((item) => ({
    ...item,
    priceText: `¥${Math.round(item.price / 100)}`,
    selected: selectedIds.includes(item.id),
    showDetail: detailAddOnId === item.id,
  }));
}

export function selectedAddOnsOf(addOns: AddOnOption[], selectedIds: string[]): AddOnOption[] {
  return addOns.filter((item) => selectedIds.includes(item.id));
}
