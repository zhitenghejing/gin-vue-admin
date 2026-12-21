import { createRouter, createWebHashHistory } from 'vue-router'

const routes = [
  {
    path: '/auth/callback',
    name: 'IdentityCallback',
    meta: { title: '统一登录', consoleTheme: false },
    component: () => import('@/view/login/identity-callback.vue')
  },
  {
    path: '/',
    redirect: '/login'
  },
  {
    path: '/init',
    name: 'Init',
    meta: { consoleTheme: false },
    component: () => import('@/view/init/index.vue')
  },
  {
    path: '/login',
    name: 'Login',
    meta: { consoleTheme: false },
    component: () => import('@/view/login/index.vue')
  },
  {
    path: '/scanUpload',
    name: 'ScanUpload',
    meta: {
      title: '扫码上传',
      client: true
    },
    component: () => import('@/view/example/upload/scanUpload.vue')
  },
  {
    path: '/layout/site-control/alerts',
    alias: '/layout/alerts',
    redirect: '/layout/notifications/history'
  },
  {
    path: '/:catchAll(.*)',
    meta: {
      closeTab: true
    },
    component: () => import('@/view/error/index.vue')
  },
]

const router = createRouter({
  history: createWebHashHistory(),
  routes
})

export default router
