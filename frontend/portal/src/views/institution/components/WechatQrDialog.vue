<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from "vue";
import QRCode from "qrcode";
import { pollWechatFlow, type WechatFlowStatus } from "@/utils/institutionWechat";

const props = defineProps<{
  open: boolean;
  title: string;
  description?: string;
  authorizeUrl: string;
  flowId: string;
}>();

const emit = defineEmits<{
  success: [payload: WechatFlowStatus];
  error: [code: string];
  cancel: [];
}>();

const qrDataUrl = ref("");
const generating = ref(false);
const qrError = ref("");
let pollTimer: number | undefined;
let polling = false;

function stopPolling() {
  if (pollTimer) {
    window.clearInterval(pollTimer);
    pollTimer = undefined;
  }
}

async function pollOnce() {
  if (!props.open || !props.flowId || polling) return;
  polling = true;
  try {
    const res = await pollWechatFlow(props.flowId);
    if (!props.open) return;
    if (res.status === "success") {
      stopPolling();
      emit("success", res);
    } else if (res.status === "error") {
      stopPolling();
      emit("error", res.error || "oauth_failed");
    } else if (res.status === "expired") {
      stopPolling();
      emit("error", "state_invalid");
    }
  } catch {
    // 网络抖动忽略，下一轮继续轮询
  } finally {
    polling = false;
  }
}

async function prepareQr() {
  qrError.value = "";
  qrDataUrl.value = "";
  if (!props.open || !props.authorizeUrl) return;
  generating.value = true;
  try {
    qrDataUrl.value = await QRCode.toDataURL(props.authorizeUrl, {
      width: 240,
      margin: 1,
      errorCorrectionLevel: "M"
    });
  } catch {
    qrError.value = "二维码生成失败，请取消后重试";
  } finally {
    generating.value = false;
  }
}

watch(
  () => [props.open, props.authorizeUrl, props.flowId] as const,
  ([open]) => {
    stopPolling();
    if (!open) return;
    prepareQr();
    if (props.flowId) {
      pollTimer = window.setInterval(pollOnce, 1500);
    }
  },
  { immediate: true }
);

onBeforeUnmount(stopPolling);
</script>

<template>
  <div
    v-if="open"
    class="uw-modal-mask qr-mask"
    @click.self="$emit('cancel')"
  >
    <div class="uw-modal-panel qr-panel" role="dialog" aria-modal="true">
      <h3 class="qr-title">{{ title }}</h3>
      <p class="qr-desc">
        {{ description || "请使用微信扫一扫，在手机上完成授权" }}
      </p>

      <div class="qr-box">
        <div v-if="generating" class="uw-spinner" />
        <img
          v-else-if="qrDataUrl"
          :src="qrDataUrl"
          alt="微信授权二维码"
          class="qr-img"
        />
        <p v-else class="qr-error">{{ qrError || "二维码生成失败" }}</p>
      </div>

      <p class="qr-status">
        <span class="qr-dot" aria-hidden="true" />
        等待微信扫码授权…
      </p>
      <p class="uw-hint qr-hint">
        请使用微信「扫一扫」扫描二维码，并在手机上点击「允许」完成授权。授权成功后本页面会自动继续。
      </p>

      <button
        type="button"
        class="uw-btn uw-btn--secondary uw-btn--block"
        @click="$emit('cancel')"
      >
        取消
      </button>
    </div>
  </div>
</template>

<style scoped>
.qr-mask {
  z-index: 2500;
}

.qr-panel {
  max-width: 380px;
  text-align: center;
}

.qr-title {
  margin: 0 0 6px;
  font-size: 20px;
  font-weight: 800;
  line-height: 1.3;
}

.qr-desc {
  margin: 0 0 16px;
  color: var(--uw-muted);
  font-size: 14px;
  line-height: 1.6;
}

.qr-box {
  display: grid;
  place-items: center;
  width: 240px;
  height: 240px;
  margin: 0 auto 14px;
  padding: 8px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-white);
}

.qr-img {
  display: block;
  width: 100%;
  height: 100%;
}

.qr-error {
  margin: 0;
  color: var(--uw-purple);
  font-size: 13px;
  font-weight: 600;
  line-height: 1.5;
}

.qr-status {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin: 0 0 8px;
  font-size: 14px;
  font-weight: 700;
}

.qr-dot {
  width: 10px;
  height: 10px;
  border: 2px solid var(--uw-ink);
  background: var(--uw-yellow);
  animation: qr-blink 1.2s ease-in-out infinite;
}

@keyframes qr-blink {
  0%,
  100% {
    opacity: 1;
  }

  50% {
    opacity: 0.25;
  }
}

.qr-hint {
  margin: 0 0 16px;
}
</style>
