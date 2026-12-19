import { createAdminServiceClient, createSeasonServiceClient } from './admin/v1'
import { requestHandler } from './request'

export const services = {
  admin: createAdminServiceClient(requestHandler),
  season: createSeasonServiceClient(requestHandler),
}

export type * from './admin/v1'
