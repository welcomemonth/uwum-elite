<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { message } from 'ant-design-vue'
import { UserOutlined, LockOutlined } from '@ant-design/icons-vue'
import { useAuthStore } from '../../stores/auth'

const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const loading = ref(false)
const form = reactive({ username: '', password: '' })

async function submit() {
  loading.value = true
  try {
    await auth.login(form.username, form.password)
    message.success('登录成功')
    router.replace((route.query.redirect as string) || '/dashboard')
  } catch {
    // 错误提示由请求拦截器统一处理
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <main class="login-page">
    <section class="brand-pane">
      <div class="brand-row">
        <img src="/logo.svg" alt="" />
        <h1>优舞盟后台管理</h1>
      </div>
      <p class="slogan">赛事运营与报名管理控制台</p>
      <p class="foot">UWUM Admin Console</p>
    </section>
    <section class="form-pane">
      <div class="form-inner">
        <h2>欢迎使用</h2>
        <p class="subtitle">请使用管理员账号登录</p>
        <a-form layout="vertical" :model="form" @finish="submit">
          <a-form-item name="username" :rules="[{ required: true, message: '请输入用户名' }]">
            <a-input v-model:value="form.username" size="large" placeholder="用户名">
              <template #prefix><UserOutlined /></template>
            </a-input>
          </a-form-item>
          <a-form-item name="password" :rules="[{ required: true, message: '请输入密码' }]">
            <a-input-password v-model:value="form.password" size="large" placeholder="密码">
              <template #prefix><LockOutlined /></template>
            </a-input-password>
          </a-form-item>
          <a-button block size="large" type="primary" htmlType="submit" :loading="loading">登录</a-button>
        </a-form>
      </div>
    </section>
  </main>
</template>

<style scoped>
.login-page { min-height: 100vh; display: flex; background: #fff; }
.brand-pane {
  width: 63%;
  padding: 56px;
  box-sizing: border-box;
  color: #fff;
  background: #7624f4 url('/login-brand.svg') center / cover no-repeat;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
}
.brand-row { display: flex; align-items: center; gap: 12px; }
.brand-row img { width: 34px; height: 34px; border-radius: 8px; background: #fff; }
.brand-pane h1 { color: #fff; font-size: 20px; margin: 0; }
.brand-pane .slogan { color: rgba(255, 255, 255, 0.82); max-width: 360px; font-size: 24px; line-height: 1.5; }
.brand-pane .foot { color: rgba(255, 255, 255, 0.6); font-size: 12px; }
.form-pane { flex: 1; display: grid; place-items: center; padding: 48px 24px; }
.form-inner { width: 100%; max-width: 360px; }
.form-inner h2 { margin-bottom: 4px; font-size: 20px; }
.subtitle { color: #8c8c8c; margin-bottom: 32px; }
@media (max-width: 768px) {
  .login-page { flex-direction: column; }
  .brand-pane { width: auto; min-height: 96px; padding: 24px; background-image: none; }
  .brand-pane .slogan, .brand-pane .foot { display: none; }
}
</style>
