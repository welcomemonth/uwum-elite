import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '../stores/auth'

declare module 'vue-router' {
  interface RouteMeta {
    public?: boolean
    title?: string
    activeMenu?: string
    adminOnly?: boolean
    superAdminOnly?: boolean
  }
}

const routes: RouteRecordRaw[] = [
  {
    path: '/user/login',
    component: () => import('../views/login/index.vue'),
    meta: { public: true, title: '登录' },
  },
  {
    path: '/403',
    component: () => import('../views/Forbidden.vue'),
    meta: { public: true, title: '无权限' },
  },
  {
    path: '/',
    component: () => import('../layouts/AdminLayout.vue'),
    children: [
      { path: '', redirect: '/dashboard' },
      { path: 'overview', redirect: '/dashboard' },
      {
        path: 'dashboard',
        component: () => import('../views/dashboard/index.vue'),
        meta: { title: '数据看板' },
      },
      // 赛事管理
      {
        path: 'events',
        component: () => import('../views/events/list.vue'),
        meta: { title: '赛事列表' },
      },
      {
        path: 'events/create',
        component: () => import('../views/events/form.vue'),
        meta: { title: '新建赛事', activeMenu: '/events', adminOnly: true },
      },
      {
        path: 'events/edit/:id',
        component: () => import('../views/events/form.vue'),
        meta: { title: '编辑赛事', activeMenu: '/events', adminOnly: true },
      },
      {
        path: 'events/:id',
        component: () => import('../views/events/detail.vue'),
        meta: { title: '赛事详情', activeMenu: '/events' },
      },
      {
        path: 'lottery',
        component: () => import('../views/lottery/index.vue'),
        meta: { title: '赛事抽签' },
      },
      {
        path: 'audio-review',
        component: () => import('../views/audio-review/index.vue'),
        meta: { title: '音频核对' },
      },
      {
        path: 'judge-scoring',
        component: () => import('../views/judge-scoring/index.vue'),
        meta: { title: '评委评分' },
      },
      {
        path: 'public-links',
        component: () => import('../views/public-links/index.vue'),
        meta: { title: '公开链接' },
      },
      // 订单中心
      {
        path: 'orders',
        component: () => import('../views/orders/index.vue'),
        meta: { title: '订单管理' },
      },
      {
        path: 'registrations',
        component: () => import('../views/registrations/index.vue'),
        meta: { title: '报名管理' },
      },
      {
        path: 'refunds',
        component: () => import('../views/refunds/index.vue'),
        meta: { title: '退款工单' },
      },
      // 报名运营
      {
        path: 'waitlists',
        component: () => import('../views/waitlists/index.vue'),
        meta: { title: '候补管理' },
      },
      {
        path: 'materials',
        component: () => import('../views/materials/index.vue'),
        meta: { title: '资料催收' },
      },
      {
        path: 'addons',
        component: () => import('../views/addons/index.vue'),
        meta: { title: '增值服务' },
      },
      {
        path: 'messages',
        component: () => import('../views/messages/index.vue'),
        meta: { title: '消息通知' },
      },
      // 机构管理（仅管理员）
      {
        path: 'institutions',
        component: () => import('../views/institutions/index.vue'),
        meta: { title: '机构列表', adminOnly: true },
      },
      {
        path: 'institution-accounts',
        component: () => import('../views/institution-accounts/index.vue'),
        meta: { title: '机构账号', adminOnly: true },
      },
      {
        path: 'institution-claims',
        component: () => import('../views/institution-claims/index.vue'),
        meta: { title: '认领审核', adminOnly: true },
      },
      {
        path: 'institution-attributions',
        component: () => import('../views/institution-attributions/index.vue'),
        meta: { title: '机构归属', adminOnly: true },
      },
      {
        path: 'institution-rates',
        component: () => import('../views/institution-rates/index.vue'),
        meta: { title: '赛事返点比例', adminOnly: true },
      },
      {
        path: 'institution-commissions',
        component: () => import('../views/institution-commissions/index.vue'),
        meta: { title: '佣金明细', adminOnly: true },
      },
      {
        path: 'payout-accounts',
        component: () => import('../views/payout-accounts/index.vue'),
        meta: { title: '收款账户核验', adminOnly: true },
      },
      {
        path: 'institution-withdrawals',
        component: () => import('../views/institution-withdrawals/index.vue'),
        meta: { title: '提现审核', adminOnly: true },
      },
      // 榜单中心
      {
        path: 'seasons',
        component: () => import('../views/seasons/index.vue'),
        meta: { title: '赛季管理' },
      },
      {
        path: 'boards',
        component: () => import('../views/boards/index.vue'),
        meta: { title: '积分与榜单' },
      },
      {
        path: 'scores',
        component: () => import('../views/scores/index.vue'),
        meta: { title: '成绩管理' },
      },
      {
        path: 'qualifications',
        component: () => import('../views/qualifications/index.vue'),
        meta: { title: '晋级管理' },
      },
      {
        path: 'institution-ranking',
        component: () => import('../views/institution-ranking/index.vue'),
        meta: { title: '机构年度榜' },
      },
      {
        path: 'prizes',
        component: () => import('../views/prizes/index.vue'),
        meta: { title: '奖金管理' },
      },
      // 用户与内容
      {
        path: 'players',
        component: () => import('../views/players/index.vue'),
        meta: { title: '选手管理' },
      },
      {
        path: 'users',
        component: () => import('../views/users/index.vue'),
        meta: { title: '用户管理' },
      },
      {
        path: 'contents',
        component: () => import('../views/contents/index.vue'),
        meta: { title: '内容管理' },
      },
      {
        path: 'cs-tickets',
        component: () => import('../views/cs-tickets/index.vue'),
        meta: { title: '客服工单' },
      },
      // 系统管理
      {
        path: 'admins',
        component: () => import('../views/admins/index.vue'),
        meta: { title: '账号与权限', adminOnly: true, superAdminOnly: true },
      },
      {
        path: 'logs',
        component: () => import('../views/logs/index.vue'),
        meta: { title: '操作日志', adminOnly: true },
      },
    ],
  },
  { path: '/:pathMatch(.*)*', redirect: '/dashboard' },
]

export const router = createRouter({ history: createWebHistory(), routes })

router.beforeEach(async (to) => {
  if (to.meta.title) document.title = `${to.meta.title} - 优舞盟后台`
  if (to.meta.public) return true
  const auth = useAuthStore()
  if (!auth.initialized) await auth.fetchCurrentUser()
  if (!auth.currentUser) {
    return { path: '/user/login', query: { redirect: to.fullPath } }
  }
  if (to.meta.superAdminOnly && !auth.isSuperAdmin) return { path: '/403' }
  if (to.meta.adminOnly && !auth.isAdmin) return { path: '/403' }
})
