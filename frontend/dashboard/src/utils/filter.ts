/** CEL/AIP-160 字符串字面量转义。 */
export function celString(value: string) {
  return `"${value.replace(/\\/g, '\\\\').replace(/"/g, '\\"')}"`
}

/** 构造 `field="value"` 条件；空值忽略。 */
export function celEq(field: string, value?: string | null) {
  if (value === undefined || value === null || value === '') return ''
  return `${field}=${celString(String(value))}`
}

/** 构造关键字 OR 匹配条件（如 name / 手机号 / 订单号）。 */
export function celKeyword(fields: string[], keyword?: string | null) {
  const word = (keyword || '').trim()
  if (!word) return ''
  return fields.map((field) => celEq(field, word)).join(' OR ')
}

/** 合并多个过滤条件（忽略空项）。 */
export function joinFilter(parts: Array<string | undefined | null | false>) {
  const list = parts.filter((p): p is string => Boolean(p && String(p).trim()))
  return list.length ? list.join(' AND ') : undefined
}
