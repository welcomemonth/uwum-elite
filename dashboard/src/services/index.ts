import { createAdminServiceClient, createEventServiceClient, createSeasonServiceClient } from './admin/v1'
import { requestHandler } from './request'

export const services = {
  admin: createAdminServiceClient(requestHandler),
  season: createSeasonServiceClient(requestHandler),
  event: createEventServiceClient(requestHandler),
}

export type * from './admin/v1'
