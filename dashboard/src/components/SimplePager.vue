<script setup lang="ts">
defineProps<{
  pageIndex: number
  hasPrev: boolean
  hasNext: boolean
  loading?: boolean
}>()

defineEmits<{
  (e: 'prev'): void
  (e: 'next'): void
}>()
</script>

<template>
  <div class="pager">
    <span class="pager-info">第 {{ pageIndex + 1 }} 页</span>
    <a-space>
      <a-button size="small" :disabled="!hasPrev || loading" @click="$emit('prev')">上一页</a-button>
      <a-button size="small" :disabled="!hasNext || loading" @click="$emit('next')">下一页</a-button>
    </a-space>
  </div>
</template>
