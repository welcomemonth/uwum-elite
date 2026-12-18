import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import { useAuthStore } from '../stores/auth'

const routes: RouteRecordRaw[] = [
  {
    path: '/user/login',
    component: () => import('../views/login/index.vue'),
    meta: { public: true },
  },
  {
    path: '/',
    component: () => import('../layouts/AdminLayout.vue'),
    children: [
      { path: '', redirect: '/overview' },
      {
        path: 'overview',
        component: () => import('../views/overview/index.vue'),
        meta: { requiresAuth: true, requiresAdmin: true, title: '概览' },
      },
      {
        path: 'admins',
        component: () => import('../views/admins/index.vue'),
        meta: { requiresAuth: true, requiresAdmin: true, title: '管理员' },
      },
    ],
  },
  {
    path: '/403',
    component: () => import('../views/Forbidden.vue'),
    meta: { public: true },
  },
  { path: '/:pathMatch(.*)*', redirect: '/overview' },
]

export const router = createRouter({ history: createWebHistory(), routes })

router.beforeEach(async (to) => {
  if (to.meta.public) return true
  const auth = useAuthStore()
  if (!auth.initialized) await auth.fetchCurrentUser()
  if (to.meta.requiresAuth && !auth.currentUser) {
    return {
      path: '/user/login',
      query: { redirect: to.fullPath },
    }
  }
  if (to.meta.requiresAdmin && !auth.isAdmin) return { path: '/403' }
})
