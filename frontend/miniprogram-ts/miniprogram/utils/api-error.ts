/** 后端接口错误（Kratos protojson 错误响应：{ code, reason, message, metadata }）。 */
export class ApiError extends Error {
  /** HTTP 状态码；网络失败时为 0。 */
  readonly status: number;
  /** 后端稳定错误标识（reason），例如 EVENT_GROUP_FULL。 */
  readonly reason: string;
  /** 兼容旧代码的字段，等同于 HTTP 状态码；网络失败时为 -1。 */
  readonly code: number;

  constructor(status: number, reason: string, message: string, code = status) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.reason = reason;
    this.code = code;
  }
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError;
}
