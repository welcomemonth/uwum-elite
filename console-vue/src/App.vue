<script setup lang="ts">
import {ref} from 'vue'
import {message} from 'ant-design-vue'

const count = ref(0)

function showMessage() {
  message.success(`当前计数为 ${count.value}`)
}
 </script>

<template>
  <main class="page">
    <a-card title="Ant Design Vue测试">
      <p>当前计数：{{ count }}</p>
      <a-space>
        <a-button type="primary" @click="count++">增加</a-button>
        <a-button @click="showMessage">
          显示提示
        </a-button>
      </a-space>
    </a-card>

  </main>

</template>

<style scoped>
.page {
  min-height: 100vh;
  padding: 32px;
  background: #f5f5f5;
}

.page :deep(.ant-card) {
  max-width: 480px;
  margin: 0 auto;
}
</style>