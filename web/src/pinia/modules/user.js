import { getIdentityOptions, refreshIdentity, logoutIdentity } from '@/api/identity'
import { login, getUserInfo } from '@/api/user'
import { jsonInBlacklist } from '@/api/jwt'
import router from '@/router/index'
import { ElLoading, ElMessage } from 'element-plus'
import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { useRouterStore } from './router'
import { useCookies } from '@vueuse/integrations/useCookies'
import { useStorage } from '@vueuse/core'
import { watchConsoleActivity } from '@/utils/consoleActivity'

import { useAppStore } from '@/pinia'

export const useUserStore = defineStore('user', () => {
  const appStore = useAppStore()
  const loadingInstance = ref(null)

  const userInfo = ref({
    uuid: '',
    nickName: '',
    headerImg: '',
    authority: {}
  })
  const legacyToken = useStorage('token', '')
  const token = ref('')
  const identityMode = ref(false)
  const identityAccountURL = ref('')
  let identityInitialization
  let refreshFlight
  let activity
  let expired = false
  const xToken = useCookies()
  const currentToken = computed(() => identityMode.value ? token.value : legacyToken.value || xToken.get('x-token') || '')

  const setUserInfo = (val, { sessionRefresh = false } = {}) => {
    const sameUser = Boolean(val.uuid && val.uuid === userInfo.value.uuid)
    userInfo.value = val
    if (!sessionRefresh || !sameUser) appStore.applyAppearance(val.originSetting)
  }

  const setToken = (val) => {
    if (identityMode.value) {
      token.value = val
    } else {
      legacyToken.value = val
    }
  }

  const NeedInit = async () => {
    await ClearStorage()
    await router.push({ name: 'Init', replace: true })
  }

  const ResetUserInfo = (value = {}) => {
    userInfo.value = {
      ...userInfo.value,
      ...value
    }
  }
  function expireIdentity() {
    if (expired) return
    expired = true
    void ClearStorage()
    // Replace the document so a form's unsaved-changes guard cannot keep a
    // protected view visible, or immediately send the browser back through SSO.
    window.history.replaceState(null, '', '#/auth/callback?failed=1&reason=idle')
    window.location.reload()
  }
  const RefreshIdentity = async (activityAt) => {
    // A simultaneous 401 may already be rotating the cookie without activity.
    if (activityAt && refreshFlight) await refreshFlight
    if (expired || (activity && !activity.sync())) throw new Error('登录已超时')
    if (!refreshFlight) {
      const current = activity
      const refresh = async () => {
        let res
        for (let attempt = 0; attempt < 3; attempt++) {
          if (expired || activity !== current || (current && !current.sync())) throw new Error('会话已结束')
          try {
            const age = activityAt ? Math.max(0, Date.now() - activityAt) : undefined
            res = await refreshIdentity(current?.sessionId, age)
            break
          } catch (error) {
            if (error.response?.status !== 409 || attempt === 2) throw error
            await new Promise((resolve) => setTimeout(resolve, 500))
          }
        }
        if (res.code !== 0) throw new Error('统一登录刷新失败')
        if (expired || activity !== current || (current && !current.sync())) throw new Error('会话已结束')
        if (!current && res.data.sessionId) {
          activity = watchConsoleActivity(res.data, RefreshIdentity, expireIdentity)
          if (expired) throw new Error('登录已超时')
        }
        setToken(res.data.token)
        setUserInfo(res.data.user, { sessionRefresh: true })
        return res
      }
      // Serialize cookie rotation across tabs where Web Locks is available.
      refreshFlight = (navigator.locks
        ? navigator.locks.request('gva-identity-refresh', refresh)
        : refresh()).finally(() => { refreshFlight = null })
    }
    return refreshFlight
  }
  const InitializeIdentity = () => {
    if (!identityInitialization) {
      identityInitialization = (async () => {
        const res = await getIdentityOptions()
        if (res.code !== 0) throw new Error('无法读取登录方式')
        identityMode.value = res.data.enabled
        identityAccountURL.value = res.data.accountUrl
        if (identityMode.value) {
          legacyToken.value = ''
          xToken.remove('x-token')
          if (window.location.hash !== '#/auth/callback?failed=1&reason=idle') {
            try { await RefreshIdentity() } catch { token.value = '' }
          }
        }
      })().catch((error) => { identityInitialization = null; throw error })
    }
    return identityInitialization
  }
  const CompleteIdentityLogin = async () => {
    await InitializeIdentity()
    if (!identityMode.value) throw new Error('统一身份认证未启用')
    if (!token.value) await RefreshIdentity()
    const routerStore = useRouterStore()
    await routerStore.SetAsyncRouter()
    routerStore.asyncRouters.forEach((route) => router.addRoute(route))
    const target = userInfo.value.authority?.defaultRouter
    if (!target || !router.hasRoute(target)) throw new Error('未配置可访问首页')
    await router.replace({ name: target })
  }
  /* 获取用户信息*/
  const GetUserInfo = async () => {
    const res = await getUserInfo()
    if (res.code === 0) {
      setUserInfo(res.data.userInfo)
    }
    return res
  }
  /* 登录*/
  const LoginIn = async (loginInfo) => {
    try {
      loadingInstance.value = ElLoading.service({
        fullscreen: true,
        text: '登录中，请稍候...'
      })

      const res = await login(loginInfo)

      if (res.code !== 0) {
        return false
      }
      // 登陆成功，设置用户信息和权限相关信息
      setUserInfo(res.data.user)
      setToken(res.data.token)

      // 初始化路由信息
      const routerStore = useRouterStore()
      await routerStore.SetAsyncRouter()
      const asyncRouters = routerStore.asyncRouters

      // 注册到路由表里
      asyncRouters.forEach((asyncRouter) => {
        router.addRoute(asyncRouter)
      })

      if(router.currentRoute.value.query.redirect) {
        await router.replace(router.currentRoute.value.query.redirect)
        return true
      }

      if (!router.hasRoute(userInfo.value.authority.defaultRouter)) {
        ElMessage.error('不存在可以登陆的首页，请联系管理员进行配置')
      } else {
        await router.replace({ name: userInfo.value.authority.defaultRouter })
      }

      const isWindows = /windows/i.test(navigator.userAgent)
      window.localStorage.setItem('osType', isWindows ? 'WIN' : 'MAC')

      // 全部操作均结束，关闭loading并返回
      return true
    } catch (error) {
      console.error('LoginIn error:', error)
      return false
    } finally {
      loadingInstance.value?.close()
    }
  }
  /* 登出*/
  const LoginOut = async () => {
    if (identityMode.value) {
      const res = await logoutIdentity().catch(() => null)
      const logoutUrl = res?.code === 0 && res.data?.logoutUrl
      await ClearStorage()
      if (logoutUrl) {
        window.location.replace(logoutUrl)
      } else {
        await router.replace({ name: 'IdentityCallback', query: { failed: '1', reason: 'logout' } })
      }
      return
    }
    const res = await jsonInBlacklist()

    // 登出失败
    if (res.code !== 0) {
      return
    }

    await ClearStorage()

    // 把路由定向到登录页，无需等待直接reload
    router.push({ name: 'Login', replace: true })
    window.location.reload()
  }
  /* 清理数据 */
  const ClearStorage = async () => {
    activity?.stop()
    activity = undefined
    token.value = ''
    legacyToken.value = ''
    // 使用remove方法正确删除cookie
    xToken.remove('x-token')
    sessionStorage.clear()
    // 清理所有相关的localStorage项
    localStorage.removeItem('originSetting')
    localStorage.removeItem('token')
  }

  return {
    userInfo,
    token: currentToken,
    NeedInit,
    ResetUserInfo,
    GetUserInfo,
    identityMode,
    identityAccountURL,
    InitializeIdentity,
    RefreshIdentity,
    ExpireIdentity: expireIdentity,
    CompleteIdentityLogin,
    LoginIn,
    LoginOut,
    setToken,
    loadingInstance,
    ClearStorage
  }
})
