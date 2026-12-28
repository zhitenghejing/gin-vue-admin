import service from '@/utils/request'

const IDENTITY_REQUEST_TIMEOUT = 10000

// All identity credentials remain on the same origin; no client secret reaches Vue.
export const getIdentityOptions = () => service({
  url: '/admin/auth/options', method: 'get', donNotShowLoading: true,
  skipIdentityRefresh: true, quietAuth: true, timeout: IDENTITY_REQUEST_TIMEOUT
})
export const refreshIdentity = (sessionId, activityAge) => service({
  url: '/admin/auth/refresh', method: 'post', donNotShowLoading: true,
  headers: {
    'X-Session-ID': sessionId,
    'X-Activity-Age-Ms': activityAge
  },
  skipIdentityRefresh: true, quietError: true, timeout: IDENTITY_REQUEST_TIMEOUT
})
export const logoutIdentity = () => service({
  url: '/admin/auth/logout', method: 'post', quietAuth: true
})
export const bindIdentity = (data) => service({
  url: '/user/bindIdentity', method: 'post', data
})
export const identityLoginURL = () => `${import.meta.env.VITE_BASE_API || ''}/admin/auth/login`
export const identitySwitchAccountURL = () => `${import.meta.env.VITE_BASE_API || ''}/admin/auth/switch-account`
