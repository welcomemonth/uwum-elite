import { appConfig } from '../config'

/** 复制文本到剪贴板，兼容非安全上下文。 */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text)
      return true
    }
  } catch {
    // 回退到 execCommand
  }
  try {
    const textarea = document.createElement('textarea')
    textarea.value = text
    textarea.style.position = 'fixed'
    textarea.style.opacity = '0'
    document.body.appendChild(textarea)
    textarea.select()
    const ok = document.execCommand('copy')
    textarea.remove()
    return ok
  } catch {
    return false
  }
}

/**
 * 生成前端用户访问地址：抽签页 /lottery/{token}、音频核对页 /audio-review/{token}。
 * 统一使用前端域名，不随管理端当前页面域名变化。
 */
export function h5Url(kind: string | undefined, token: string | undefined) {
  if (!token) return ''
  const path =
    kind === 'audio_review'
      ? `/audio-review/${token}`
      : kind === 'judge_score'
        ? `/judge/${token}`
        : `/lottery/${token}`
  return `${appConfig.h5Url}${path}`
}
