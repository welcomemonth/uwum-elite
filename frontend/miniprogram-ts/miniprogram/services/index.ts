import {
  createMiniappAccountServiceClient,
  createMiniappRegistrationServiceClient,
  createMiniappServiceClient,
} from "../shared/services/miniapp/v1/index";
import {
  createRankingServiceClient,
  createSystemServiceClient,
  createUserServiceClient,
} from "../shared/services/admin/v1/index";
import { requestHandler } from "../utils/request";

/**
 * 小程序端用到的 Kratos 服务客户端（直接复用 frontend/shared 下的 proto 生成产物，
 * 通过 scripts/sync-shared-client.mjs 同步到 miniprogram/shared）。
 */
export const services = {
  miniapp: createMiniappServiceClient(requestHandler),
  miniappAccount: createMiniappAccountServiceClient(requestHandler),
  miniappRegistration: createMiniappRegistrationServiceClient(requestHandler),
  user: createUserServiceClient(requestHandler),
  system: createSystemServiceClient(requestHandler),
  ranking: createRankingServiceClient(requestHandler),
};
