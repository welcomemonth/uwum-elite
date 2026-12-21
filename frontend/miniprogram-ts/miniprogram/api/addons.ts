import { services } from "../services/index";
import type { AddOnOption } from "../types/models";
import { toNumber } from "../utils/format";

/**
 * 增值服务（全站统一目录，不关联赛事）。
 * 对应接口：GET /v1/miniapp/add-ons（仅返回启用项）。
 */
export async function listAddOns(): Promise<AddOnOption[]> {
  const data = await services.miniapp.ListAddOns({});
  return (data.list ?? [])
    .filter((item) => item.enabled !== false)
    .map((item) => ({
      id: item.id ?? "",
      name: item.name ?? "",
      price: toNumber(item.price),
      summary: item.summary ?? "",
      detail: item.detail ?? "",
      enabled: item.enabled ?? true,
    }));
}
