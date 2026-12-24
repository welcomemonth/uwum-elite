import { createAdminServiceClient } from '../../../shared/services/admin/v1'
import { createPublicLinkServiceClient } from '../../../shared/services/admin/v1'
import { createLotterySessionServiceClient } from '../../../shared/services/admin/v1'
import { createAudioReviewServiceClient } from '../../../shared/services/admin/v1'
import { createJudgeServiceClient } from '../../../shared/services/admin/v1'
import { createAddOnServiceServiceClient } from '../../../shared/services/admin/v1'
import { createEventGroupServiceClient } from '../../../shared/services/admin/v1'
import { createEventServiceClient } from '../../../shared/services/admin/v1'
import { createInstitutionAccountServiceClient } from '../../../shared/services/admin/v1'
import { createInstitutionAttributionServiceClient } from '../../../shared/services/admin/v1'
import { createInstitutionClaimServiceClient } from '../../../shared/services/admin/v1'
import { createInstitutionCommissionServiceClient } from '../../../shared/services/admin/v1'
import { createInstitutionPayoutAccountServiceClient } from '../../../shared/services/admin/v1'
import { createInstitutionRateServiceClient } from '../../../shared/services/admin/v1'
import { createInstitutionWithdrawalServiceClient } from '../../../shared/services/admin/v1'
import { createInstitutionServiceClient } from '../../../shared/services/admin/v1'
import { createMaterialServiceClient } from '../../../shared/services/admin/v1'
import { createMessageServiceClient } from '../../../shared/services/admin/v1'
import { createOrderServiceClient } from '../../../shared/services/admin/v1'
import { createPaymentServiceClient } from '../../../shared/services/admin/v1'
import { createPlayerServiceClient } from '../../../shared/services/admin/v1'
import { createRankingServiceClient } from '../../../shared/services/admin/v1'
import { createRefundTicketServiceClient } from '../../../shared/services/admin/v1'
import { createRegistrationServiceClient } from '../../../shared/services/admin/v1'
import { createSeasonServiceClient } from '../../../shared/services/admin/v1'
import { createSystemServiceClient } from '../../../shared/services/admin/v1'
import { createUserServiceClient } from '../../../shared/services/admin/v1'
import { createWaitlistServiceClient } from '../../../shared/services/admin/v1'
import { requestHandler } from './request'
import type { eventv1_EventGroup } from '../../../shared/services/admin/v1'

/** 后台管理端全部 Kratos 服务客户端（复用同一 cookie 鉴权与错误处理）。 */
export const services = {
  admin: createAdminServiceClient(requestHandler),
  publicLink: createPublicLinkServiceClient(requestHandler),
  audioReview: createAudioReviewServiceClient(requestHandler),
  judge: createJudgeServiceClient(requestHandler),
  lottery: createLotterySessionServiceClient(requestHandler),
  season: createSeasonServiceClient(requestHandler),
  event: createEventServiceClient(requestHandler),
  eventGroup: createEventGroupServiceClient(requestHandler),
  player: createPlayerServiceClient(requestHandler),
  registration: createRegistrationServiceClient(requestHandler),
  waitlist: createWaitlistServiceClient(requestHandler),
  addOn: createAddOnServiceServiceClient(requestHandler),
  order: createOrderServiceClient(requestHandler),
  payment: createPaymentServiceClient(requestHandler),
  refund: createRefundTicketServiceClient(requestHandler),
  material: createMaterialServiceClient(requestHandler),
  message: createMessageServiceClient(requestHandler),
  system: createSystemServiceClient(requestHandler),
  user: createUserServiceClient(requestHandler),
  ranking: createRankingServiceClient(requestHandler),
  institution: createInstitutionServiceClient(requestHandler),
  institutionAccount: createInstitutionAccountServiceClient(requestHandler),
  institutionAttribution: createInstitutionAttributionServiceClient(requestHandler),
  institutionClaim: createInstitutionClaimServiceClient(requestHandler),
  institutionCommission: createInstitutionCommissionServiceClient(requestHandler),
  institutionPayoutAccount: createInstitutionPayoutAccountServiceClient(requestHandler),
  institutionRate: createInstitutionRateServiceClient(requestHandler),
  institutionWithdrawal: createInstitutionWithdrawalServiceClient(requestHandler),
}

export type * from '../../../shared/services/admin/v1'

/** 创建赛事组别：服务端该接口 body 直接绑定 EventGroup（非外层请求包装）。 */
export async function createEventGroup(eventId: string, group: eventv1_EventGroup) {
  const result = await requestHandler({
    path: `v1/events/${eventId}/groups`,
    method: 'POST',
    body: JSON.stringify(group),
  })
  return result as eventv1_EventGroup
}
