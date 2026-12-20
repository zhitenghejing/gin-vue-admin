const appIdPattern = /^wx[A-Za-z0-9]{16}$/

export function newTemplate() {
  return { id: '', summaryField: 'thing1', includeRuleName: false }
}

export function channelDraft(app, miniAppId = '') {
  return {
    originalAppId: app?.appId || '', appId: app?.appId || '',
    enabled: app?.enabled ?? true, hasSecret: Boolean(app?.hasSecret), secret: '',
    label: app?.label || '', miniAppId: app?.miniAppId || miniAppId,
    templates: app?.templates?.map(item => ({ ...item })) || [newTemplate()]
  }
}

export function channelPayload(draft, version, official) {
  const appId = draft.appId.trim()
  const secret = draft.secret.trim()
  if (!appIdPattern.test(appId)) throw new Error('请填写 wx 开头的 18 位 AppID')
  if (!secret && (appId !== draft.originalAppId || !draft.hasSecret)) {
    throw new Error('请填写此 AppID 对应的 AppSecret')
  }
  const payload = { version, enabled: draft.enabled, appId, originalAppId: draft.originalAppId }
  if (secret) {
    if (!/^[A-Za-z0-9]{32}$/.test(secret)) throw new Error('AppSecret 应为 32 位字母或数字')
    payload.secret = secret
  }
  if (official) {
    payload.label = draft.label.trim()
    payload.miniAppId = draft.miniAppId.trim()
    if (!payload.label || !appIdPattern.test(payload.miniAppId)) throw new Error('请填写公众号名称和关联小程序 AppID')
    const ids = new Set()
    payload.templates = draft.templates.map(item => {
      const id = item.id.trim()
      const summaryField = item.summaryField.trim()
      if (!id || ids.has(id)) throw new Error('模板 ID 不能为空或重复')
      ids.add(id)
      if (!/^(keyword|thing|first)\d{0,3}$/.test(summaryField)) throw new Error('请填写有效摘要字段，例如 thing1')
      return { id, summaryField, includeRuleName: Boolean(item.includeRuleName) }
    })
    if (!payload.templates.length) throw new Error('请至少添加一个告警模板')
  }
  return payload
}

export function channelSettingsState(result) {
  return {
    data: result.status === 'fulfilled' && result.value?.code === 0 ? result.value.data : null,
    unavailable: result.status === 'rejected' && result.reason?.response?.status === 404
  }
}
