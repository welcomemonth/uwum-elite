import { createRouter, createWebHistory } from 'vue-router'
import setPageTitle from '@/utils/set-page-title'
import routes from './routes'

const router = createRouter({
  history: createWebHistory(),
  routes,
  scrollBehavior: () => ({ top: 0 }),
})

router.beforeEach((to, _from, next) => {
  setPageTitle(typeof to.meta.title === 'string' ? to.meta.title : undefined)
  next()
})

export default router
