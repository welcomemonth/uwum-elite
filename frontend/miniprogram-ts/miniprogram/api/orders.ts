import { services } from "../services/index";
import type {
  CancelOrderResult,
  OrderStatusResult,
  PrepayResult,
  WxPayParams,
} from "../types/models";
import { nullableString, toNumber } from "../utils/format";

/** 支付预下单（POST /v1/miniapp/orders/{order_id}/prepay）。 */
export async function prepayOrder(orderId: string, requestId = ""): Promise<PrepayResult> {
  const res = await services.miniappAccount.PrepayMyOrder({ orderId, requestId });
  const payParams = res.payParams;
  const params: WxPayParams = {
    timeStamp: payParams?.timeStamp ?? "",
    nonceStr: payParams?.nonceStr ?? "",
    package: payParams?.package ?? "",
    signType: payParams?.signType || "RSA",
    paySign: payParams?.paySign ?? "",
  };
  return {
    order_id: res.orderId ?? orderId,
    order_no: res.orderNo ?? "",
    pay_params: params,
  };
}

/** 用户主动取消待支付订单（POST /v1/miniapp/orders/{id}/cancel）。 */
export async function cancelOrder(
  orderId: string,
  reason: "user_cancel" | "pay_failed" = "user_cancel",
): Promise<CancelOrderResult> {
  const res = await services.miniappAccount.CancelMyOrder({
    id: orderId,
    cancelReason: reason,
  });
  return {
    order_id: res.orderId ?? orderId,
    order_no: res.orderNo ?? "",
    status: "canceled",
    cancel_reason: (res.cancelReason || reason) as CancelOrderResult["cancel_reason"],
    canceled_at: res.canceledAt ?? "",
  };
}

/** 查询订单状态（GET /v1/miniapp/orders/{id}）。 */
export async function getOrderStatus(orderId: string): Promise<OrderStatusResult> {
  const res = await services.miniappAccount.GetMyOrder({ id: orderId });
  return {
    order_id: res.orderId ?? orderId,
    order_no: res.orderNo ?? "",
    status: (res.status ?? "pending_payment") as OrderStatusResult["status"],
    amount: toNumber(res.amount),
    paid_at: nullableString(res.paidAt),
    registration_id: res.registrationId ?? "",
  };
}

/**
 * 本地联调专用：后端开启模拟支付回调（WECHAT_PAY_MOCK=1 或 APP_ENV=dev）时，
 * 由服务端按订单金额完成入账。仅 develop 环境调用；生产环境不会走到这里。
 */
export async function mockNotifyPayment(orderId: string): Promise<void> {
  await services.miniappAccount.MockNotifyMyOrder({ orderId });
}
