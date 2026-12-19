import { createApp } from 'vue'
import { createPinia } from 'pinia'
import Antd from 'ant-design-vue'
import 'ant-design-vue/dist/reset.css'
import './style.css'
import App from './App.vue'
import { router } from './router'
import { loadSiteConfig } from './config'

async function bootstrap() {
  // 启动时读取后端配置的站点域名，供页面生成用户端链接
  await loadSiteConfig()
  createApp(App)
    .use(createPinia())
    .use(router)
    .use(Antd)
    .mount('#app')
}

bootstrap()
