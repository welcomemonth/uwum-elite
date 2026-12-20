import { http } from '@/utils/http'

/** 生成客户端（protoc-gen-typescript-http）的统一请求入参。 */
export interface GeneratedRequest {
  path: string
  method: string
  body: string | null
}

/** H5 端统一的 protojson 请求处理器（错误由 http 拦截器转为 ApiError，不跳转登录页）。 */
export function requestHandler({ path, method, body }: GeneratedRequest): Promise<unknown> {
  const headers: Record<string, string> = { Accept: 'application/protojson' }
  if (body) {
    headers['Content-Type'] = 'application/protojson'
  }

  return http.request({
    url: `/${path}`,
    method,
    data: body,
    headers,
  })
}
