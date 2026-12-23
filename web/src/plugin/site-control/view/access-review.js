// Describe impact from the same snapshot used by the versioned write.
export function impactSummary(grants) {
  const active = grants.filter((grant) => grant.active)
  const people = new Set(active.map((grant) => grant.personId))
  const channels = Object.entries({ web: 'Web', mobile: '小程序', notify: '告警通知' })
    .map(([id, name]) => [name, active.filter((item) => item.channel === id).length])
    .filter(([, count]) => count)
    .map(([name, count]) => name + ' ' + count + ' 项')
  if (!active.length) return '当前没有需要撤销的授权。'
  return '将撤销 ' + people.size + ' 人的 ' + active.length + ' 项授权（' + channels.join('、') + '）。恢复访问需重新授权。'
}

export function siteImpact(prior, values, grants) {
  const affected = grants.filter((grant) => grant.siteId === prior.id)
  const changes = []
  if (prior.consent !== values.consent) changes.push('院方约定')
  if (!prior.autoConnect) {
    if (prior.remoteOrigin !== values.remoteOrigin) changes.push('远程地址')
    if (prior.agentFingerprint !== values.agentFingerprint || prior.gatewayFingerprint !== values.gatewayFingerprint) changes.push('站点证书')
  }
  const ids = (list) => [...(list ?? [])].sort().join(',')
  const groupsChanged = ids(prior.approvedGroupIds) !== ids(values.approvedGroupIds)
  let scope = ''
  if (groupsChanged) {
    const describe = (list) => list?.length ? list.join('、') : '未指定'
    scope = '原批准组「' + describe(prior.approvedGroupIds) + '」，新批准组「' + describe(values.approvedGroupIds) + '」。'
    scope += values.approvedGroupIds?.length
      ? '员工 Web 只能从已批准且已同步的组中选组。'
      : '员工 Web 不可新签或续签。小程序和告警通知等适用渠道仍按全部已同步组核定范围，不会自动开通。'
  }
  if (changes.length) {
    const consent = prior.consent === values.consent ? '' : '原约定「' + prior.consent + '」，新约定「' + values.consent + '」。'
    return '修改' + changes.join('、') + '会撤销本站全部授权。' + consent + scope + impactSummary(affected)
  }
  if (groupsChanged) {
    return scope + '按业务组签发的 Web、小程序和告警通知授权将撤销。工程师的夜莺本地分配授权不变。' +
      impactSummary(affected.filter((grant) => grant.channel !== 'web' || grant.webScope !== 'site-local'))
  }
  return ''
}

export function batchPlan(people, grants, siteId, channel) {
  const prior = new Map(grants.filter((row) => row.siteId === siteId && row.channel === channel).map((row) => [row.personId, row]))
  const plan = { add: [], existing: [], revoked: [] }
  for (const person of people) {
    if (person.kind !== 'employee') continue
    const grant = prior.get(person.id)
    if (!grant) plan.add.push(person)
    else if (grant.active) plan.existing.push(person)
    else plan.revoked.push(person)
  }
  return plan
}

export function grantPeriod(row, now) {
  if (!row.active) return { tone: 'info', label: '已撤销' }
  if (Date.parse(row.endsAt) <= now) return { tone: 'info', label: '已过期' }
  if (Date.parse(row.startsAt) > now) return { tone: 'warning', label: '未生效' }
  return { tone: 'success', label: '期限内' }
}

export function grantAccess(row, site, stale) {
  if (stale || !site) return '状态未知，请刷新'
  if (row.accessState === 'employee-scope') return '员工业务组待确认'
  if (row.accessState === 'inactive') return '暂不可用'
  if (!site.healthy) return '同步离线'
  if (row.mappingFailed) return '夜莺账号关联失败'
  if (row.channel === 'web' && !site.gatewayHealthy) return '网关未就绪'
  const states = { disabled: '渠道未启用', offline: '同步离线', 'mapping-error': '账号关联失败', gateway: '网关未就绪', syncing: '待同步', scope: '范围待核对', synced: '已同步' }
  return states[row.accessState] ?? (row.synced ? '已同步' : '待同步')
}

export function webGrantPlan(form, site, kind) {
  const engineer = form.target !== 'customer' && kind === 'engineer'
  const employee = form.channel === 'web' && !engineer
  const local = Boolean(form.channel === 'web' && engineer &&
    (form.webScope === 'site-local' || form.convertToLocal || (!form.id && site?.localWebScopeReady)))
  const approved = site?.approvedGroupIds ?? []
  let available = site?.groupIds ?? []
  if (approved.length) available = available.filter(id => approved.includes(id))
  if (employee && (site?.scopeReviewRequired || !approved.length)) available = []
  const individual = employee && form.target === 'person' && kind === 'employee'
  const choosing = individual && (!form.id || Boolean(form.updateScope))
  let groups = available
  if (individual) {
    const selection = (choosing ? form.selectedGroupIds : form.groupIds) ?? []
    const valid = (choosing || (!form.webScope && form.accessState !== 'employee-scope')) &&
      selection.length > 0 && new Set(selection).size === selection.length && selection.every(id => available.includes(id))
    groups = valid ? [...selection].sort((a, b) => a - b) : []
  } else if (form.id && !form.updateScope) {
    groups = available.filter(id => form.groupIds?.includes(id))
  }
  return { local, employee, individual, choosing, available, groups }
}
