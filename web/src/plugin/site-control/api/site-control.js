import service from '@/utils/request'

const base = '/site-control'

/** Load the current engineer's assigned customers and their optional sites. */
export const getMySites = () => service({ url: base + '/my-sites', method: 'get' })

/** Load the site records the current operations administrator can manage. */
export const getSiteControl = (quiet = false) => service({ url: base + '/overview', method: 'get', donNotShowLoading: quiet })
export const getPersonStatus = (id) => service({ url: base + '/person-status', method: 'get', params: { id } })
export const getGrantHistory = (params) => service({ url: base + '/grant-history', method: 'get', params })
export const getSiteAudit = (params) => service({ url: base + '/audit', method: 'get', params })
export const getSiteVPNStatus = (siteId) => service({ url: base + '/vpn/status', method: 'get', params: { siteId } })

/** Request a single-use browser continuation for an authorized site. */
export const launchSite = (siteId) => service({ url: base + '/launch', method: 'post', data: { siteId } })

const post = (path, data) => service({ url: base + '/' + path, method: 'post', data })

export const saveTenant = (data) => post('tenant', data)
export const deleteTenant = (id) => post('tenant/delete', { id })
export const getCustomerVPN = () => service({ url: base + '/vpn/customers', method: 'get', donNotShowLoading: true, timeout: 8000 })
export const saveSite = (data) => post('site', data)
export const issueSiteCertificates = (tenantId) => post('site/certificates', { tenantId })
export const provisionSiteOIDC = (siteId) => post('site/oidc', { siteId })
export const getNativeOIDC = ({ id, localOrigin }) => post('site/oidc/native', { siteId: id, localOrigin })
export const getSiteOIDC = (siteId) => service({ url: base + '/site/oidc', method: 'get', params: { siteId }, responseType: 'blob' })
export const issueSiteVPNCode = (siteId) => post('vpn/code', { siteId })
export const savePerson = (data) => post('person', data)
/** Start or resume a customer employee opening with the same request ID. */
export const openCustomerEmployee = (data) => post('employee', data)
/** Replace the employee's password with a Keycloak temporary credential. */
export const resetCustomerEmployeePassword = (data) => post('employee/reset-password', data)
/** Replace the active engineers for a customer using the roster loaded when editing. */
export const saveAssignment = (data) => post('assignment', data)
export const saveGrant = (data) => post('grant', data)
export const saveCustomerGrants = (data) => post('grant/customer', data)
export const revokeGrant = (grantId) => post('revoke', { grantId })

export const getOfficialChannels = () => service({ url: base + '/official/overview', method: 'get' })
export const saveOfficialChannel = (data) => post('official/site', data)
export const getLocalMiniAccount = () => service({ url: base + '/wechat/local-account', method: 'get', donNotShowLoading: true })
export const saveLocalMiniAccount = (data) => post('wechat/local-account', data)
export const getWechatBindings = () => service({ url: base + '/wechat/bindings', method: 'get' })

export const getVPNHub = () => service({ url: base + '/vpn/hub', method: 'get', donNotShowLoading: true, timeout: 8000 })
export const selectVPNServer = (data) => post('vpn/hub/server', data)
export const saveVPNHub = (data) => post('vpn/hub', data)
export const disconnectVPNHub = (session) => post('vpn/hub/disconnect', { session })

export const createVPNHubSite = (data) => post('vpn/hub/sites', data)
export const deleteVPNHubSite = (siteId) => post('vpn/hub/sites/delete', { siteId })

export const getAlertMessages = (params) => service({ url: base + '/alerts', method: 'get', params, donNotShowLoading: true })
export const markAlertMessagesRead = (ids) => post('alerts/read', { ids })
export const saveAlertHandling = (data) => post('alerts/handling', data)
export const issueAlertToken = (siteId) => post('alerts/token', { siteId })
