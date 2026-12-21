import type { EventDetail, GroupLevel } from "../types/models";

export interface IdentityGroup {
  level: GroupLevel;
  birthYear: number;
  birthFrom: number;
  birthTo: number;
}

const ID_CARD_PATTERN = /^\d{17}[\dXx]$/;

/** GB 11643-1999 加权因子与校验码字符。 */
const ID_CARD_WEIGHTS = [7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2];
const ID_CARD_CHECK_CODES = "10X98765432";

/** 合法的省级行政区划代码前两位（含港澳台及国外）。 */
const ID_CARD_PROVINCE_CODES = new Set([
  "11", "12", "13", "14", "15",
  "21", "22", "23",
  "31", "32", "33", "34", "35", "36", "37",
  "41", "42", "43", "44", "45", "46",
  "50", "51", "52", "53", "54",
  "61", "62", "63", "64", "65",
  "71", "81", "82", "91",
]);

/** 解析身份证中的出生日期；格式/日期非法或晚于今天时返回 null。 */
function parseBirthDate(idCard: string): Date | null {
  const value = idCard.trim().toUpperCase();
  if (!ID_CARD_PATTERN.test(value)) {
    return null;
  }
  const year = Number(value.slice(6, 10));
  const month = Number(value.slice(10, 12));
  const day = Number(value.slice(12, 14));
  if (year < 1900 || month < 1 || month > 12 || day < 1 || day > 31) {
    return null;
  }
  const date = new Date(year, month - 1, day);
  if (date.getFullYear() !== year || date.getMonth() !== month - 1 || date.getDate() !== day) {
    return null;
  }
  if (date.getTime() > Date.now()) {
    return null;
  }
  return date;
}

/** 校验 18 位大陆身份证号（格式 / 地区码 / 出生日期 / 校验位）。返回错误文案，合法返回 null。 */
export function validateIdCard(idCard: string): string | null {
  const value = idCard.trim().toUpperCase();
  if (!value) {
    return "请填写身份证号";
  }
  if (!ID_CARD_PATTERN.test(value)) {
    return "身份证号应为 18 位（末位可为 X）";
  }
  if (!ID_CARD_PROVINCE_CODES.has(value.slice(0, 2))) {
    return "身份证号地区码不正确，请检查后重试";
  }
  if (!parseBirthDate(value)) {
    return "身份证号中的出生日期不正确，请检查后重试";
  }
  if (value.slice(14, 17) === "000") {
    return "身份证号顺序码不正确，请检查后重试";
  }
  let sum = 0;
  for (let i = 0; i < 17; i += 1) {
    sum += Number(value[i]) * ID_CARD_WEIGHTS[i];
  }
  if (value[17] !== ID_CARD_CHECK_CODES[sum % 11]) {
    return "身份证号校验位不正确，请检查后重试";
  }
  return null;
}

/**
 * 从 18 位大陆身份证号解析出生年份。
 * 只做前端即时提示，最终组别以服务端判定为准；格式或日期段非法时返回 null。
 */
export function birthYearFromIdCard(idCard: string): number | null {
  return parseBirthDate(idCard)?.getFullYear() ?? null;
}

/** 按赛事组别配置（出生年份区间）匹配年龄组；未匹配返回 null。 */
export function groupForEvent(event: EventDetail, idCard: string): IdentityGroup | null {
  const birthYear = birthYearFromIdCard(idCard);
  if (birthYear === null) {
    return null;
  }
  for (const group of event.groups) {
    if (!group.enabled) {
      continue;
    }
    if (birthYear >= group.birth_year_from && birthYear <= group.birth_year_to) {
      return {
        level: group.level,
        birthYear,
        birthFrom: group.birth_year_from,
        birthTo: group.birth_year_to,
      };
    }
  }
  return null;
}

/** 身份证脱敏展示：前 6 后 4，中间 8 位星号。 */
export function maskIdCard(idCard: string): string {
  const value = idCard.trim();
  if (value.length < 10) {
    return value ? "****" : "";
  }
  return `${value.slice(0, 6)}********${value.slice(-4)}`;
}
