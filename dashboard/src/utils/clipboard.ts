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

/** 生成免登录 H5 完整访问地址（按链接类型区分路径）。 */
export function h5Url(kind: string | undefined, token: string | undefined, fallbackPath?: string) {
  if (!token) return ''
  if (fallbackPath) {
    return `${window.location.origin}${fallbackPath.startsWith('/') ? fallbackPath : `/${fallbackPath}`}`
  }
  const path = kind === 'audio_review' ? `/h5/audio-review/${token}` : `/h5/lottery/${token}`
  return `${window.location.origin}${path}`
}
