import { getOrderStatus } from "../api/orders";
import type { OrderStatusResult } from "../types/models";
import { isApiError } from "./api-error";

const STORAGE_KEY = "dance_elite_pending_order";

interface PendingOrder {
  orderId: string;
  createdAt: number;
}

function read(): PendingOrder | null {
  try {
    const value = wx.getStorageSync(STORAGE_KEY) as PendingOrder | "";
    if (!value || typeof value.orderId !== "string" || !value.orderId) {
      return null;
    }
    return value;
  } catch {
    return null;
  }
}

/** 记住最近一次提交报名产生的待支付订单，供重进「我的报名」时查单兜底。 */
export function savePendingOrder(orderId: string): void {
  if (!orderId) {
    return;
  }
  try {
    wx.setStorageSync(STORAGE_KEY, { orderId, createdAt: Date.now() });
  } catch {
    // 存储失败不影响主流程。
  }
}

export function clearPendingOrder(orderId?: string): void {
  try {
    const current = read();
    if (orderId && current && current.orderId !== orderId) {
      return;
    }
    wx.removeStorageSync(STORAGE_KEY);
  } catch {
    // 忽略存储异常。
  }
}

/**
 * 重进「我的报名」时查询遗留待支付订单：
 * - paid/refunding/refunded/canceled：清掉本地记录；
 * - pending_payment：继续保留，等 15 分钟服务端回收；
 * - 404：订单已不存在，清掉。
 * 返回查询结果（未登录/无记录时 null）。
 */
export async function reconcilePendingOrder(): Promise<OrderStatusResult | null> {
  const pending = read();
  if (!pending) {
    return null;
  }
  try {
    const status = await getOrderStatus(pending.orderId);
    if (status.status !== "pending_payment") {
      clearPendingOrder(pending.orderId);
    }
    return status;
  } catch (error) {
    if (isApiError(error) && (error.status === 404 || error.reason === "ORDER_NOT_FOUND")) {
      clearPendingOrder(pending.orderId);
    }
    return null;
  }
}
