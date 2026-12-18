import { createAdminServiceClient } from './kratos/admin/v1'
import { requestHandler } from './request'

export const services = {
  admin: createAdminServiceClient(requestHandler),
}

export type * from './kratos/admin/v1'
