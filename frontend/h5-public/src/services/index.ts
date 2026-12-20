import { createAudioReviewServiceClient, createLotterySessionServiceClient } from '@proto/admin/v1'
import { requestHandler } from './request'

/** H5 端用到的 Kratos 服务客户端（与管理端共用同一份 proto 生成产物）。 */
export const services = {
  lottery: createLotterySessionServiceClient(requestHandler),
  audioReview: createAudioReviewServiceClient(requestHandler),
}

export type * from '@proto/admin/v1'
