import { h5ApiPath } from '@/utils/http'

/** 抽签 H5 微信授权入口（浏览器 302 跳转，不走 protojson 客户端）。 */
export function lotteryAuthStartUrl(token: string): string {
  return h5ApiPath(`/h5/lottery/${encodeURIComponent(token)}/auth/start`)
}
