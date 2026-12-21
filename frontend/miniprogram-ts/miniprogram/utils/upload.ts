import { API_BASE_URL, REQUEST_TIMEOUT } from "../config/env";
import { ApiError } from "./api-error";
import { parseResponseBody, unwrapResponse } from "./api-response";
import { notifyUnauthorized } from "./request";
import { readToken } from "./session";

export interface UploadConfig {
  /** 接口路径，例如 /v1/miniapp/registrations/{id}/materials/photo */
  path: string;
  /** wx.chooseMedia / chooseMessageFile 返回的本地临时路径 */
  filePath: string;
  /** multipart 字段名，默认 file */
  name?: string;
  /** 附加表单字段（值会被微信转成字符串） */
  formData?: Record<string, string | number | boolean>;
  /** 是否携带 Authorization，默认 true */
  auth?: boolean;
  header?: Record<string, string>;
  timeout?: number;
}

/**
 * 文件上传：与 utils/request 一致地拼接 baseURL、携带 token、按 protojson 解析响应、抛 ApiError。
 */
export function uploadFile<T>(config: UploadConfig): Promise<T> {
  const token = readToken();

  return new Promise<T>((resolve, reject) => {
    wx.uploadFile({
      url: `${API_BASE_URL}${config.path.startsWith("/") ? "" : "/"}${config.path}`,
      filePath: config.filePath,
      name: config.name ?? "file",
      formData: config.formData,
      timeout: config.timeout ?? REQUEST_TIMEOUT,
      header: {
        Accept: "application/protojson",
        ...(config.auth !== false && token ? { Authorization: `Bearer ${token}` } : {}),
        ...config.header,
      },
      success(response) {
        const payload = parseResponseBody(response.data);
        try {
          resolve(unwrapResponse<T>(payload, response.statusCode));
        } catch (error) {
          if (error instanceof ApiError && error.status === 401) {
            notifyUnauthorized();
          }
          reject(error);
        }
      },
      fail(error) {
        reject(new ApiError(0, "", error.errMsg || "上传失败，请稍后重试", -1));
      },
    });
  });
}
