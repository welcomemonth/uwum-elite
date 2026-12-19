<script setup lang="ts">
import { useRouter } from 'vue-router'

defineOptions({ name: 'NotFound' })
const router = useRouter()
</script>

<template>
  <div class="h5-page center-page">
    <div class="empty-card">
      <div class="empty-code">404</div>
      <h1>页面走丢了</h1>
      <p>您访问的页面不存在，可能链接已失效或输入有误。</p>
      <button class="primary-btn" type="button" @click="router.replace('/')">
        返回首页
      </button>
    </div>
  </div>
</template>
