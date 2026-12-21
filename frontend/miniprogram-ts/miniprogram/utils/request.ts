import { API_BASE_URL, DEBUG, REQUEST_TIMEOUT } from "../config/env";
import { ApiError } from "./api-error";
import { unwrapResponse } from "./api-response";
import { readToken } from "./session";

export type HttpMethod = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

/** 生成客户端（protoc-gen-typescript-http）的统一请求入参。 */
export interface GeneratedRequest {
  path: string;
  method: string;
  body: string | null;
}

export interface RequestConfig {
  /** 是否携带 Authorization，默认 true。 */
  auth?: boolean;
  header?: Record<string, string>;
  timeout?: number;
}

type UnauthorizedHandler = () => void | Promise<void>;

let unauthorizedHandler: UnauthorizedHandler | null = null;

/**
 * 注册 401 的统一处理（例如清理登录态并重新静默登录）。
 * 返回 Promise 时，请求层会在其完成后自动重试一次原请求。
 */
export function setUnauthorizedHandler(handler: UnauthorizedHandler | null): void {
  unauthorizedHandler = handler;
}

/** 供 upload 等其他请求通道在检测到 401 时复用统一处理。 */
export function notifyUnauthorized(): void {
  void Promise.resolve(unauthorizedHandler?.()).catch(() => undefined);
}

function buildUrl(path: string): string {
  const normalized = path.replace(/^\/+/, "");
  return `${API_BASE_URL}/${normalized}`;
}

/**
 * 发送 protojson 请求：
 * - 自动拼接 API_BASE_URL，默认携带 Bearer token；
 * - 响应按 protojson 直接返回，不包装 data；
 * - 非 2xx 统一抛 ApiError（含 status / reason / message）。
 */
function send<T>(
  path: string,
  method: string,
  body?: string | null,
  config: RequestConfig = {},
): Promise<T> {
  const { auth = true, header = {}, timeout = REQUEST_TIMEOUT } = config;
  const token = readToken();
  const url = buildUrl(path);

  if (DEBUG) {
    console.log(`[request] → ${method} ${url}`, body ?? "");
  }

  return new Promise<T>((resolve, reject) => {
    wx.request({
      url,
      method: method as WechatMiniprogram.RequestOption["method"],
      data: body ?? undefined,
      timeout,
      header: {
        Accept: "application/protojson",
        ...(body !== null && body !== undefined
          ? { "Content-Type": "application/protojson" }
          : {}),
        ...(auth && token ? { Authorization: `Bearer ${token}` } : {}),
        ...header,
      },
      success(response) {
        if (DEBUG) {
          console.log(
            `[request] ← ${method} ${url} (HTTP ${response.statusCode})`,
            response.data,
          );
        }
        try {
          resolve(unwrapResponse<T>(response.data, response.statusCode));
        } catch (error) {
          reject(error);
        }
      },
      fail(error) {
        if (DEBUG) {
          console.error(`[request] ✕ ${method} ${url} 未收到响应`, error);
        }
        reject(new ApiError(0, "", error.errMsg || "网络异常，请稍后重试", -1));
      },
    });
  });
}

/**
 * 统一请求入口：401 时先走统一的重新登录处理，成功后自动重试一次。
 */
export function requestProto<T>(
  path: string,
  method: string,
  body?: string | null,
  config: RequestConfig = {},
): Promise<T> {
  return send<T>(path, method, body, config).catch((error: unknown) => {
    if (
      error instanceof ApiError &&
      error.status === 401 &&
      config.auth !== false &&
      unauthorizedHandler
    ) {
      return Promise.resolve(unauthorizedHandler()).then(() =>
        send<T>(path, method, body, config),
      );
    }
    throw error;
  });
}

/** 生成客户端统一的 protojson 请求处理器。 */
export function requestHandler(request: GeneratedRequest): Promise<unknown> {
  return requestProto(request.path, request.method, request.body);
}

/** 自定义原始路由的 JSON 请求（multipart 上传以外的资料/扩展接口）。 */
export function requestJson<T>(
  path: string,
  method: HttpMethod,
  data?: Record<string, unknown>,
  config?: RequestConfig,
): Promise<T> {
  const body = data === undefined ? null : JSON.stringify(data);
  return requestProto<T>(path, method, body, config);
}
