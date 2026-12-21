import type {
  InstitutionRankEntry,
  RankingDirectEntry,
  RankingEntry,
} from "../../types/models";

export interface DirectView extends RankingDirectEntry {
  awardText: string;
  initial: string;
}

export interface RankView extends RankingEntry {
  isNew: boolean;
  changeText: string;
  changeTone: "up" | "down" | "same";
  showAdvanceLine: boolean;
  rankText: string;
  initial: string;
}

export interface InstitutionView extends InstitutionRankEntry {
  honorText: string;
}

/** 直通榜条目副文案：新接口不再返回奖项明细，展示年度积分与直通资格。 */
export function awardText(item: RankingDirectEntry): string {
  return item.total_points > 0
    ? `已获总决赛资格 · 年度积分 ${item.total_points}`
    : "已获总决赛资格";
}

export function rankView(item: RankingEntry, quota: number): RankView {
  return {
    ...item,
    isNew: false,
    changeTone: "same",
    changeText: "—",
    showAdvanceLine: item.rank === quota,
    rankText: String(item.rank).padStart(2, "0"),
    initial: item.name.slice(-1),
  };
}

/** 按姓名本地过滤（接口整榜返回，前端不额外请求）。 */
export function filterByName<T extends { name: string }>(list: T[], keyword: string): T[] {
  const key = keyword.trim();
  if (!key) {
    return list;
  }
  return list.filter((item) => item.name.includes(key));
}
