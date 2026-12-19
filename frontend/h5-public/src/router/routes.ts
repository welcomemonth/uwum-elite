import type { RouteRecordRaw } from 'vue-router'

const routes: Array<RouteRecordRaw> = [
  {
    path: '/',
    name: 'Home',
    component: () => import('@/views/home/index.vue'),
    meta: { title: '优舞盟赛事服务' },
  },
  {
    path: '/lottery/:token',
    name: 'LotteryH5',
    component: () => import('@/views/lottery/index.vue'),
    meta: { title: '抽签', noCache: true },
  },
  {
    path: '/audio-review/:token',
    name: 'AudioReviewH5',
    component: () => import('@/views/audio-review/index.vue'),
    meta: { title: '音频核对', noCache: true },
  },
  {
    path: '/:pathMatch(.*)*',
    name: 'NotFound',
    component: () => import('@/views/404.vue'),
    meta: { title: '页面未找到', noCache: true },
  },
]

export default routes
