import dayjs from 'dayjs'

export function formatTime(value?: string | null) {
  return value ? dayjs(value).format('YYYY-MM-DD HH:mm') : '-'
}

export function formatDate(value?: string | null) {
  return value ? dayjs(value).format('YYYY-MM-DD') : '-'
}

/** 分 → ¥ 元展示。 */
export function formatMoney(cents?: number | string | null) {
  const value = Number(cents ?? 0)
  if (Number.isNaN(value)) return '¥0.00'
  return `¥${(value / 100).toFixed(2)}`
}

/** 表单输入元 → 接口分。 */
export function yuanToCents(yuan?: number | null) {
  const value = Number(yuan ?? 0)
  return Number.isNaN(value) ? 0 : Math.round(value * 100)
}

/** 接口分 → 表单元。 */
export function centsToYuan(cents?: number | string | null) {
  const value = Number(cents ?? 0)
  return Number.isNaN(value) ? 0 : value / 100
}

/** 万分比 → 百分比展示，如 1000 → 10.00%。 */
export function formatRate(basisPoints?: number | null) {
  const value = Number(basisPoints ?? 0)
  return `${(value / 100).toFixed(2)}%`
}

/** 表单百分比 / 万分比输入保持简单：直接使用万分比数字。 */
export function formatJson(value?: string | null) {
  if (!value) return ''
  try {
    return JSON.stringify(JSON.parse(value), null, 2)
  } catch {
    return value
  }
}
