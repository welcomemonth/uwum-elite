import { createI18n } from 'vue-i18n'

const messages = {
  'zh-CN': {
    menu: { overview: '概览', admin: '管理员' },
    login: {
      title: '登录',
      welcome: '欢迎使用',
      submit: '登录',
      username: '用户名',
      password: '密码',
      success: '登录成功',
    },
  },
  'en-US': {
    menu: { overview: 'Overview', admin: 'Admins' },
    login: {
      title: 'Login',
      welcome: 'Welcome',
      submit: 'Sign in',
      username: 'Username',
      password: 'Password',
      success: 'Login successful',
    },
  },
}

export default createI18n({
  legacy: false,
  locale: 'zh-CN',
  fallbackLocale: 'zh-CN',
  messages,
})
