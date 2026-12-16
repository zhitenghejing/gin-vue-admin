import { ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { getEmployeeWechatBindings, getUserWechatBindings, unlinkUserWechatBinding, unlinkWechatBinding } from '../api/site-control.js'

function useBindingQuery(fetchBindings, indexBindings) {
  const mobileLinks = ref(new Map())
  const querying = ref(false)
  const failed = ref(false)
  const unlinking = ref('')
  let request = 0

  async function refreshBindings() {
    const current = ++request
    querying.value = true
    failed.value = false
    try {
      const result = await fetchBindings()
      if (current !== request) return
      if (result.code === 0 && Array.isArray(result.data)) {
        mobileLinks.value = indexBindings(result.data)
      } else failed.value = true
    } catch {
      if (current === request) failed.value = true
    } finally {
      if (current === request) {
        if (failed.value) mobileLinks.value.clear()
        querying.value = false
      }
    }
  }

  return { mobileLinks, querying, failed, refreshBindings, unlinking }
}

export function useWechatBindings() {
  const state = useBindingQuery(getEmployeeWechatBindings, (rows) => new Map(rows.map((row) => [row.personId, row.version])))
  const { mobileLinks, querying, refreshBindings, unlinking } = state

  async function unlink(person, customer) {
    const version = mobileLinks.value.get(person.id)
    if (unlinking.value || querying.value || !version) return
    const name = person.username ? `${person.name}（${person.username}）` : person.name
    try {
      await ElMessageBox.confirm(
        `确认解除「${customer}」员工 ${name} 的微信绑定吗？该微信的免密登录将失效，员工账号和站点授权保留。`,
        '解除微信绑定',
        { type: 'warning', confirmButtonText: '确认解绑', cancelButtonText: '取消' }
      )
    } catch {
      return
    }
    if (unlinking.value) return
    unlinking.value = person.id
    try {
      const res = await unlinkWechatBinding({ tenantId: person.tenantId, personId: person.id, version })
      if (res.code === 0) ElMessage.success('已解除微信绑定')
    } finally {
      await refreshBindings()
      unlinking.value = ''
    }
  }

  return { ...state, unlink }
}

export function useUserWechatBindings(currentUsers) {
  const state = useBindingQuery(() => {
    const ids = currentUsers().map((row) => row.ID)
    return ids.length ? getUserWechatBindings(ids) : { code: 0, data: [] }
  }, (rows) => {
    const byUser = new Map()
    for (const row of rows) {
      if (!byUser.has(row.userId)) byUser.set(row.userId, [])
      byUser.get(row.userId).push(row)
    }
    return byUser
  })
  const { querying, refreshBindings, unlinking } = state

  async function unlink(user, link) {
    if (unlinking.value || querying.value || link.userId !== user.ID || !link.version) return
    const method = link.method === 'local' ? '本地账号' : '统一登录账号'
    try {
      await ElMessageBox.confirm(
        `确认解除内部用户「${user.userName}」的${method}与微信的绑定吗？该微信的免密登录将失效，用户账号、角色和站点授权保留。`,
        '解除微信绑定',
        { type: 'warning', confirmButtonText: '确认解绑', cancelButtonText: '取消' }
      )
    } catch {
      return
    }
    if (unlinking.value) return
    unlinking.value = link.version
    try {
      const { userId, method, version } = link
      const res = await unlinkUserWechatBinding({ userId, method, version })
      if (res.code === 0) ElMessage.success('已解除微信绑定')
    } finally {
      await refreshBindings()
      unlinking.value = ''
    }
  }

  return { ...state, unlink }
}
