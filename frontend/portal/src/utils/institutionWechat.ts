import { http } from "@/services/request";

/** 机构端微信公众号授权回跳错误码中文文案。 */
const WECHAT_ERROR_MESSAGES: Record<string, string> = {
  state_invalid: "微信授权已失效，请重新发起",
  not_configured: "微信公众号授权尚未配置，请联系赛事组委会",
  oauth_failed: "微信授权失败，请重试",
  wechat_not_bound: "该微信尚未绑定机构账号，请先使用手机号密码登录后在机构概览中绑定微信",
  account_unavailable: "机构账号或所属机构状态异常，请稍后重试",
  login_failed: "微信登录失败，请重试",
  ticket_invalid: "微信登录已过期，请重新发起微信登录",
  already_bound: "该微信已绑定其他机构账号",
  bind_failed: "绑定微信失败，请稍后重试",
  authorize_failed: "保存微信授权失败，请稍后重试"
};

export function wechatErrorMessage(code: string): string {
  return WECHAT_ERROR_MESSAGES[code] || "微信授权失败，请重试";
}

/** 当前是否运行在微信内置浏览器中。 */
export function isWechatBrowser(): boolean {
  return (
    typeof navigator !== "undefined" &&
    /MicroMessenger/i.test(navigator.userAgent)
  );
}

export interface WechatFlowStatus {
  status: "pending" | "success" | "error" | "expired";
  purpose?: string;
  ticket?: string;
  error?: string;
}

/** 轮询二维码授权流程结果（公开接口）。 */
export function pollWechatFlow(state: string): Promise<WechatFlowStatus> {
  return http.get<WechatFlowStatus>(
    `/h5/institution/wechat/poll?state=${encodeURIComponent(state)}`
  );
}
