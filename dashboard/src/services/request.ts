import axios, { type AxiosError } from 'axios'
import { message } from 'ant-design-vue'

export type GeneratedRequest = {
  path: string
  method: string
  body: string | null
}

export const http = axios.create({ baseURL: '/' })

http.interceptors.response.use(
  (response) => response,
  (error: AxiosError<{ reason?: string; message?: string }>) => {
    const status = error.response?.status
    const data = error.response?.data

    if (status === 401) {
      message.error(data?.message || '登录已过期，请重新登录')
      const redirect = encodeURIComponent(
        window.location.pathname + window.location.search,
      )
      if (!window.location.pathname.startsWith('/user/login')) {
        window.location.href = `/user/login?redirect=${redirect}`
      }
    } else if (status === 403) {
      message.error(data?.message || '没有权限执行此操作')
    } else if (data?.message) {
      message.error(data.message)
    } else if (error.code !== 'ERR_CANCELED') {
      message.error('请求失败，请稍后重试')
    }

    return Promise.reject(error)
  },
)

export async function requestHandler({
  path,
  method,
  body,
}: GeneratedRequest): Promise<unknown> {
  const headers: Record<string, string> = {
    Accept: 'application/protojson',
  }
  if (body) headers['Content-Type'] = 'application/protojson'

  const response = await http.request({
    url: '/' + path,
    method,
    data: body,
    headers,
  })
  return response.data
}
