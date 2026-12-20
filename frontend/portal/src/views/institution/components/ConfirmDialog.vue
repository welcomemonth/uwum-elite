<script setup lang="ts">
withDefaults(
  defineProps<{
    open: boolean;
    title: string;
    message: string;
    confirmText?: string;
    cancelText?: string;
    danger?: boolean;
    loading?: boolean;
  }>(),
  {
    confirmText: "确认",
    cancelText: "取消",
    danger: false,
    loading: false
  }
);

defineEmits<{
  confirm: [];
  cancel: [];
}>();
</script>

<template>
  <div
    v-if="open"
    class="uw-modal-mask"
    @click.self="!loading && $emit('cancel')"
  >
    <div class="uw-modal-panel confirm-panel" role="dialog" aria-modal="true">
      <h3 class="confirm-title">{{ title }}</h3>
      <p class="confirm-message">{{ message }}</p>
      <div class="confirm-actions">
        <button
          type="button"
          class="uw-btn uw-btn--secondary"
          :disabled="loading"
          @click="$emit('cancel')"
        >
          {{ cancelText }}
        </button>
        <button
          type="button"
          class="uw-btn"
          :class="danger ? 'uw-btn--dark' : 'uw-btn--primary'"
          :disabled="loading"
          @click="$emit('confirm')"
        >
          {{ loading ? "处理中…" : confirmText }}
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.confirm-panel {
  max-width: 420px;
}

.confirm-title {
  margin: 0 0 8px;
  font-size: 20px;
  font-weight: 800;
  line-height: 1.3;
}

.confirm-message {
  margin: 0 0 20px;
  color: var(--uw-muted);
  font-size: 14px;
  line-height: 1.7;
  word-break: break-word;
}

.confirm-actions {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 10px;
}
</style>
