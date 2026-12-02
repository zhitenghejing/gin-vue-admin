import service from '@/utils/request'

// All identity credentials remain on the same origin; no client secret reaches Vue.
export const getIdentityOptions = () => service({
  url: '/admin/auth/options', method: 'get', donNotShowLoading: true,
  skipIdentityRefresh: true
})
export const refreshIdentity = () => service({
  url: '/admin/auth/refresh', method: 'post', donNotShowLoading: true,
  skipIdentityRefresh: true, quietAuth: true
})
export const logoutIdentity = () => service({
  url: '/admin/auth/logout', method: 'post', skipIdentityRefresh: false
})
export const bindIdentity = (data) => service({
  url: '/user/bindIdentity', method: 'post', data
})
export const identityLoginURL = () => `${import.meta.env.VITE_BASE_API || ''}/admin/auth/login`
export const identitySwitchAccountURL = () => `${import.meta.env.VITE_BASE_API || ''}/admin/auth/switch-account`
