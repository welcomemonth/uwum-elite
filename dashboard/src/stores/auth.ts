import { defineStore } from 'pinia'
import { services, type Admin } from '../services'

export const useAuthStore = defineStore('auth', {
  state: () => ({
    currentUser: undefined as Admin | undefined,
    initialized: false,
  }),
  getters: {
    isAdmin: (state) => state.currentUser?.access === 'admin',
  },
  actions: {
    async fetchCurrentUser() {
      if (this.initialized) return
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
  },
})
