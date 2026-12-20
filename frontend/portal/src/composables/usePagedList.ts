import { ref, type Ref } from "vue";
import { ApiError } from "@/services";

export interface PagedResult<T> {
  items: T[];
  nextToken?: string;
}

/** 将未知异常转为可展示文案。 */
export function errorTextOf(
  error: unknown,
  fallback = "操作失败，请稍后重试"
): string {
  if (error instanceof ApiError) return error.message || fallback;
  return fallback;
}

/** AIP 分页列表通用状态：首屏加载、加载更多与错误处理。 */
export function usePagedList<T>(
  fetcher: (pageToken?: string) => Promise<PagedResult<T>>
) {
  const rows = ref<T[]>([]) as Ref<T[]>;
  const loading = ref(false);
  const loadingMore = ref(false);
  const error = ref("");
  const nextToken = ref<string | undefined>(undefined);

  async function reload() {
    loading.value = true;
    error.value = "";
    try {
      const res = await fetcher(undefined);
      rows.value = res.items;
      nextToken.value = res.nextToken || undefined;
    } catch (e) {
      rows.value = [];
      nextToken.value = undefined;
      error.value = errorTextOf(e, "加载失败，请稍后重试");
    } finally {
      loading.value = false;
    }
  }

  async function loadMore() {
    if (!nextToken.value || loadingMore.value) return;
    loadingMore.value = true;
    error.value = "";
    try {
      const res = await fetcher(nextToken.value);
      rows.value = [...rows.value, ...res.items];
      nextToken.value = res.nextToken || undefined;
    } catch (e) {
      error.value = errorTextOf(e, "加载更多失败，请稍后重试");
    } finally {
      loadingMore.value = false;
    }
  }

  return {
    rows,
    loading,
    loadingMore,
    error,
    nextToken,
    reload,
    loadMore
  };
}
