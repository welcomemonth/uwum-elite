import axios, { type AxiosError } from 'axios'
import { message } from 'ant-design-vue'

export type GeneratedRequest = {
  path: string
  method: string
  body: string | null
}

export const http = axios.create({ baseURL: '', withCredentials: true })

let redirecting = false

function errorMessageOf(error: AxiosError<{ reason?: string; message?: string }>) {
  const data = error.response?.data
  if (data && typeof data === 'object' && 'message' in data) {
    return data.message || data.reason || ''
  }
  return ''
}

http.interceptors.response.use(
  (response) => response,
  (error: AxiosError<{ reason?: string; message?: string }>) => {
    const status = error.response?.status
    const text = errorMessageOf(error)

    if (status === 401) {
      message.error(text || '登录已过期，请重新登录')
      if (!redirecting && !window.location.pathname.startsWith('/user/login')) {
        redirecting = true
        const redirect = encodeURIComponent(window.location.pathname + window.location.search)
        window.location.href = `/user/login?redirect=${redirect}`
      }
    } else if (status === 403) {
      message.error(text || '没有权限执行此操作')
    } else if (text) {
      message.error(text)
    } else if (error.code !== 'ERR_CANCELED') {
      message.error('请求失败，请稍后重试')
    }

    return Promise.reject(error)
  },
)

/** 生成客户端统一的请求处理器（Kratos protojson）。 */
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

/** 带鉴权的原始文件下载（导出 xlsx / zip 等）。 */
export async function downloadFile(path: string, fallbackName: string): Promise<void> {
  const response = await http.get('/' + path, {
    responseType: 'blob',
    headers: { Accept: '*/*' },
  })
  const disposition = String(response.headers['content-disposition'] || '')
  const encoded = disposition.match(/filename\*=UTF-8''([^;]+)/i)?.[1]
  const plain = disposition.match(/filename="?([^";]+)"?/i)?.[1]
  let filename = fallbackName
  if (encoded) {
    try {
      filename = decodeURIComponent(encoded)
    } catch {
      filename = fallbackName
    }
  } else if (plain) {
    filename = plain
  }
  const url = URL.createObjectURL(response.data as Blob)
  const link = document.createElement('a')
  link.href = url
  link.download = filename
  document.body.appendChild(link)
  link.click()
  link.remove()
  URL.revokeObjectURL(url)
}

/** 上传 multipart/form-data（内容图片、成绩导入等原始 HTTP 接口）。 */
export async function uploadMultipart<T>(path: string, form: FormData): Promise<T> {
  const response = await http.post('/' + path, form, {
    headers: { Accept: 'application/protojson' },
  })
  return response.data as T
}

/** 发送 JSON 请求（自定义原始 HTTP 接口，如成绩导入确认）。 */
export async function postJson<T>(path: string, data: unknown): Promise<T> {
  const response = await http.post('/' + path, data, {
    headers: {
      Accept: 'application/protojson',
      'Content-Type': 'application/json',
    },
  })
  return response.data as T
}
