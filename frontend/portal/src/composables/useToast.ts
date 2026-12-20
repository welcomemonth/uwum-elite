import { onBeforeUnmount, ref } from "vue";

/** 页面级轻提示（自动消失）。 */
export function useToast() {
  const toastMessage = ref("");
  let timer: number | undefined;

  function toast(message: string, duration = 2400) {
    toastMessage.value = message;
    if (timer) window.clearTimeout(timer);
    timer = window.setTimeout(() => {
      toastMessage.value = "";
    }, duration);
  }

  onBeforeUnmount(() => {
    if (timer) window.clearTimeout(timer);
  });

  return { toastMessage, toast };
}
