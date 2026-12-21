import { ApiError } from "./api-error";

interface KratosErrorBody {
  code?: number;
  reason?: string;
  message?: string;
}

/** 微信返回的响应体可能是对象或 JSON 字符串，统一转成对象。 */
export function parseResponseBody(payload: unknown): unknown {
  if (typeof payload !== "string") {
    return payload;
  }
  const text = payload.trim();
  if (!text) {
    return undefined;
  }
  try {
    return JSON.parse(text);
  } catch {
    return payload;
  }
}

/** 将 Kratos 错误响应体解析为统一 ApiError。 */
export function toApiError(payload: unknown, status: number): ApiError {
  const body =
    payload && typeof payload === "object" ? (payload as KratosErrorBody) : {};
  const reason = typeof body.reason === "string" ? body.reason : "";
  const message =
    typeof body.message === "string" && body.message
      ? body.message
      : status === 0
        ? "网络连接异常，请稍后重试"
        : `请求失败（HTTP ${status}）`;
  return new ApiError(status, reason, message);
}

/**
 * 解包 protojson 响应：
 * 2xx 直接返回响应 JSON；非 2xx 按 Kratos 错误结构抛 ApiError。
 */
export function unwrapResponse<T>(payload: unknown, status: number): T {
  const body = parseResponseBody(payload);
  if (status >= 200 && status < 300) {
    return (body ?? {}) as T;
  }
  throw toApiError(body, status);
}
