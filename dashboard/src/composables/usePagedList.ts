import { computed, ref, type Ref } from 'vue'

export interface PageResult<T> {
  rows: T[]
  nextPageToken?: string
}

/**
 * 游标分页列表（pageToken / nextPageToken）。
 * 维护 token 栈以支持上一页 / 下一页，筛选变化时调用 reload() 重置。
 */
export function usePagedList<T>(fetcher: (pageToken?: string) => Promise<PageResult<T>>) {
  const rows = ref<T[]>([]) as Ref<T[]>
  const loading = ref(false)
  const tokens = ref<string[]>([''])
  const nextPageToken = ref<string | undefined>()

  async function load() {
    loading.value = true
    try {
      const token = tokens.value[tokens.value.length - 1]
      const result = await fetcher(token || undefined)
      rows.value = result.rows
      nextPageToken.value = result.nextPageToken || undefined
    } catch {
      rows.value = []
      nextPageToken.value = undefined
    } finally {
      loading.value = false
    }
  }

  async function reload() {
    tokens.value = ['']
    await load()
  }

  async function next() {
    if (!nextPageToken.value) return
    tokens.value = [...tokens.value, nextPageToken.value]
    await load()
  }

  async function prev() {
    if (tokens.value.length <= 1) return
    tokens.value = tokens.value.slice(0, -1)
    await load()
  }

  return {
    rows,
    loading,
    pageIndex: computed(() => tokens.value.length - 1),
    hasNext: computed(() => Boolean(nextPageToken.value)),
    hasPrev: computed(() => tokens.value.length > 1),
    load,
    reload,
    next,
    prev,
  }
}
