import { createAdminServiceClient } from './admin/v1'
import { createPublicLinkServiceClient } from './admin/v1'
import { createLotterySessionServiceClient } from './admin/v1'
import { createAudioReviewServiceClient } from './admin/v1'
import { createAddOnServiceServiceClient } from './admin/v1'
import { createEventGroupServiceClient } from './admin/v1'
import { createEventServiceClient } from './admin/v1'
import { createInstitutionAccountServiceClient } from './admin/v1'
import { createInstitutionAttributionServiceClient } from './admin/v1'
import { createInstitutionClaimServiceClient } from './admin/v1'
import { createInstitutionCommissionServiceClient } from './admin/v1'
import { createInstitutionPayoutAccountServiceClient } from './admin/v1'
import { createInstitutionRateServiceClient } from './admin/v1'
import { createInstitutionServiceClient } from './admin/v1'
import { createMaterialServiceClient } from './admin/v1'
import { createMessageServiceClient } from './admin/v1'
import { createOrderServiceClient } from './admin/v1'
import { createPaymentServiceClient } from './admin/v1'
import { createPlayerServiceClient } from './admin/v1'
import { createRankingServiceClient } from './admin/v1'
import { createRefundTicketServiceClient } from './admin/v1'
import { createRegistrationServiceClient } from './admin/v1'
import { createSeasonServiceClient } from './admin/v1'
import { createSystemServiceClient } from './admin/v1'
import { createUserServiceClient } from './admin/v1'
import { createWaitlistServiceClient } from './admin/v1'
import { requestHandler } from './request'
import type { eventv1_EventGroup } from './admin/v1'

/** 后台管理端全部 Kratos 服务客户端（复用同一 cookie 鉴权与错误处理）。 */
export const services = {
  admin: createAdminServiceClient(requestHandler),
  publicLink: createPublicLinkServiceClient(requestHandler),
  audioReview: createAudioReviewServiceClient(requestHandler),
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
}

export type * from './admin/v1'

/** 创建赛事组别：服务端该接口 body 直接绑定 EventGroup（非外层请求包装）。 */
export async function createEventGroup(eventId: string, group: eventv1_EventGroup) {
  const result = await requestHandler({
    path: `v1/events/${eventId}/groups`,
    method: 'POST',
    body: JSON.stringify(group),
  })
  return result as eventv1_EventGroup
}
