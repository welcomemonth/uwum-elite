<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import {
  DashboardOutlined,
  TeamOutlined,
  LogoutOutlined,
} from '@ant-design/icons-vue'

const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const collapsed = ref(false)

const selectedKeys = computed(() => [route.path])
const menuItems = [
  { key: '/overview', label: '概览', icon: DashboardOutlined },
  { key: '/admins', label: '管理员', icon: TeamOutlined },
]

function navigate({ key }: { key: string }) {
  router.push(key)
}

function logout() {
  auth.currentUser = undefined
  router.push('/user/login')
}
</script>

<template>
  <a-layout class="admin-layout">
    <a-layout-sider
      v-model:collapsed="collapsed"
      collapsible
      class="sider"
      :width="208"
      :collapsed-width="48"
    >
      <RouterLink class="brand" to="/overview">
        <img src="/logo.svg" alt="" />
        <span v-if="!collapsed">Kratos Admin</span>
      </RouterLink>
      <a-menu
        mode="inline"
        :selectedKeys="selectedKeys"
        @click="navigate"
      >
        <a-menu-item v-for="item in menuItems" :key="item.key">
          <component :is="item.icon" />
          <span>{{ item.label }}</span>
        </a-menu-item>
      </a-menu>
      <div class="user-panel">
        <a-avatar :style="{ backgroundColor: '#7624F4' }">
          {{ (auth.currentUser?.name || auth.currentUser?.email || 'U')[0]?.toUpperCase() }}
        </a-avatar>
        <div v-if="!collapsed" class="user-copy">
          <strong>{{ auth.currentUser?.name || '管理员' }}</strong>
          <span>{{ auth.currentUser?.email }}</span>
        </div>
        <a-dropdown v-if="!collapsed">
          <LogoutOutlined class="logout-icon" />
          <template #overlay>
            <a-menu>
              <a-menu-item key="logout" @click="logout">
                <LogoutOutlined /> 退出登录
              </a-menu-item>
            </a-menu>
          </template>
        </a-dropdown>
      </div>
    </a-layout-sider>
    <a-layout>
      <a-layout-content class="content">
        <RouterView />
      </a-layout-content>
    </a-layout>
  </a-layout>
</template>

<style scoped>
.admin-layout { min-height: 100vh; }
.sider {
  background: #fff;
  border-inline-end: 1px solid #eaeaea;
  position: relative;
  overflow: hidden;
}
.brand {
  height: 48px;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 16px;
  color: #03080a;
  font-size: 16px;
  font-weight: 600;
  text-decoration: none;
  overflow: hidden;
  white-space: nowrap;
}
.brand img { width: 28px; height: 28px; flex: none; }
:deep(.ant-menu) { border-inline-end: 0; }
:deep(.ant-menu-item-selected) {
  background: rgba(118,36,244,.08) !important;
  color: #7624f4 !important;
}
.user-panel {
  position: absolute;
  left: 0;
  right: 0;
  bottom: 48px;
  min-height: 64px;
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 12px;
  border-top: 1px solid #eaeaea;
  background: #fff;
}
.user-copy { min-width: 0; display: flex; flex: 1; flex-direction: column; }
.user-copy strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.user-copy span { color: #6f7273; font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.logout-icon { color: #6f7273; cursor: pointer; }
.content { min-height: 280px; padding: 16px 24px 24px; background: #fdfdfd; }
</style>
