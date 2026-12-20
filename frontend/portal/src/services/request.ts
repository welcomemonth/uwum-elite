import Axios, {
  type AxiosError,
  type AxiosInstance,
  type AxiosRequestConfig
} from "axios";

/** 后端接口基础地址：默认同源（本地由 Vite 代理 /v1、/h5、/static 到后端）。 */
const API_BASE_URL = (import.meta.env.VITE_API_BASE_URL || "").replace(
  /\/+$/,
  ""
);

/** 登录凭证在 localStorage 中的存储键（机构端 / 后续评委端共用）。 */
const TOKEN_KEY = "portal-token";

/** 生成客户端（protoc-gen-typescript-http）的统一请求入参。 */
export interface GeneratedRequest {
  path: string;
  method: string;
  body: string | null;
}

/** 统一的接口错误类型，便于页面按 status / reason 分支处理。 */
export class ApiError extends Error {
  status: number;
  reason: string;

  constructor(status: number, reason: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.reason = reason;
  }
}

export function getServiceToken(): string {
  return localStorage.getItem(TOKEN_KEY) || "";
}

export function setServiceToken(token: string): void {
  localStorage.setItem(TOKEN_KEY, token);
}

export function clearServiceToken(): void {
  localStorage.removeItem(TOKEN_KEY);
}

const axiosInstance: AxiosInstance = Axios.create({
  baseURL: API_BASE_URL,
  timeout: 15000,
  withCredentials: true,
  headers: { Accept: "application/protojson" }
});

axiosInstance.interceptors.request.use(config => {
  const token = getServiceToken();
  if (token) {
    config.headers.Authorization = `Bearer ${token}`;
  }
  return config;
});

axiosInstance.interceptors.response.use(
  response => response,
  (error: AxiosError<{ reason?: string; message?: string }>) => {
    if (Axios.isCancel(error)) {
      return Promise.reject(error);
    }
    const status = error.response?.status ?? 0;
    const data = error.response?.data;
    const reason = typeof data?.reason === "string" ? data.reason : "";
    const message =
      typeof data?.message === "string" && data.message
        ? data.message
        : status === 0
          ? "网络连接异常，请稍后重试"
          : "请求失败，请稍后重试";
    // 机构端登录失效：清理本地 token 并回到机构登录页
    if (status === 401 && getServiceToken()) {
      clearServiceToken();
      if (typeof window !== "undefined") {
        const { pathname, search } = window.location;
        if (
          pathname.startsWith("/institution") &&
          pathname !== "/institution/login"
        ) {
          const redirect = encodeURIComponent(pathname + search);
          window.location.href = `/institution/login?redirect=${redirect}`;
        }
      }
    }
    return Promise.reject(new ApiError(status, reason, message));
  }
);

/** 拼接后端静态资源地址（如 /static、/h5）。 */
export function apiAssetUrl(path: string): string {
  if (!path) return "";
  if (/^https?:\/\//i.test(path)) return path;
  if (!API_BASE_URL) return path;
  return `${API_BASE_URL}/${path.replace(/^\/+/, "")}`;
}

/** 拼接 H5 原始接口地址（如微信授权跳转，不走 protojson 客户端）。 */
export function h5ApiPath(path: string): string {
  if (/^https?:\/\//i.test(path)) return path;
  return `${API_BASE_URL}${path.startsWith("/") ? path : `/${path}`}`;
}

function send<T>(config: AxiosRequestConfig): Promise<T> {
  return axiosInstance.request(config).then(res => res.data as T);
}

/** 通用 HTTP 封装：生成客户端（protojson）与自定义接口共用。 */
export const http = {
  request: send,
  get<T>(url: string, config?: AxiosRequestConfig): Promise<T> {
    return send<T>({ ...config, url, method: "GET" });
  },
  post<T>(url: string, data?: unknown, config?: AxiosRequestConfig): Promise<T> {
    return send<T>({
      ...config,
      url,
      method: "POST",
      data,
      headers: {
        "Content-Type": "application/protojson",
        ...config?.headers
      }
    });
  }
};

/** 生成客户端统一的 protojson 请求处理器。 */
export function requestHandler({
  path,
  method,
  body
}: GeneratedRequest): Promise<unknown> {
  const headers: Record<string, string> = { Accept: "application/protojson" };
  if (body) {
    headers["Content-Type"] = "application/protojson";
  }

  return http.request({
    url: `/${path}`,
    method,
    data: body,
    headers
  });
}
