import '@/style/element_visiable.scss'
import 'element-plus/theme-chalk/dark/css-vars.css'
import 'element-plus/dist/index.css'
import 'uno.css'
import '@/style/console-theme.scss'
import '@/view/layout/shell.scss'

import * as ElIconModules from '@element-plus/icons-vue'
import ElementPlus from 'element-plus'
import { createPinia } from 'pinia'
import { createApp, h } from 'vue'
import { createRouter, createWebHashHistory } from 'vue-router'

import LogoHeader from '@/view/layout/header/index.vue'
import Dashboard from '@/view/dashboard/index.vue'
import { CONSOLE_NAME } from '@/core/console-brand'
import { useAppStore } from '@/pinia/modules/app'
import { useUserStore } from '@/pinia/modules/user'

const pinia = createPinia()
const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    {
      path: '/',
      name: 'qa',
      component: { render: () => h('div') },
      meta: { matched: [] }
    }
  ]
})

const appStore = useAppStore(pinia)
const userStore = useUserStore(pinia)

const updateDevice = () => {
  appStore.toggleDevice(window.innerWidth < 768 ? 'mobile' : 'desktop')
}

appStore.setConsoleTheme(true)
userStore.ResetUserInfo({
  nickName: '演示管理员',
  authority: { authorityName: '超级管理员' },
  authorities: []
})
updateDevice()
window.addEventListener('resize', updateDevice)

const app = createApp({
  render: () =>
    h('div', { class: 'gva-console-shell' }, [
      h(LogoHeader),
      h('main', { class: 'gva-console-scroll' }, [h(Dashboard)])
    ])
})

for (const iconName in ElIconModules) {
  app.component(iconName, ElIconModules[iconName])
}

app.config.globalProperties.$GIN_VUE_ADMIN = {
  appName: CONSOLE_NAME
}

app.use(ElementPlus).use(pinia).use(router)
await router.isReady()
app.mount('#app')
