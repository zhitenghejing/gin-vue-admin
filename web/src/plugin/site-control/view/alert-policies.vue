<template>
  <div v-loading="loading" class="policy-page">
    <header class="heading">
      <h2><el-icon><Setting /></el-icon> 报警策略</h2>
      <div class="tools">
        <PhoneLibrary />
        <el-button type="primary" :icon="Plus" :disabled="!settings || saving || !available.length" @click="openAdd">添加策略</el-button>
      </div>
    </header>
    <template v-if="settings">
      <el-empty v-if="!configured.length" :description="available.length ? '暂无报警策略' : '请先在托管中控添加客户'" />
      <div v-else class="workspace">
        <aside>
          <div class="roster-title"><b>客户策略</b><span>{{ configured.length }}</span></div>
          <el-input v-model="query" :prefix-icon="Search" clearable placeholder="搜索客户" />
          <nav>
            <button
              v-for="tenant in matches" :key="tenant.id" :class="{ active: draft?.tenantId === tenant.id }"
              type="button" :disabled="saving" @click="selectTenant(tenant.id)"
            >
              <strong :title="tenant.name">{{ tenant.name }}</strong>
              <span>
                <i :class="{ enabled: policies.get(tenant.id).enabled }" />
                {{ policies.get(tenant.id).enabled ? '开启' : '禁用' }}
              </span>
            </button>
          </nav>
          <el-empty v-if="!matches.length" :image-size="65" description="没有匹配的客户" />
        </aside>
        <main v-if="draft">
          <el-form label-position="top" :disabled="saving" @submit.prevent>
            <div class="between top">
              <h3>{{ currentName }}</h3>
              <div class="toggle">
                <small v-if="dirty && !draft.enabled">开启时一并保存当前配置</small>
                <el-switch
                  :model-value="draft.enabled" active-text="启用策略" aria-label="启用策略"
                  :loading="toggling" :disabled="saving || loading" @change="togglePolicy"
                />
              </div>
            </div>
            <el-alert v-if="prior?.mode === 'call123-preview'" type="error" :closable="false" title="旧策略迁移失败，请核对接口并重新填写口令后保存。" />
            <el-alert v-if="replacing" type="warning" :closable="false" title="保存后将替换原每周排班，请先核对联系人。" />
            <section class="gateway-section">
              <h4 class="section-title"><el-icon><Phone /></el-icon>报警电话接口
                <small v-if="settings.lastCallback?.[draft.tenantId]" class="last-receipt">
                  最近回调 {{ new Date(settings.lastCallback[draft.tenantId]).toLocaleString('zh-CN', { hour12: false, timeZone: 'Asia/Shanghai' }) }}
                </small>
              </h4>
              <CallGatewayFields
                v-model="draft.gateway" v-model:password="draft.gatewayPassword"
                :callback-url="settings.callbackUrl" :keep-secret="keepSecret"
              />
            </section>
            <AfterHoursPolicy
              :key="draft.tenantId" ref="editor" v-model="draft.afterHours"
              :engineers="contacts" :calendars="settings.calendars" :saving="saving"
              :save-exceptions="saveExceptions" @refresh="refreshContacts"
            />
          </el-form>
          <footer>
            <el-button v-if="prior" class="remove" type="danger" link :disabled="saving" @click="removePolicy">删除策略</el-button>
            <el-button :disabled="saving" @click="editor.open()">策略试算</el-button>
            <TestDial
              :key="draft.tenantId" :tenant-name="currentName" :policy="draft" :settings="settings"
              :disabled="saving" :keep-secret="keepSecret"
            />
            <el-button :disabled="saving" @click="reload">重新加载</el-button>
            <el-button type="primary" :disabled="!dirty && !!prior" :loading="saving" @click="save()">保存策略</el-button>
          </footer>
        </main>
      </div>
      <el-dialog v-model="addOpen" title="添加客户报警策略" width="min(450px, 94vw)" destroy-on-close>
        <el-select v-model="addition" filterable placeholder="选择尚未配置策略的客户">
          <el-option v-for="t in available" :key="t.id" :value="t.id" :label="t.name" />
        </el-select>
        <template #footer>
          <el-button @click="addOpen = false">取消</el-button>
          <el-button type="primary" :disabled="!addition || saving" :loading="saving" @click="add">添加策略</el-button>
        </template>
      </el-dialog>
    </template>
    <el-empty v-else-if="!loading" description="策略加载失败"><el-button @click="load()">重试</el-button></el-empty>
  </div>
</template>
<script setup>
import { computed, ref, shallowRef, onMounted, provide } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { Phone, Plus, Search, Setting } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import CallGatewayFields from './call-gateway-fields.vue'
import PhoneLibrary from './phone-library.vue'
import { libraryRevision } from './dial-plan.js'
import TestDial from './test-dial.vue'
import { delaySchedule } from './on-call-delay.js'
import AfterHoursPolicy from './after-hours-policy.vue'
import { getOnCall, saveOnCall, adjustOnCall, deleteOnCall } from '../api/site-control.js'

defineOptions({ name: 'SiteControlAlertPolicies' })
provide(libraryRevision, ref(0))
const settings = shallowRef(null)
const policies = computed(() => new Map(settings.value?.policies?.map((p) => [p.tenantId, p])))
const loading = ref(false)
const saving = ref(false)
const toggling = ref(false)
const addOpen = ref(false)
const addition = ref('')
const query = ref('')
const editor = ref()
const draft = ref(null)
const original = ref('')
const dirty = computed(() => Boolean(draft.value) && JSON.stringify(draft.value) !== original.value)
const prior = computed(() => policies.value.get(draft.value?.tenantId))
const contacts = computed(() => (settings.value?.engineers || []).filter((e) => e.tenantId === draft.value?.tenantId))
const replacing = computed(() => draft.value?.afterHours && prior.value?.shifts?.length)
const currentName = computed(() => settings.value.tenants.find((t) => t.id === draft.value?.tenantId)?.name)
const available = computed(() => (settings.value?.tenants || []).filter((t) => !policies.value.has(t.id)))
const configured = computed(() => (settings.value?.tenants || []).filter((t) => policies.value.has(t.id)))
const matches = computed(() => configured.value.filter((t) => t.name.toLowerCase().includes(query.value.trim().toLowerCase())))
const keepSecret = computed(() => Boolean(prior.value?.gateway && prior.value.gateway.entid === draft.value.gateway.entid &&
  prior.value.gateway.endpoint === draft.value.gateway.endpoint && prior.value.mode === 'call123'))

function hours(contacts = []) {
  return {
    days: [1, 2, 3, 4, 5], start: '09:00', end: '18:00', exceptions: {}, delayMinutes: 5, delaySeconds: 0, delayPeriods: [],
    contacts: contacts.map((c, index) => ({ ...c, level: Math.min(index + 1, 4) }))
  }
}
function loadDraft(tenantId) {
  const policy = structuredClone(policies.value.get(tenantId))
  if (!policy.gateway || !policy.afterHours || policy.mode !== 'call123') {
    policy.enabled = false
  }
  policy.gateway ||= { endpoint: settings.value.endpoints[0], entid: '', callid: '' }
  policy.gateway.ttscontent ||= 'warn'
  policy.gateway.callback ||= settings.value.callbackUrl
  policy.afterHours ||= hours(policy.shifts?.[0]?.contacts)
  policy.afterHours.contacts = (policy.afterHours.contacts || [])
    .map((c, index) => ({ ...c, level: c.level || index + 1 }))
    .filter((c) => c.engineerId || c.employeeId || c.name || c.phone)
  policy.afterHours.exceptions ||= {}
  policy.afterHours.days ||= []
  policy.afterHours.delayMinutes ??= 5
  policy.afterHours.delaySeconds ??= 0
  policy.afterHours.delayPeriods ||= []
  draft.value = policy
  original.value = JSON.stringify(policy)
}
async function refreshContacts() {
  const result = await getOnCall()
  if (result.code !== 0) return
  settings.value = { ...settings.value, engineers: result.data.engineers }
  ElMessage.success('已刷新责任人名单，保留当前策略草稿')
}
async function load(selected) {
  loading.value = true
  try {
    const result = await getOnCall()
    if (result.code !== 0) return
    settings.value = result.data
    const tenant = configured.value.find((t) => t.id === selected) || configured.value[0]
    if (tenant) loadDraft(tenant.id)
    else draft.value = null
  } catch {
    // The shared request handler displays transport errors.
  } finally {
    loading.value = false
  }
}
async function canDiscard() {
  if (saving.value) return false
  if (!dirty.value) return true
  return ElMessageBox.confirm('当前修改尚未保存，离开后将丢失。', '放弃修改？', { confirmButtonText: '放弃修改', cancelButtonText: '继续编辑' }).then(() => true, () => false)
}
onBeforeRouteLeave(() => !saving.value && canDiscard())
onMounted(() => load())
async function selectTenant(id) {
  if (draft.value?.tenantId !== id && await canDiscard()) loadDraft(id)
}
async function reload() {
  if (await canDiscard()) await load(draft.value.tenantId)
}
function openAdd() {
  addition.value = ''
  addOpen.value = true
}
async function add() {
  const tenantId = addition.value
  if (!tenantId || !(await canDiscard())) return
  saving.value = true
  try {
    const created = await saveOnCall({ tenantId, version: 0, enabled: false, afterHours: hours() })
    if (created.code !== 0) return
    addOpen.value = false
    query.value = ''
    await load(tenantId)
  } finally {
    saving.value = false
  }
}
async function removePolicy() {
  if (!prior.value || saving.value) return
  const { tenantId, version } = prior.value
  saving.value = true
  try {
    await ElMessageBox.confirm(
      '将删除「' + currentName.value + '」的策略和接口配置，停止后续拨号。历史记录会保留。',
      '删除报警策略？', { type: 'error', confirmButtonText: '删除策略', confirmButtonType: 'danger', cancelButtonText: '取消' }
    )
    if ((await deleteOnCall({ tenantId, version })).code !== 0) return
    ElMessage.success('已删除策略并取消后续拨号')
    original.value = ''
    draft.value = null
    query.value = ''
    settings.value = { ...settings.value, policies: settings.value.policies.filter((p) => p.tenantId !== tenantId) }
    if (configured.value.length) loadDraft(configured.value[0].id)
  } catch {
    // Cancellation leaves the policy unchanged.
  } finally {
    saving.value = false
  }
}
async function adjust(patch) {
  if (saving.value || loading.value || !prior.value) return false
  const current = prior.value
  saving.value = true
  try {
    const result = await adjustOnCall({ tenantId: current.tenantId, version: current.version, ...patch })
    if (result.code !== 0) return false
    // Merge just the committed fields. Keep in-progress phone and schedule edits local.
    const baseline = JSON.parse(original.value)
    const saved = structuredClone(current)
    for (const policy of [saved, baseline, draft.value]) {
      policy.version = result.data.version
      if (patch.exceptions) policy.afterHours.exceptions = { ...patch.exceptions }
      else policy.enabled = patch.enabled
    }
    original.value = JSON.stringify(baseline)
    settings.value = { ...settings.value, policies: settings.value.policies.map((p) => p === current ? saved : p) }
    return true
  } catch {
    return false
  } finally {
    saving.value = false
  }
}
async function saveExceptions(exceptions) {
  if (replacing.value) return ElMessage.warning('请先保存新版策略')
  if (!await adjust({ exceptions })) return false
  ElMessage.success('已更新调班调休')
  return true
}
async function togglePolicy(enabled) {
  if (saving.value || toggling.value || loading.value) return
  toggling.value = true
  try {
    if (enabled && dirty.value) {
      await save(true)
    } else if (await adjust({ enabled })) {
      ElMessage.success(enabled ? '策略已开启' : '策略已禁用')
    }
  } finally {
    toggling.value = false
  }
}
async function save(activate = false) {
  if (saving.value || !draft.value) return
  const p = { ...draft.value, enabled: activate || draft.value.enabled }
  const { entid, callid, endpoint, callback } = p.gateway
  // Keep the environment default dynamic when saving unrelated changes.
  const customCallback = callback === settings.value.callbackUrl ? '' : callback
  const configuredGateway = !!(p.enabled || prior.value?.gateway || entid || callid || customCallback || p.gatewayPassword)
  if (configuredGateway && (!entid || !callid || !endpoint || (!keepSecret.value && !p.gatewayPassword))) {
    return ElMessage.warning('请填写完整的客户接口参数')
  }
  const { contacts, start, end } = p.afterHours
  if (start >= end) return ElMessage.warning('请检查工作时间')
  const { error } = delaySchedule(p.afterHours)
  if (error) return ElMessage.warning(error)
  if (p.enabled && !contacts.length) return ElMessage.warning('请至少选择一位责任工程师')
  if (p.enabled && contacts.some((c) => !c.name || !/^\+?[0-9]{7,15}$/.test(c.phone))) return ElMessage.warning('请填写责任人姓名和有效号码')
  const numbers = contacts.filter((c) => c.phone).map((c) => c.level + '/' + c.phone.replace(/^\+/, '').replace(/^(?:86|0)(?=1[3-9]\d{9}$)/, ''))
  if (new Set(numbers).size !== numbers.length) return ElMessage.warning('同一级电话号码不可重复')
  saving.value = true
  try {
    if (!activate) {
      const message = '更新「' + currentName.value + '」的策略' + (p.enabled ? '，并取消当前待拨任务。' : '，保持禁用。')
      await ElMessageBox.confirm(message, '保存策略？', { confirmButtonText: '保存策略', cancelButtonText: '取消' })
    }
    const result = await saveOnCall({ ...p, gateway: configuredGateway ? { ...p.gateway, callback: customCallback } : undefined })
    if (result.code !== 0) return
    delete draft.value.gatewayPassword
    draft.value.enabled = p.enabled
    original.value = JSON.stringify(draft.value)
    ElMessage.success(activate ? '已保存并开启策略' : '策略已保存')
    await load(p.tenantId)
  } catch {
    // Cancellation keeps the draft open.
  } finally {
    saving.value = false
  }
}
</script>
<style scoped>
.policy-page { color:var(--el-text-color-primary); font-size:14px; }
.heading, .between, footer, h2 { display:flex; align-items:center; flex-wrap:wrap; gap:10px; }
.heading, .between { justify-content:space-between; }
.tools { display: flex; align-items: center; gap: 10px; }
.tools :deep(.el-button) { margin: 0; }
.heading { margin:0 0 16px; }
h2, h3, b { font-weight:600; }
h2 { font-size:18px; }
h3 { font-size:18px; line-height: 28px; }
h2 .el-icon, .section-title .el-icon { color: var(--el-color-primary); }
.section-title { display: flex; align-items: center; gap: 8px; font-size: 15px; font-weight: 600; line-height: 24px; }
.section-title .el-icon { font-size: 17px; }
.roster-title { display:flex; align-items:center; gap:8px; margin:0 0 14px 2px; }
.roster-title span { border-radius: 6px; padding: 1px 7px; background:var(--el-fill-color); color:var(--el-text-color-secondary); font-size:12px; }

.workspace { display:grid; grid-template-columns:222px minmax(0,1fr); gap:16px; align-items:start; }
main, aside { padding:18px 24px 0; background:var(--el-bg-color); border-radius:12px; border:1px solid var(--el-border-color-lighter); min-width:0; }
aside { position:sticky; top:12px; padding:16px; }
nav { margin-top:10px; max-height:60vh; overflow-y:auto; }
nav button { display:flex; align-items:center; justify-content:space-between; gap:8px; width:100%; text-align:left; border:none; font-size:14px; padding:12px; border-radius:6px; background:transparent; color:inherit; cursor:pointer; }
nav button:hover { background:var(--el-fill-color-light); }
nav button.active { box-shadow:inset 3px 0 0 var(--el-color-primary); background:var(--el-color-primary-light-9); color:var(--el-color-primary); }
nav strong { min-width:0; text-overflow:ellipsis; white-space:nowrap; overflow:hidden; }
nav span { flex:none; display:flex; align-items:center; gap:4px; font-size:12px; color:var(--el-text-color-secondary); }
nav span:has(.enabled) { color:var(--el-color-success); }
.toggle { display:flex; align-items:center; gap:10px; }
.toggle small { font-size:12px; color:var(--el-text-color-secondary); }
nav i { display:inline-block; height:7px; width:7px; background:var(--el-color-info); border-radius:50%; }
nav i.enabled { background:var(--el-color-success); }
.top { padding-bottom:12px; border-bottom:1px solid var(--el-border-color-lighter); }
.last-receipt { margin-left: auto; font-size: 12px; font-weight: 400; color: var(--el-text-color-secondary); }
.gateway-section { padding:18px 0 20px; border-bottom:1px solid var(--el-border-color-lighter); }
footer { position:sticky; bottom:0; padding:14px 0; border-top:1px solid var(--el-border-color-lighter); justify-content:flex-end; background:var(--el-bg-color); z-index:3; }
footer .remove { margin-right:auto; }
footer .el-button + .el-button { margin:0; }
@media(max-width:900px) {
  .workspace { grid-template-columns:1fr; }
  aside { position:static; }
  nav { display:flex; overflow:auto; }
  nav button { min-width:152px; }
  main { padding:14px 14px 0; }
}
</style>
