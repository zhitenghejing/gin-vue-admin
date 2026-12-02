import service from '@/utils/request'

const base = '/site-control'

/** Load the current engineer's assigned customers and their optional sites. */
export const getMySites = () => service({ url: base + '/my-sites', method: 'get' })

/** Load the site records the current operations administrator can manage. */
export const getSiteControl = () => service({ url: base + '/overview', method: 'get' })
export const getPersonStatus = (id) => service({ url: base + '/person-status', method: 'get', params: { id } })
export const getGrantHistory = (params) => service({ url: base + '/grant-history', method: 'get', params })
export const getSiteAudit = (params) => service({ url: base + '/audit', method: 'get', params })
export const getSiteVPNStatus = (siteId) => service({ url: base + '/vpn/status', method: 'get', params: { siteId } })

/** Request a single-use browser continuation for an authorized site. */
export const launchSite = (siteId) => service({ url: base + '/launch', method: 'post', data: { siteId } })

const post = (path, data) => service({ url: base + '/' + path, method: 'post', data })

export const saveTenant = (data) => post('tenant', data)
export const saveSite = (data) => post('site', data)
export const issueSiteVPNCode = (siteId) => post('vpn/code', { siteId })
export const savePerson = (data) => post('person', data)
/** Start or resume a customer employee opening with the same request ID. */
export const openCustomerEmployee = (data) => post('employee', data)
/** Replace the employee's password with a Keycloak temporary credential. */
export const resetCustomerEmployeePassword = (data) => post('employee/reset-password', data)
/** Replace the active engineers for a customer using the roster loaded when editing. */
export const saveAssignment = (data) => post('assignment', data)
export const saveGrant = (data) => post('grant', data)
export const revokeGrant = (grantId) => post('revoke', { grantId })

export const getOfficialChannels = () => service({ url: base + '/official/overview', method: 'get' })
export const saveOfficialChannel = (data) => post('official/site', data)
export const getWechatBindings = () => service({ url: base + '/wechat/bindings', method: 'get' })
