<script setup lang="ts">
defineProps<{
  title: string;
  subtitle?: string;
  kicker?: string;
}>();
</script>

<template>
  <header class="page-head">
    <div class="page-head-main">
      <p class="uw-kicker">{{ kicker || "INSTITUTION" }}</p>
      <h1>{{ title }}</h1>
      <p v-if="subtitle" class="page-head-sub">{{ subtitle }}</p>
    </div>
    <div v-if="$slots.actions" class="page-head-actions">
      <slot name="actions" />
    </div>
  </header>
</template>

<style scoped>
.page-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-end;
  justify-content: space-between;
  gap: 12px 20px;
  margin-bottom: 20px;
}

.page-head-main {
  min-width: 0;
}

.page-head h1 {
  margin: 4px 0 6px;
  font-size: 24px;
  font-weight: 800;
  line-height: 1.25;
}

@media (min-width: 768px) {
  .page-head h1 {
    font-size: 28px;
  }
}

.page-head-sub {
  margin: 0;
  color: var(--uw-muted);
  font-size: 14px;
  line-height: 1.6;
}

.page-head-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
</style>
