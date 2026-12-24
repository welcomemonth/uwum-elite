<script setup lang="ts">
import { computed, ref, watch, type Component } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useAuthStore } from '../stores/auth'
import {
  AppstoreOutlined,
  BankOutlined,
  DashboardOutlined,
  LogoutOutlined,
  MenuFoldOutlined,
  MenuUnfoldOutlined,
  ReadOutlined,
  SettingOutlined,
  ShoppingCartOutlined,
  TrophyOutlined,
  UsergroupAddOutlined,
  UserOutlined,
} from '@ant-design/icons-vue'

type MenuItem = {
  path: string
  label: string
  adminOnly?: boolean
  superAdminOnly?: boolean
}

type MenuGroup = {
  key: string
  label: string
  icon: Component
  adminOnly?: boolean
  items: MenuItem[]
}

const router = useRouter()
const route = useRoute()
const auth = useAuthStore()
const collapsed = ref(false)

const menuGroups: MenuGroup[] = [
  {
    key: 'events',
    label: '赛事管理',
    icon: TrophyOutlined,
    items: [
      { path: '/events', label: '赛事列表' },
      { path: '/lottery', label: '赛事抽签' },
      { path: '/audio-review', label: '音频核对' },
      { path: '/judge-scoring', label: '评委评分' },
      { path: '/public-links', label: '公开链接' },
    ],
  },
  {
    key: 'orders',
    label: '订单中心',
    icon: ShoppingCartOutlined,
    items: [
      { path: '/orders', label: '订单管理' },
      { path: '/registrations', label: '报名管理' },
      { path: '/refunds', label: '退款工单' },
    ],
  },
  {
    key: 'operation',
    label: '报名运营',
    icon: AppstoreOutlined,
    items: [
      { path: '/waitlists', label: '候补管理' },
      { path: '/materials', label: '资料催收' },
      { path: '/addons', label: '增值服务' },
      { path: '/messages', label: '消息通知' },
    ],
  },
  {
    key: 'institution',
    label: '机构管理',
    icon: BankOutlined,
    adminOnly: true,
    items: [
      { path: '/institutions', label: '机构列表' },
      { path: '/institution-accounts', label: '机构账号' },
      { path: '/institution-claims', label: '认领审核' },
      { path: '/institution-attributions', label: '机构归属' },
      { path: '/institution-rates', label: '赛事返点比例' },
      { path: '/institution-commissions', label: '佣金明细' },
      { path: '/payout-accounts', label: '收款账户核验' },
      { path: '/institution-withdrawals', label: '提现审核' },
    ],
  },
  {
    key: 'ranking',
    label: '榜单中心',
    icon: UsergroupAddOutlined,
    items: [
      { path: '/seasons', label: '赛季管理' },
      { path: '/boards', label: '积分与榜单' },
      { path: '/scores', label: '成绩管理' },
      { path: '/qualifications', label: '晋级管理' },
      { path: '/institution-ranking', label: '机构年度榜' },
      { path: '/prizes', label: '奖金管理' },
    ],
  },
  {
    key: 'content',
    label: '用户与内容',
    icon: ReadOutlined,
    items: [
      { path: '/players', label: '选手管理' },
      { path: '/users', label: '用户管理' },
      { path: '/contents', label: '内容管理' },
      { path: '/cs-tickets', label: '客服工单' },
    ],
  },
  {
    key: 'system',
    label: '系统管理',
    icon: SettingOutlined,
    items: [
      { path: '/admins', label: '账号与权限', adminOnly: true, superAdminOnly: true },
      { path: '/logs', label: '操作日志', adminOnly: true },
    ],
  },
]

const visibleGroups = computed(() =>
  menuGroups
    .filter((group) => (!group.adminOnly || auth.isAdmin))
    .map((group) => ({
      ...group,
      items: group.items.filter(
        (item) =>
          (!item.adminOnly || auth.isAdmin) &&
          (!item.superAdminOnly || auth.isSuperAdmin),
      ),
    }))
    .filter((group) => group.items.length > 0),
)

function groupKeyForPath(path: string): string | undefined {
  return menuGroups.find((group) =>
    group.items.some(
      (item) => path === item.path || path.startsWith(`${item.path}/`),
    ),
  )?.key
}

const currentMenuPath = () => String(route.meta.activeMenu || route.path)
// 默认只展开当前页面所在分组，避免刷新后全部菜单展开
const openKeys = ref<string[]>(
  (() => {
    const key = groupKeyForPath(currentMenuPath())
    return key ? [key] : []
  })(),
)
watch(currentMenuPath, (path) => {
  const key = groupKeyForPath(path)
  if (key && !openKeys.value.includes(key)) {
    openKeys.value = [...openKeys.value, key]
  }
})
const selectedKeys = computed(() => [route.meta.activeMenu || route.path])
const pageTitle = computed(() => route.meta.title || '')

function navigate({ key }: { key: string }) {
  router.push(key)
}

async function logout() {
  await auth.logout()
  router.push('/user/login')
}

const avatarText = computed(() => {
  const name = auth.currentUser?.name || auth.currentUser?.username || 'U'
  return name.slice(0, 1).toUpperCase()
})
</script>

<template>
  <a-layout class="admin-layout">
    <a-layout-sider
      v-model:collapsed="collapsed"
      class="sider"
      :width="216"
      :collapsed-width="56"
    >
      <div class="brand-row">
        <RouterLink v-if="!collapsed" class="brand" to="/dashboard">
          <img src="/logo.svg" alt="" />
          <span>优舞盟后台</span>
        </RouterLink>
        <button
          type="button"
          class="collapse-btn"
          :aria-label="collapsed ? '展开菜单' : '收起菜单'"
          :title="collapsed ? '展开菜单' : '收起菜单'"
          @click="collapsed = !collapsed"
        >
          <MenuUnfoldOutlined v-if="collapsed" />
          <MenuFoldOutlined v-else />
        </button>
      </div>
      <a-menu
        mode="inline"
        :selected-keys="selectedKeys"
        v-model:open-keys="openKeys"
        @click="navigate"
      >
        <a-menu-item key="/dashboard">
          <DashboardOutlined />
          <span>数据看板</span>
        </a-menu-item>
        <a-sub-menu v-for="group in visibleGroups" :key="group.key">
          <template #icon><component :is="group.icon" /></template>
          <template #title>{{ group.label }}</template>
          <a-menu-item v-for="item in group.items" :key="item.path">
            {{ item.label }}
          </a-menu-item>
        </a-sub-menu>
      </a-menu>
    </a-layout-sider>
    <a-layout>
      <a-layout-header class="topbar">
        <div class="topbar-title">{{ pageTitle }}</div>
        <div class="topbar-user">
          <a-tag color="purple">{{ auth.roleLabel }}</a-tag>
          <a-avatar :style="{ backgroundColor: '#7624F4' }" size="small">{{ avatarText }}</a-avatar>
          <span class="user-name">{{ auth.currentUser?.name || auth.currentUser?.username }}</span>
          <a-dropdown>
            <a-button type="text" size="small">
              <template #icon><UserOutlined /></template>
            </a-button>
            <template #overlay>
              <a-menu>
                <a-menu-item key="logout" @click="logout">
                  <LogoutOutlined /> 退出登录
                </a-menu-item>
              </a-menu>
            </template>
          </a-dropdown>
        </div>
      </a-layout-header>
      <a-layout-content class="content">
        <RouterView />
      </a-layout-content>
    </a-layout>
  </a-layout>
</template>

<style scoped>
.admin-layout { min-height: 100vh; }
.sider {
  position: sticky;
  top: 0;
  height: 100vh;
  background: #fff;
  border-inline-end: 1px solid #eaeaea;
  overflow: hidden;
}
.sider :deep(.ant-layout-sider-children) {
  display: flex;
  flex-direction: column;
  height: 100%;
}
.brand-row {
  height: 56px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 12px 0 16px;
  flex: none;
}
.brand {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  color: #03080a;
  font-size: 16px;
  font-weight: 600;
  text-decoration: none;
  overflow: hidden;
  white-space: nowrap;
}
.brand img { width: 28px; height: 28px; flex: none; }
.collapse-btn {
  width: 32px;
  height: 32px;
  flex: none;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: #5c6266;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  transition: background-color 0.2s, color 0.2s;
}
.collapse-btn:hover { background: rgba(118, 36, 244, 0.08); color: #7624f4; }
.sider.ant-layout-sider-collapsed .brand-row {
  justify-content: center;
  padding: 0;
}
:deep(.ant-menu) {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  border-inline-end: 0;
}
:deep(.ant-menu-item-selected) {
  background: rgba(118, 36, 244, 0.08) !important;
  color: #7624f4 !important;
}
.topbar {
  height: 56px;
  padding: 0 24px;
  background: #fff;
  border-bottom: 1px solid #eaeaea;
  display: flex;
  align-items: center;
  justify-content: space-between;
}
.topbar-title { font-size: 15px; font-weight: 600; color: #03080a; }
.topbar-user { display: flex; align-items: center; gap: 8px; }
.user-name { font-size: 13px; color: #1b2022; }
.content { min-height: 320px; padding: 16px 24px 32px; background: #fdfdfd; }
</style>
