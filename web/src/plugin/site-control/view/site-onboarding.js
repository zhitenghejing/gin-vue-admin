export function siteInput(values) {
  const fields = ['id', 'tenantId', 'name', 'consent', 'autoConnect', 'approvedGroupIds', 'mobileEnabled', 'notifyEnabled']
  if (values.autoConnect) fields.push('localOrigin')
  else fields.push('remoteOrigin', 'agentFingerprint', 'gatewayFingerprint')
  return Object.fromEntries(fields.filter((key) => values[key] !== undefined).map((key) => [key, values[key]]))
}

function validLAN(origin) {
  const match = /^https?:\/\/(\d{1,3}(?:\.\d{1,3}){3})(?::([1-9]\d{0,4}))?\/?$/.exec(origin)
  if (!match || Number(match[2]) > 65535) return false
  const octets = match[1].split('.').map(Number)
  if (octets.some((part) => part > 255) || octets.join('.') !== match[1]) return false
  const [a, b] = octets
  return a === 10 || (a === 172 && b >= 16 && b <= 31) || (a === 192 && b === 168)
}

export function siteProblem(site) {
  if (!site.name || !site.tenantId) return '请填写站点名称并选择所属客户'
  if (site.autoConnect) {
    if (!validLAN(site.localOrigin)) return '请填写院内夜莺地址，如 http://192.168.0.30:17000，仅允许私网 IPv4 地址和端口'
  } else {
    if (!site.remoteOrigin?.startsWith('https://')) return '手动接入需要 HTTPS 远程地址，院内 HTTP 地址请使用自动接入'
    if (!site.agentFingerprint || !site.gatewayFingerprint) return '请先签发证书或填写两份证书指纹'
  }
  if (!site.consent) return '请填写院方已确认的接入范围和用途'
  return ''
}

export function grantChannelProblem(site, channel, groups, configured, localWeb = site?.localWebScopeReady) {
  if (site && channel === 'web') {
    if (!site.healthy) return { message: '站点同步离线，请恢复夜莺连接后刷新。' }
    if (localWeb) return null
    if (site.scopeReviewRequired) return { message: '请先在客户站点编辑中重新确认业务组。' }
    if (!groups.length) return { message: '旧版 Web 暂无可授权的业务组。' }
    return null
  }
  if (!site || !['mobile', 'notify'].includes(channel)) return null
  const mobile = channel === 'mobile'
  const name = mobile ? '小程序' : '公众号'
  if (!(mobile ? site.mobileEnabled : site.notifyEnabled)) {
    return {
      message: configured
        ? `本站点未启用${name}，请先在微信配置中启用并保存。`
        : `本站点未启用${name}，请先为当前环境配置${name}服务。`,
      configure: configured
    }
  }
  if (!configured) return { message: '当前环境未配置' + name + '服务。' }
  if (site.scopeReviewRequired) return { message: '请先在客户站点编辑中重新确认业务组。' }
  if (!site.healthy) return { message: '站点同步离线，请恢复夜莺连接后刷新。' }
  if (!groups.length) return { message: '暂无可授权的业务组，请核对夜莺同步和站点批准的业务组范围。' }
  return null
}

export function siteEnrollment(site, autoIssue = false) {
  return {
    id: site.vpnSiteId,
    name: site.name,
    tunnelAddress: site.tunnelAddress,
    localOrigin: site.localOrigin,
    remoteOrigin: site.remoteOrigin,
    accessExpiresAt: site.accessExpiresAt,
    autoConnect: true,
    autoIssue
  }
}

export function siteAccessState(site) {
  if (site.autoConnect) {
    if (!site.vpnSiteId) return { label: '待配置 VPN', tone: 'warning', hint: '去 VPN 配置为本客户分配地址，再获取接入码。' }
    if (!site.accessExpiresAt) return { label: '待配对', tone: 'info', hint: '在夜莺的 OpenVPN 客户端粘贴本站接入码。已有 VPN 连接也需完成一次站点配对。' }
    if (Date.parse(site.accessExpiresAt) <= Date.now()) return { label: '证书已过期', tone: 'danger', hint: '请核对原设备，重新生成接入码并配对。' }
    if (Date.parse(site.ingressCaExpiresAt) - Date.now() <= 90 * 86400000) return { label: '根证书将到期', tone: 'warning', hint: '请在到期前重新配对，核对新指纹并更新院内受管电脑的信任根。' }
    if (!site.oidcReady) return { label: '网关待注册', tone: 'warning', hint: '请检查 Keycloak 服务和客户端创建权限，点击「重试网关注册」。夜莺单点登录需要另行配置。' }
    if (!site.healthy) return { label: '同步离线', tone: 'warning', hint: '请检查夜莺连接服务、VPN 和中控连接状态。' }
  }
  if (!site.healthy) return { label: '同步离线', tone: 'warning', hint: '请检查站点同步服务和网络。' }
  if (site.readyVersion !== site.version) return { label: '待同步', tone: 'info', hint: '等待夜莺确认最新名册和访问授权。' }
  if (!site.gatewayHealthy) return { label: '网关未就绪', tone: 'warning', hint: '名册已同步，请检查 VPN 连通性和夜莺的受控 HTTPS 入口。' }
  return { label: '同步与网关正常', tone: 'success', hint: '夜莺已同步，远程网关探测通过。登录状态请在夜莺单独确认。' }
}

// New sites may inherit a VPN certificate without ever having received
// business credentials. Opening an existing site must never rotate its code.
export function shouldIssueOnOpen(site, status) {
  if (!site.autoIssue || !status?.available || status.codeExpiresAt || status.accessExpiresAt) return false
  return site.autoConnect ? status.autoConnect === true : !status.enrolled
}

export function codeNotice(activation, status, now = Date.now()) {
  if (!activation) return ''
  const until = Date.parse(activation.expiresAt)
  if (status && Date.parse(status.codeExpiresAt) !== until) {
    return status.accessExpiresAt && status.accessExpiresAt !== activation.previous
      ? '配对成功。连接服务将自动续签，请确认站点同步和网关状态。'
      : '接入码已使用、已过期或已被替换。请核对接入状态。'
  }
  return until > now ? '' : '接入码已过期，请刷新状态后重新生成。'
}
