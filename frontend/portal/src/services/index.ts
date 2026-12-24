import {
  createAudioReviewServiceClient,
  createInstitutionAccountServiceClient,
  createInstitutionAttributionServiceClient,
  createInstitutionBalanceServiceClient,
  createInstitutionClaimServiceClient,
  createInstitutionCommissionServiceClient,
  createInstitutionPayoutAccountServiceClient,
  createInstitutionServiceClient,
  createInstitutionWithdrawalServiceClient,
  createJudgeServiceClient,
  createLotterySessionServiceClient
} from "@proto/admin/v1";
import { requestHandler } from "./request";

/** 门户端用到的 Kratos 服务客户端（与管理端共用同一份 proto 生成产物）。 */
export const services = {
  institution: createInstitutionServiceClient(requestHandler),
  institutionAccount: createInstitutionAccountServiceClient(requestHandler),
  institutionAttribution: createInstitutionAttributionServiceClient(
    requestHandler
  ),
  institutionBalance: createInstitutionBalanceServiceClient(requestHandler),
  institutionClaim: createInstitutionClaimServiceClient(requestHandler),
  institutionCommission: createInstitutionCommissionServiceClient(
    requestHandler
  ),
  institutionPayoutAccount: createInstitutionPayoutAccountServiceClient(
    requestHandler
  ),
  institutionWithdrawal: createInstitutionWithdrawalServiceClient(
    requestHandler
  ),
  lottery: createLotterySessionServiceClient(requestHandler),
  audioReview: createAudioReviewServiceClient(requestHandler),
  judge: createJudgeServiceClient(requestHandler)
};

export * from "./request";
export * from "./h5";
export type * from "@proto/admin/v1";
