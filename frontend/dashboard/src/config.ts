/**
 * 站点地址配置统一由后端 configs/config.yaml 提供：
 * server.admin_base_url / server.public_base_url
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
  adminUrl: currentOrigin,
  /** 前端用户访问地址（官网、抽签页、音频核对页、机构登录 /institution 等） */
  frontendUrl: currentOrigin,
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
      }
      if (data.adminBaseUrl) appConfig.adminUrl = trimTrailingSlash(data.adminBaseUrl)
      if (data.publicBaseUrl) appConfig.frontendUrl = trimTrailingSlash(data.publicBaseUrl)
    } catch {
      // 接口异常时保持当前域名兜底
    }
    return appConfig
  })()
  return loading
}
