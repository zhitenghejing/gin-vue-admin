import service from '@/utils/request'

const base = '/site-control'

/** Load the current engineer's assigned customers and their optional sites. */
export const getMySites = (quiet = false) => service({
  url: base + '/my-sites', method: 'get', donNotShowLoading: quiet, quietError: quiet, timeout: 12000
})

/** Load the site records the current operations administrator can manage. */
export const getSiteControl = (quiet = false) => service({ url: base + '/overview', method: 'get', donNotShowLoading: quiet })
export const getPersonStatus = (id, signal) => service({
  url: base + '/person-status', method: 'get', params: { id }, signal,
  donNotShowLoading: true, quietError: true, timeout: 12000
})
export const getGrantHistory = (params) => service({ url: base + '/grant-history', method: 'get', params })
export const getSiteAudit = (params) => service({ url: base + '/audit', method: 'get', params })
export const getSiteVPNStatus = (siteId) => service({ url: base + '/vpn/status', method: 'get', params: { siteId } })

/** Request a single-use browser continuation for an authorized site. */
export const launchSite = (siteId) => service({ url: base + '/launch', method: 'post', data: { siteId } })

const post = (path, data) => service({ url: base + '/' + path, method: 'post', data })

export const saveTenant = (data) => post('tenant', data)
export const deleteTenant = (id) => post('tenant/delete', { id })
export const getCustomerVPN = () => service({ url: base + '/vpn/customers', method: 'get', donNotShowLoading: true, timeout: 8000 })
export const deleteSite = ({ id, tenantId }) => post('site/delete', { id, tenantId })
export const deleteEmployee = ({ id, tenantId }) => post('employee/delete', { id, tenantId })
export const saveSite = (data) => post('site', data)
export const issueSiteCertificates = (tenantId) => post('site/certificates', { tenantId })
export const provisionSiteOIDC = (siteId) => post('site/oidc', { siteId })
export const getNativeOIDC = ({ id, localOrigin }) => post('site/oidc/native', { siteId: id, localOrigin })
export const getSiteOIDC = (siteId) => service({ url: base + '/site/oidc', method: 'get', params: { siteId }, responseType: 'blob' })
export const issueSiteVPNCode = (siteId) => post('vpn/code', { siteId })
export const savePerson = (data) => post('person', data)
/** Create a customer employee with an idempotent request ID. */
export const openCustomerEmployee = (data) => post('employee', data)
/** Replace the employee's password with a Keycloak temporary credential. */
export const resetCustomerEmployeePassword = (data) => post('employee/reset-password', data)
/** Replace the active engineers for a customer using the roster loaded when editing. */
export const saveAssignment = (data) => post('assignment', data)
export const saveGrant = (data) => post('grant', data)
export const saveCustomerGrants = (data) => post('grant/customer', data)
export const revokeGrant = ({ id, version }) => post('revoke', { grantId: id, expectedVersion: version })

export const getOfficialChannels = () => service({ url: base + '/official/overview', method: 'get' })
export const saveOfficialChannel = (data) => post('official/site', data)
export const getLocalMiniAccount = () => service({ url: base + '/wechat/local-account', method: 'get', donNotShowLoading: true })
export const saveLocalMiniAccount = (data) => post('wechat/local-account', data)
export const getWechatBindings = () => service({ url: base + '/wechat/bindings', method: 'get' })
export const getUserWechatBindings = (userIds) => service({
  url: base + '/wechat/user-bindings', method: 'post', data: { userIds }, donNotShowLoading: true
})
export const unlinkUserWechatBinding = (data) => post('wechat/user-bindings/unlink', data)
export const getEmployeeWechatBindings = () => service({ url: base + '/wechat/employee-bindings', method: 'get', donNotShowLoading: true })
export const unlinkWechatBinding = (data) => post('wechat/bindings/unlink', data)

export const getVPNHub = () => service({ url: base + '/vpn/hub', method: 'get', donNotShowLoading: true, timeout: 8000 })
export const selectVPNServer = (data) => post('vpn/hub/server', data)
export const saveVPNHub = (data) => post('vpn/hub', data)
export const disconnectVPNHub = (session) => post('vpn/hub/disconnect', { session })

export const createVPNHubSite = (data) => post('vpn/hub/sites', data)
export const deleteVPNHubSite = (siteId) => post('vpn/hub/sites/delete', { siteId })

export const getOnCall = () => service({ url: base + '/alerts/oncall', method: 'get' })
export const saveOnCall = (data) => post('alerts/oncall', data)
export const adjustOnCall = (data) => post('alerts/oncall/adjust', data)
export const deleteOnCall = (data) => post('alerts/oncall/delete', data)
export const dialOnCallTest = (data) => post('alerts/oncall/test', data)
export const getTestDials = (tenantId) => service({
  url: base + '/alerts/oncall/test', method: 'get', params: { tenantId }, donNotShowLoading: true
})
export const rehearseOnCall = (data) => post('alerts/oncall/preview', data)
export const getAlertMessages = (params) => service({ url: base + '/alerts', method: 'get', params, donNotShowLoading: true })
export const markAlertMessagesRead = (ids) => post('alerts/read', { ids })
export const saveAlertHandling = (data) => post('alerts/handling', data)
export const issueAlertToken = (siteId) => post('alerts/token', { siteId })

export const getWechatSettings = (channel) =>
  service({ url: base + '/' + channel + '/settings', method: 'get', donNotShowLoading: true, quietNotFound: true })
export const saveWechatSettings = (channel, data) =>
  service({ url: base + '/' + channel + '/settings', method: 'post', data, timeout: 30000 })

export const lookupPhone = (phone = '', dialMode = 'auto') => service({
  url: base + '/alerts/oncall/lookup', method: 'post', data: { phone, dialMode }, donNotShowLoading: true
})
export const correctPhonePrefix = (prefix, area) => post('alerts/oncall/prefix', { prefix, area })
export const updatePhoneData = () => service({
  url: base + '/alerts/oncall/update', method: 'post', data: {}, timeout: 35000, donNotShowLoading: true
})
