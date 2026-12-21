import { apiAssetUrl, http } from "@/services/request";

const WECHAT_JS_SDK_URL = "https://res.wx.qq.com/open/js/jweixin-1.6.0.js";

interface H5ShareConfig {
  title?: string;
  desc?: string;
  image?: string;
  appId?: string;
  timestamp?: number | string;
  nonceStr?: string;
  signature?: string;
  jsapiReady?: boolean;
}

declare global {
  interface Window {
    wx?: {
      config: (options: Record<string, unknown>) => void;
      ready: (callback: () => void) => void;
      error?: (callback: (res: unknown) => void) => void;
      updateAppMessageShareData?: (options: Record<string, unknown>) => void;
      updateTimelineShareData?: (options: Record<string, unknown>) => void;
    };
  }
}

function isWechatBrowser(): boolean {
  return /micromessenger/i.test(navigator.userAgent || "");
}

function loadScript(src: string): Promise<void> {
  return new Promise((resolve, reject) => {
    const existing = document.querySelector<HTMLScriptElement>(
      `script[src="${src}"]`
    );
    if (existing) {
      if (existing.dataset.loaded === "1") {
        resolve();
        return;
      }
      existing.addEventListener("load", () => resolve(), { once: true });
      existing.addEventListener(
        "error",
        () => reject(new Error("微信 JS-SDK 加载失败")),
        { once: true }
      );
      return;
    }
    const script = document.createElement("script");
    script.src = src;
    script.async = true;
    script.addEventListener(
      "load",
      () => {
        script.dataset.loaded = "1";
        resolve();
      },
      { once: true }
    );
    script.addEventListener(
      "error",
      () => reject(new Error("微信 JS-SDK 加载失败")),
      { once: true }
    );
    document.head.appendChild(script);
  });
}

function absoluteAssetUrl(path?: string): string {
  if (!path) return "";
  const resolved = apiAssetUrl(path);
  if (/^https?:\/\//i.test(resolved)) return resolved;
  return new URL(resolved, window.location.origin).href;
}

/**
 * 配置抽签/音频核对 H5 页面的微信分享卡片（标题、描述、缩略图）。
 * 后端未生成 JS-SDK 签名时静默跳过，不影响页面主流程。
 */
export async function setupWechatShare(token: string): Promise<void> {
  if (!token || !isWechatBrowser()) return;
  const link = window.location.href.split("#")[0];
  try {
    const config = await http.get<H5ShareConfig>(
      `/h5/public-links/${encodeURIComponent(token)}/share-config`,
      { params: { page_url: link } }
    );
    if (config.title) document.title = config.title;
    if (
      !config.jsapiReady ||
      !config.appId ||
      !config.timestamp ||
      !config.nonceStr ||
      !config.signature
    ) {
      return;
    }
    await loadScript(WECHAT_JS_SDK_URL);
    const wx = window.wx;
    if (!wx) return;
    const shareData = {
      title: config.title || document.title,
      desc: config.desc || "",
      link,
      imgUrl: absoluteAssetUrl(config.image)
    };
    wx.config({
      debug: false,
      appId: config.appId,
      timestamp: Number(config.timestamp),
      nonceStr: config.nonceStr,
      signature: config.signature,
      jsApiList: ["updateAppMessageShareData", "updateTimelineShareData"]
    });
    wx.ready(() => {
      wx.updateAppMessageShareData?.(shareData);
      wx.updateTimelineShareData?.({
        title: shareData.title,
        link: shareData.link,
        imgUrl: shareData.imgUrl
      });
    });
  } catch (error) {
    console.warn("[wechat-share] 配置分享卡片失败", error);
  }
}
