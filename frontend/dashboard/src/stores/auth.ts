import { defineStore } from 'pinia'
import { services, type Admin } from '../services'
import { ROLE_LABELS, labelOf } from '../utils/labels'

export const useAuthStore = defineStore('auth', {
  state: () => ({
    currentUser: undefined as Admin | undefined,
    initialized: false,
  }),
  getters: {
    /** 管理员（含超管）可执行管理类写操作。 */
    isAdmin: (state) => state.currentUser?.role === 'admin' || state.currentUser?.role === 'super_admin',
    isSuperAdmin: (state) => state.currentUser?.role === 'super_admin',
    roleLabel: (state) => labelOf(ROLE_LABELS, state.currentUser?.role),
  },
  actions: {
    async fetchCurrentUser(force = false) {
      if (this.initialized && !force) return
      try {
        this.currentUser = await services.admin.Current({})
      } catch {
        this.currentUser = undefined
      } finally {
        this.initialized = true
      }
    },
    async login(username: string, password: string) {
      const user = await services.admin.Login({ username, password })
      this.currentUser = user
      this.initialized = true
      return user
    },
    async logout() {
      try {
        await services.admin.Logout({})
      } catch {
        // 忽略登出失败，本地仍清理会话
      }
      this.currentUser = undefined
      this.initialized = true
    },
  },
})
