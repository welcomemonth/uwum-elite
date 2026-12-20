import type { AxiosError, AxiosRequestConfig } from 'axios'
import Axios from 'axios'

/** 后端接口基础地址：默认同源（本地由 Vite 代理 /v1、/h5、/static 到后端）。 */
const API_BASE_URL = (import.meta.env.VITE_API_BASE_URL || '').replace(/\/+$/, '')

export class ApiError extends Error {
  status: number
  reason: string

  constructor(status: number, reason: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.reason = reason
  }
}

const axiosInstance = Axios.create({
  baseURL: API_BASE_URL,
  timeout: 15000,
  withCredentials: true,
  headers: { Accept: 'application/protojson' },
})

axiosInstance.interceptors.response.use(
  response => response,
  (error: AxiosError<{ reason?: string, message?: string }>) => {
    if (Axios.isCancel(error)) {
      return Promise.reject(error)
    }
    const status = error.response?.status ?? 0
    const data = error.response?.data
    const reason = typeof data?.reason === 'string' ? data.reason : ''
    const message = typeof data?.message === 'string' && data.message
      ? data.message
      : (status === 0 ? '网络连接异常，请稍后重试' : '请求失败，请稍后重试')
    return Promise.reject(new ApiError(status, reason, message))
  },
)

export function apiAssetUrl(path: string): string {
  if (!path) return ''
  if (/^https?:\/\//i.test(path)) return path
  if (!API_BASE_URL) return path
  return `${API_BASE_URL}/${path.replace(/^\/+/, '')}`
}

export function h5ApiPath(path: string): string {
  if (/^https?:\/\//i.test(path)) return path
  return `${API_BASE_URL}${path.startsWith('/') ? path : `/${path}`}`
}

function send<T>(config: AxiosRequestConfig): Promise<T> {
  return axiosInstance.request(config).then(res => res.data as T)
}

export const http = {
  /** 通用请求：生成客户端（protojson）与自定义接口共用，鉴权/超时/错误处理统一在此收敛。 */
  request: send,
  get<T>(url: string, config?: AxiosRequestConfig): Promise<T> {
    return send<T>({ ...config, url, method: 'GET' })
  },
  post<T>(url: string, data?: unknown, config?: AxiosRequestConfig): Promise<T> {
    return send<T>({
      ...config,
      url,
      method: 'POST',
      data,
      headers: {
        'Content-Type': 'application/protojson',
        ...config?.headers,
      },
    })
  },
}
