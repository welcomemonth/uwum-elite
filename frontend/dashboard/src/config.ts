/**
 * 站点地址配置统一由后端 configs/config.yaml 提供：
 * server.dashboard_base_url / institution_base_url / h5_base_url / website_base_url
 * （未配置时后端回退 admin_base_url / public_base_url）。
 *
 * 管理端启动时通过公开接口 GET /v1/site-config 读取，运行期无需重新构建前端。
 * 未取到时以当前访问域名兜底。
 */
function trimTrailingSlash(value: string) {
  return value.replace(/\/+$/, '')
}

const currentOrigin = typeof window !== 'undefined' ? window.location.origin : ''

export const appConfig = {
  /** 管理端地址（后台管理页面所在域名） */
  dashboardUrl: currentOrigin,
  /** 机构端地址 */
  institutionUrl: currentOrigin,
  /** 公共 H5 地址（抽签页、音频核对页） */
  h5Url: currentOrigin,
  /** 官网地址 */
  websiteUrl: currentOrigin,
}

let loading: Promise<typeof appConfig> | undefined

export function loadSiteConfig(): Promise<typeof appConfig> {
  if (loading) return loading
  loading = (async () => {
    try {
      const response = await fetch('/v1/site-config', {
        headers: { Accept: 'application/protojson' },
        credentials: 'same-origin',
      })
      if (!response.ok) return appConfig
      const data = (await response.json()) as {
        adminBaseUrl?: string
        publicBaseUrl?: string
        dashboardBaseUrl?: string
        institutionBaseUrl?: string
        h5BaseUrl?: string
        websiteBaseUrl?: string
      }
      const fallbackAdmin = trimTrailingSlash(data.adminBaseUrl || '')
      const fallbackPublic = trimTrailingSlash(data.publicBaseUrl || '')
      if (data.dashboardBaseUrl || fallbackAdmin) appConfig.dashboardUrl = trimTrailingSlash(data.dashboardBaseUrl || fallbackAdmin)
      if (data.institutionBaseUrl || fallbackPublic) appConfig.institutionUrl = trimTrailingSlash(data.institutionBaseUrl || fallbackPublic)
      if (data.h5BaseUrl || fallbackPublic) appConfig.h5Url = trimTrailingSlash(data.h5BaseUrl || fallbackPublic)
      if (data.websiteBaseUrl || fallbackPublic) appConfig.websiteUrl = trimTrailingSlash(data.websiteBaseUrl || fallbackPublic)
    } catch {
      // 接口异常时保持当前域名兜底
    }
    return appConfig
  })()
  return loading
}
