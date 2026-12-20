import dayjs from "dayjs";

/** 时间格式化：YYYY-MM-DD HH:mm。 */
export function formatTime(value?: string | null): string {
  return value ? dayjs(value).format("YYYY-MM-DD HH:mm") : "-";
}

/** 分 → ¥ 元展示。 */
export function formatMoney(cents?: number | string | null): string {
  const value = Number(cents ?? 0);
  if (Number.isNaN(value)) return "¥0.00";
  const sign = value < 0 ? "-" : "";
  return `${sign}¥${(Math.abs(value) / 100).toFixed(2)}`;
}

/** 表单输入元 → 接口分。 */
export function yuanToCents(yuan?: number | string | null): number {
  const value = Number(yuan ?? 0);
  if (Number.isNaN(value)) return 0;
  return Math.round(value * 100);
}

/** 接口分 → 表单元。 */
export function centsToYuan(cents?: number | string | null): number {
  const value = Number(cents ?? 0);
  return Number.isNaN(value) ? 0 : value / 100;
}

/** 万分比 → 百分比展示，如 1000 → 10.00%。 */
export function formatRate(basisPoints?: number | null): string {
  const value = Number(basisPoints ?? 0);
  return `${(value / 100).toFixed(2)}%`;
}

/** 余额变动前后展示。 */
export function changeText(
  before?: number | string | null,
  after?: number | string | null
): string {
  return `${formatMoney(before)} → ${formatMoney(after)}`;
}
