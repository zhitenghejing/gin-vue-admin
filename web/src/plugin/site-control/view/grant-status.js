const messages = new Map([
  ['site-offline', '站点心跳异常，请联系站点管理员'],
  ['gateway-offline', '远程网关不可用，请联系管理员'],
  ['version-pending', '等待站点接收最新授权'],
  ['grant-pending', '站点尚未确认此授权，请核对院内账号与权限'],
  ['local-scope-pending', '请联系管理员核对院内权限配置和网关支持'],
  ['group-unavailable', '请联系管理员核对已批准的业务组']
])

export function grantHint(row, state, fallback) {
  if (state !== 'offline' && state !== 'syncing') return fallback
  return messages.get(row.pendingReason) ?? fallback
}

// Only refresh the list. Never retry a launch or infer readiness from time.
export function shouldRefreshGrants(rows, now, attempts) {
  return attempts < 12 && rows.some(row =>
    row.state === 'syncing' && Date.parse(row.endsAt) > now &&
    ['version-pending', 'grant-pending'].includes(row.pendingReason)
  )
}
