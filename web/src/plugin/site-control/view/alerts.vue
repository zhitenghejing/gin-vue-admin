<template>
  <section class="gva-table-box alert-page">
    <header class="alert-heading">
      <h2><el-icon><Bell /></el-icon> 报警历史</h2>
      <div v-if="!readOnly" class="alert-actions">
        <el-button :icon="Connection" @click="openSetup">夜莺接入</el-button>
      </div>
    </header>

    <el-alert v-if="readOnly" title="仅显示当前有效派工客户的报警；未派工时列表为空。" type="info" :closable="false" />
    <el-form class="alert-filters" aria-label="报警筛选" @submit.prevent="search">
      <el-input
        v-model="filter.q" :prefix-icon="Search" clearable maxlength="120"
        class="alert-keyword" aria-label="搜索报警"
        placeholder="搜索客户、站点、设备或报警内容" @clear="search"
      />
      <el-select v-model="filter.severity" clearable placeholder="报警级别" aria-label="报警级别" @change="search">
        <el-option v-for="level in alertSeverities" :key="level.value" :label="level.label" :value="level.value" />
      </el-select>
      <el-select v-model="filter.status" clearable placeholder="故障状态" aria-label="故障状态" @change="search">
        <el-option label="未恢复" value="firing" />
        <el-option label="已恢复" value="recovered" />
      </el-select>
      <el-select v-model="filter.read" clearable placeholder="阅读状态" aria-label="阅读状态" @change="search">
        <el-option label="未读" value="unread" />
        <el-option label="已读" value="read" />
      </el-select>
      <el-date-picker
        v-model="period" type="daterange" start-placeholder="报警开始日期" end-placeholder="报警结束日期"
        range-separator="至" @change="search"
      />
      <el-button type="primary" native-type="submit">查询</el-button>
      <el-button @click="reset">重置</el-button>
    </el-form>

    <div class="alert-actions">
      <el-button v-if="!readOnly" :disabled="!unreadSelected.length" :loading="marking" :icon="CircleCheck" @click="markRead(unreadSelected)">
        标记已读<span v-if="unreadSelected.length">（{{ unreadSelected.length }}）</span>
      </el-button>
      <el-button :icon="Refresh" :loading="loading" @click="load">刷新</el-button>
    </div>

    <el-table
      v-loading="loading" :data="records" row-key="id" empty-text="暂无匹配的报警历史"
      @selection-change="selected = $event"
    >
      <el-table-column v-if="!readOnly" type="selection" width="44" :selectable="(row) => !row.readAt" />
      <el-table-column label="客户 / 发送站点" min-width="158" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.customerName }}</div>
          <div class="alert-secondary">{{ row.siteName || row.siteId.slice(0, 8) }} · {{ ingressName(row.lastIngress) }}</div>
        </template>
      </el-table-column>
      <el-table-column label="设备" min-width="142" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.deviceName || row.deviceIdent || '—' }}</div>
          <div v-if="row.deviceIdent && row.deviceIdent !== row.deviceName" class="alert-secondary">{{ row.deviceIdent }}</div>
        </template>
      </el-table-column>
      <el-table-column label="报警级别" width="104">
        <template #default="{ row }">
          <el-tag :type="row.severity === 1 ? 'danger' : 'warning'" size="small">{{ severityText(row) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="故障状态" width="104">
        <template #default="{ row }">
          <span class="fault-state" :class="{ recovered: row.recoveredAt }">{{ statusText(row) }}</span>
        </template>
      </el-table-column>
      <el-table-column label="报警时间" width="152">
        <template #default="{ row }">{{ eventTime(row.triggeredAt) }}</template>
      </el-table-column>
      <el-table-column label="恢复时间" width="152">
        <template #default="{ row }">{{ eventTime(row.recoveredAt) }}</template>
      </el-table-column>
      <el-table-column label="报警内容" min-width="165" show-overflow-tooltip>
        <template #default="{ row }"><span :class="{ 'alert-unread': !row.readAt }">{{ row.summary }}</span></template>
      </el-table-column>
      <el-table-column label="报警电话" width="138" fixed="right">
        <template #default="{ row }">
          <button v-if="row.calls?.length" type="button" class="call-link" @click="openAlert(row)">
            <span><el-icon><Phone /></el-icon>{{ row.callMode === 'call123-preview' ? '模拟记录' : row.calls.some(c => c.callId) ? '已打电话' : '未拨出' }}</span>
            <small>{{ row.callMode === 'call123-preview' ? '未实际拨号' : callSummary(row) }}</small>
          </button>
          <span v-else-if="row.callStatus" class="call-state" :class="'is-' + callType(row.callStatus)">{{ CALL_LABELS[row.callStatus] }}</span>
          <span v-else class="alert-secondary">—</span>
        </template>
      </el-table-column>
      <el-table-column prop="handlerName" label="处理人" min-width="110" show-overflow-tooltip>
        <template #default="{ row }">{{ row.handlerName || '—' }}</template>
      </el-table-column>
      <el-table-column label="操作" width="64" fixed="right">
        <template #default="{ row }">
          <el-button type="primary" link @click="openAlert(row)">详情</el-button>
        </template>
      </el-table-column>
    </el-table>

    <el-pagination
      class="alert-pagination" :current-page="page" :page-size="pageSize" :page-sizes="[20, 50, 100]"
      :total="total" layout="total, sizes, prev, pager, next" @current-change="changePage" @size-change="changeSize"
    />

    <el-drawer v-model="detailOpen" title="报警详情" size="min(590px, 95vw)" destroy-on-close>
      <template v-if="detail">
        <div class="alert-detail-title">
          <el-tag :type="detail.severity === 1 ? 'danger' : 'warning'">{{ severityText(detail) }}</el-tag>
          <span class="fault-state" :class="{ recovered: detail.recoveredAt }">{{ statusText(detail) }}</span>
          <el-tag v-if="!detail.readAt" type="info" effect="plain">未读</el-tag>
        </div>
        <h3 class="alert-summary">{{ detail.summary }}</h3>
        <section v-if="detail.calls?.length || detail.callStatus" class="call-detail">
          <div class="call-heading">
            <h3><el-icon><Phone /></el-icon>{{ detail.callMode === 'call123-preview' ? '模拟记录' : detail.calls?.length ? '拨打记录' : '报警电话' }}
              <small v-if="detail.calls?.length">{{ detail.calls.length }} 条</small>
            </h3>
            <el-tag v-if="detail.callMode === 'call123-preview'" size="small" type="warning">未实际拨号</el-tag>
            <el-tag v-if="detail.callStatus" :type="callType(detail.callStatus)" size="small">{{ CALL_LABELS[detail.callStatus] }}</el-tag>
            <el-button link :icon="Refresh" :loading="loading" aria-label="刷新拨号记录" @click="load">刷新</el-button>
          </div>
          <OnCallHistory :alarm="detail" />
        </section>
        <el-descriptions :column="2" border>
          <el-descriptions-item label="客户">{{ detail.customerName }}</el-descriptions-item>
          <el-descriptions-item label="设备">{{ detail.deviceName || '—' }}</el-descriptions-item>
          <el-descriptions-item label="发送站点" :span="2">{{ detail.siteName || '—' }} · {{ detail.siteId }}</el-descriptions-item>
          <el-descriptions-item label="首次入口">{{ ingressName(detail.firstIngress) }}</el-descriptions-item>
          <el-descriptions-item label="最近入口">{{ ingressName(detail.lastIngress) }}</el-descriptions-item>
          <el-descriptions-item label="设备标识">{{ detail.deviceIdent || '—' }}</el-descriptions-item>
          <el-descriptions-item label="设备类型">{{ detail.deviceType || '—' }}</el-descriptions-item>
          <el-descriptions-item label="报警时间">{{ eventTime(detail.triggeredAt) }}</el-descriptions-item>
          <el-descriptions-item label="恢复时间">{{ eventTime(detail.recoveredAt) }}</el-descriptions-item>
          <el-descriptions-item label="持续时间">{{ duration(detail) }}</el-descriptions-item>
          <el-descriptions-item label="触发值">{{ detail.triggerValue || '—' }}</el-descriptions-item>
          <el-descriptions-item label="处理人" :span="2">{{ detail.handlerName || '—' }}</el-descriptions-item>
          <el-descriptions-item label="规则" :span="2">{{ detail.ruleName }}</el-descriptions-item>
        </el-descriptions>
        <p v-if="detail.details && detail.details !== detail.summary" class="alert-detail-text">{{ detail.details }}</p>

        <div class="alert-handling">
          <h3>处理记录</h3>
          <p v-if="detail.handledAt" class="alert-secondary">{{ detail.handlerName }} · {{ formatDate(detail.handledAt) }}</p>
          <el-descriptions v-if="readOnly" :column="1">
            <el-descriptions-item label="故障原因">{{ detail.rootCause || '—' }}</el-descriptions-item>
            <el-descriptions-item label="处理说明">{{ detail.handling || '—' }}</el-descriptions-item>
            <el-descriptions-item label="后续建议">{{ detail.followUp || '—' }}</el-descriptions-item>
          </el-descriptions>
          <el-form v-if="!readOnly" label-position="top" @submit.prevent="saveHandling">
            <el-form-item label="故障原因">
              <el-input v-model="handling.rootCause" maxlength="255" />
            </el-form-item>
            <el-form-item label="处理说明" required>
              <el-input v-model="handling.handling" type="textarea" :rows="3" maxlength="2000" />
            </el-form-item>
            <el-form-item label="后续建议">
              <el-input v-model="handling.followUp" type="textarea" :rows="2" maxlength="2000" />
            </el-form-item>
            <el-button type="primary" native-type="submit" :disabled="!handling.handling.trim()" :loading="saving">保存处理记录</el-button>
            <el-button v-if="!detail.readAt" :loading="marking" @click="markRead([detail.id])">标记已读</el-button>
          </el-form>
        </div>
      </template>
    </el-drawer>

    <el-dialog v-model="setupOpen" title="夜莺接入" width="min(580px, 94vw)" destroy-on-close @closed="token = ''">
      <el-form label-position="top" @submit.prevent="generateToken">
        <p class="alert-secondary setup-note">在夜莺「2.0平台推送」中，选择下方一个地址填入「GVA 报警接收地址」。</p>
        <el-form-item label="公网域名 · 报警接收地址">
          <el-input v-if="webhookURL" ref="urlInput" :model-value="webhookURL" readonly>
            <template #append><el-button @click="copy(webhookURL, urlInput)">复制地址</el-button></template>
          </el-input>
          <span v-else class="alert-secondary">{{ sourcesLoading ? '正在读取接入配置' : '未获取到公网 HTTPS 地址，请检查接入配置' }}</span>
        </el-form-item>
        <el-form-item label="VPN 隧道 · 报警接收地址">
          <el-input v-if="vpnWebhookURL" ref="vpnUrlInput" :model-value="vpnWebhookURL" readonly>
            <template #append><el-button @click="copy(vpnWebhookURL, vpnUrlInput)">复制地址</el-button></template>
          </el-input>
          <span v-else class="alert-secondary">{{ vpnHint || (sourcesLoading ? '正在读取接入配置' : '读取接入配置失败，请重试') }}</span>
          <span v-if="vpnWebhookURL.startsWith('http://')" class="alert-secondary">仅通过 VPN 隧道使用此 HTTP 地址，公网请使用上方 HTTPS 地址。</span>
        </el-form-item>
        <el-form-item label="发送站点">
          <el-select
            v-model="source" filterable placeholder="选择客户和夜莺发送站点" :loading="sourcesLoading"
            no-data-text="请先登记业务站点或关联客户 VPN" class="!w-full" @change="token = ''"
          >
            <el-option v-for="item in sources" :key="item.siteId" :value="item.siteId" :label="item.label" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="token" label="GVA 站点报警令牌">
          <el-input ref="tokenInput" :model-value="token" readonly autocomplete="off">
            <template #append><el-button @click="copy(token, tokenInput)">复制令牌</el-button></template>
          </el-input>
          <span class="alert-secondary">令牌仅显示一次。直接粘贴到夜莺同名字段，无需添加 Bearer 前缀。</span>
        </el-form-item>
        <p class="alert-secondary setup-note">每个站点使用独立令牌，公网和 VPN 共用。请勿跨站复制。</p>
        <el-button type="primary" native-type="submit" :disabled="!source" :loading="generating">{{ token ? '重新生成令牌' : '生成上报令牌' }}</el-button>
      </el-form>
    </el-dialog>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { Bell, CircleCheck, Connection, Phone, Refresh, Search } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { alertSeverities } from './alert-severity.js'
import OnCallHistory from './on-call-history.vue'
import { formatDate } from '@/utils/format'
import {
  getAlertMessages, getCustomerVPN, getSiteControl, issueAlertToken, markAlertMessagesRead, saveAlertHandling
} from '../api/site-control.js'

defineOptions({ name: 'SiteControlAlerts' })

const readOnly = ref(true)
const CALL_LABELS = {
  answer_fail: '近期已接听', pending: '等待拨号', waiting: '等待确认', confirmed: '已按键确认', exhausted: '全员未确认',
  stopped: '已停止', off_duty: '无人值班', unavailable: '网关未配置', expired: '任务过期',
  delayed: '等待恢复', work_hours: '工作时间', not_critical: '仅记录', unknown: '结果未知', contact_inactive: '联系人失效'
}
const callType = (status) => {
  if (status === 'answer_fail') return 'warning'
  if (status === 'confirmed') return 'success'
  if (['exhausted', 'unavailable', 'expired', 'unknown', 'contact_inactive'].includes(status)) return 'danger'
  return ['pending', 'waiting', 'delayed'].includes(status) ? 'warning' : 'info'
}

const emptyFilter = () => ({ q: '', severity: undefined, status: '', read: '' })
const filter = reactive(emptyFilter())
const period = ref(null)
const records = ref([])
const selected = ref([])
const unreadSelected = computed(() => selected.value.filter((row) => !row.readAt).map((row) => row.id))
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const loading = ref(false)
const marking = ref(false)
const saving = ref(false)
const detailOpen = ref(false)
const detail = ref(null)
const handling = reactive({ rootCause: '', handling: '', followUp: '' })
const setupOpen = ref(false)
const sourcesLoading = ref(false)
const sources = ref([])
const source = ref('')
const token = ref('')
const generating = ref(false)
const urlInput = ref()
const tokenInput = ref()
const webhookURL = ref('')
const vpnWebhookURL = ref('')
const vpnHint = ref('')
const vpnUrlInput = ref()
const ingressName = (value) => ({ public: '公网', vpn: 'VPN 隧道', machine: '机器专线' })[value] || '未记录入口'
let requestNumber = 0

function search() {
  page.value = 1
  return load()
}

function reset() {
  Object.assign(filter, emptyFilter())
  period.value = null
  search()
}

function changePage(value) {
  if (value === page.value) return
  page.value = value
  load()
}

function changeSize(value) {
  if (value === pageSize.value) return
  pageSize.value = value
  search()
}

async function load() {
  const request = ++requestNumber
  const params = { ...filter, page: page.value, pageSize: pageSize.value }
  if (period.value?.length === 2) {
    const [start, end] = period.value
    const nextDay = new Date(end)
    nextDay.setDate(nextDay.getDate() + 1)
    params.from = Math.floor(start.getTime() / 1000)
    params.to = Math.floor(nextDay.getTime() / 1000)
  }
  loading.value = true
  try {
    const result = await getAlertMessages(params)
    if (request !== requestNumber) return
    if (result.code !== 0) {
      records.value = []; total.value = 0; detail.value = null; detailOpen.value = false; readOnly.value = true
      return
    }
    const lastPage = Math.max(1, Math.ceil(result.data.total / pageSize.value))
    if (page.value > lastPage) {
      page.value = lastPage
      await load()
      return
    }
    readOnly.value = Boolean(result.data.readOnly)
    records.value = result.data.list
    total.value = result.data.total
    const current = detailOpen.value && records.value.find((row) => row.id === detail.value?.id)
    if (detailOpen.value) { detail.value = current || null; if (!current) detailOpen.value = false }
  } catch {
    if (request === requestNumber) {
      records.value = []; total.value = 0; detail.value = null; detailOpen.value = false; readOnly.value = true
    }
  } finally {
    if (request === requestNumber) loading.value = false
  }
}

function openAlert(row) {
  detail.value = row
  Object.assign(handling, { rootCause: row.rootCause ?? '', handling: row.handling ?? '', followUp: row.followUp ?? '' })
  detailOpen.value = true
}

async function markRead(ids) {
  if (readOnly.value) return
  if (marking.value) return
  marking.value = true
  try {
    if ((await markAlertMessagesRead(ids)).code !== 0) return
    if (ids.includes(detail.value?.id)) detail.value = { ...detail.value, readAt: new Date().toISOString() }
    ElMessage.success('已标记为已读')
    await load()
  } catch {
    // The shared request handler shows transport errors.
  } finally {
    marking.value = false
  }
}

async function saveHandling() {
  if (readOnly.value) return
  if (saving.value || !handling.handling.trim()) return
  saving.value = true
  try {
    const result = await saveAlertHandling({ id: detail.value.id, ...handling })
    if (result.code !== 0) return
    ElMessage.success('已保存处理记录')
    detailOpen.value = false
    await load()
  } catch {
    // The shared request handler shows transport errors.
  } finally {
    saving.value = false
  }
}

async function openSetup() {
  if (sourcesLoading.value) return
  token.value = ''
  source.value = ''
  sources.value = []
  webhookURL.value = ''
  vpnWebhookURL.value = ''
  vpnHint.value = ''
  setupOpen.value = true
  sourcesLoading.value = true
  try {
    const customers = await getSiteControl()
    if (customers.code !== 0) return
    const { tenants, sites, alertPublicOrigin, alertVpnOrigin, alertVpnEnabled } = customers.data
    const path = '/api/site-control/alerts/ingest'
    if (alertPublicOrigin?.startsWith('https://')) webhookURL.value = alertPublicOrigin + path
    if (alertVpnOrigin) vpnWebhookURL.value = alertVpnOrigin + path
    vpnHint.value = alertVpnEnabled ? '隧道已监听，请配置 VPN 报警接收地址' : '当前环境未启用 VPN 报警监听'
    const names = new Map(tenants.map((tenant) => [tenant.id, tenant.name]))
    sources.value = sites.map((site) => ({
      siteId: site.id,
      label: [names.get(site.tenantId), site.name, site.tunnelAddress, site.id].filter(Boolean).join(' · ')
    }))
    const registered = new Set(sites.flatMap((site) => [site.id, site.vpnSiteId]))
    const bindings = await getCustomerVPN()
    if (bindings.code !== 0) return
    for (const item of bindings.data) {
      if (names.has(item.tenantId) && !registered.has(item.siteId)) {
        sources.value.push({ siteId: item.siteId, label: [names.get(item.tenantId), '独立 VPN', item.address, item.siteId].join(' · ') })
      }
    }
  } catch {
    // A failed VPN lookup does not remove registered business sites.
  } finally {
    sourcesLoading.value = false
  }
}

async function generateToken() {
  if (generating.value || !source.value) return
  const site = source.value
  generating.value = true
  try {
    await ElMessageBox.confirm('生成后，本站原有令牌会立即失效。请同步更新夜莺中使用该令牌的所有推送配置。', '生成上报令牌', { type: 'warning' })
    if (source.value !== site || !setupOpen.value) return
    const result = await issueAlertToken(site)
    if (result.code === 0 && source.value === site && setupOpen.value) token.value = result.data.token
  } catch {
    // Cancellation leaves the existing key active.
  } finally {
    generating.value = false
  }
}

async function copy(value, input) {
  try {
    await navigator.clipboard.writeText(value)
    ElMessage.success('已复制')
  } catch {
    input?.select()
    ElMessage.info('内容已选中，请使用复制快捷键')
  }
}

const severityText = (row) => alertSeverities.find((level) => level.value === row.severity)?.label ?? '未知级别'
const callSummary = (row) => {
  if (row.callStatus === 'answer_fail' && !row.recoveredAt && !row.handledAt) return '近期接听 · 待跟进'
  if (row.callStatus === 'waiting' && row.callMode === 'call123') return '等待回调'
  if (row.callStatus === 'exhausted') return '全员未确认'
  return row.calls.length + ' 条记录'
}
const statusText = (row) => row.recoveredAt ? '已恢复' : '未恢复'
const eventTime = (time) => time ? formatDate(time * 1000) : '—'

function duration(row) {
  const seconds = Math.max(0, (row.recoveredAt || Math.floor(Date.now() / 1000)) - row.triggeredAt)
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor(seconds % 3600 / 60)
  return [hours && hours + ' 小时', minutes && minutes + ' 分钟', seconds % 60 + ' 秒'].filter(Boolean).join(' ')
}

onMounted(load)
</script>

<style scoped>
.fault-state {
  display: inline-block; min-width: 3em; padding: 0 8px; border-radius: 6px; text-align: center;
  background: var(--el-fill-color); color: var(--el-text-color-regular); font-size: 12px; font-weight: 400; line-height: 23px;
}
.fault-state.recovered { color: #fff; background: #008c54; }
.call-link {
  display: inline-flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
  border: 0;
  padding: 2px 0;
  background: transparent;
  color: var(--el-color-primary);
  font: inherit;
  cursor: pointer;
}
.call-link span, .call-heading, .call-heading h3 { display: flex; align-items: center; gap: 6px; }
.call-link:hover span { text-decoration: underline; }
.call-link small, .call-heading small, .call-state { font-size: 12px; color: var(--el-text-color-secondary); font-weight: 400; }
.call-state.is-danger { color: var(--el-color-danger); }
.call-state.is-warning { color: var(--el-color-warning); }
.call-heading { flex-wrap: wrap; margin: 0 0 12px; }
.call-heading h3 { font-weight: 600; font-size: 15px; margin-right: auto; }
.call-heading h3 .el-icon { color: var(--el-color-primary); }
.call-heading .el-button { margin-left: 6px; }
.call-detail { border-top: 1px solid var(--el-border-color-lighter); padding: 16px 0 20px; }

.alert-heading,
.alert-actions,
.alert-filters,
.alert-detail-title {
  display: flex;
  align-items: center;
  gap: 10px;
}

.alert-heading {
  flex-wrap: wrap;
  justify-content: space-between;
  margin-bottom: 20px;
}

.alert-heading h2 {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 18px;
  font-weight: 600;
}

.alert-heading h2 .el-icon {
  color: var(--el-color-primary);
}

.alert-filters {
  flex-wrap: wrap;
  margin-bottom: 16px;
}

.alert-filters :deep(.el-button + .el-button),
.alert-actions :deep(.el-button + .el-button) {
  margin-left: 0;
}

.alert-keyword {
  width: min(100%, 290px);
}

.alert-filters :deep(.el-select) {
  width: 106px;
}

.alert-filters :deep(.el-date-editor) {
  max-width: 100%;
  width: 248px;
}

.alert-actions {
  justify-content: space-between;
  margin-bottom: 10px;
}

.alert-pagination {
  justify-content: flex-end;
  flex-wrap: wrap;
  margin-top: 16px;
}

.alert-secondary {
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.alert-unread,
.alert-handling h3 {
  font-weight: 600;
}

.alert-summary {
  margin: 14px 0 16px;
  font-size: 17px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.alert-detail-text {
  margin: 16px 0;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.alert-handling {
  margin-top: 24px;
}

.alert-handling h3,
.setup-note {
  margin-bottom: 12px;
}
</style>
