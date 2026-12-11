<template>
  <section class="gva-table-box alert-page">
    <header class="alert-heading">
      <h2><el-icon><Bell /></el-icon> 报警消息</h2>
      <el-button :icon="Connection" @click="openSetup">夜莺接入</el-button>
    </header>

    <el-form class="alert-filters" aria-label="报警筛选" @submit.prevent="search">
      <el-input
        v-model="filter.q" :prefix-icon="Search" clearable maxlength="120"
        class="alert-keyword" aria-label="搜索报警"
        placeholder="搜索客户、设备、IP 或报警内容" @clear="search"
      />
      <el-select v-model="filter.severity" clearable placeholder="报警级别" aria-label="报警级别" @change="search">
        <el-option label="1 级 · 严重" :value="1" />
        <el-option label="2 级 · 警告" :value="2" />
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
      <el-button :disabled="!unreadSelected.length" :loading="marking" :icon="CircleCheck" @click="markRead(unreadSelected)">
        标记已读<span v-if="unreadSelected.length">（{{ unreadSelected.length }}）</span>
      </el-button>
      <el-button :icon="Refresh" :loading="loading" @click="load">刷新</el-button>
    </div>

    <el-table
      v-loading="loading" :data="records" row-key="id" empty-text="暂无匹配的报警消息"
      @selection-change="selected = $event"
    >
      <el-table-column type="selection" width="44" :selectable="(row) => !row.readAt" />
      <el-table-column prop="customerName" label="客户名称" min-width="125" show-overflow-tooltip />
      <el-table-column label="设备" min-width="142" show-overflow-tooltip>
        <template #default="{ row }">
          <div>{{ row.deviceName || row.deviceIdent || '—' }}</div>
          <div v-if="row.deviceIdent && row.deviceIdent !== row.deviceName" class="alert-secondary">{{ row.deviceIdent }}</div>
        </template>
      </el-table-column>
      <el-table-column label="报警级别" width="92">
        <template #default="{ row }">
          <el-tag :type="row.severity === 1 ? 'danger' : 'warning'" size="small">{{ severityText(row) }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column label="故障状态" width="88">
        <template #default="{ row }">
          <el-tag :type="row.recoveredAt ? 'success' : 'info'" effect="plain" size="small">{{ statusText(row) }}</el-tag>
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
      <el-table-column prop="handlerName" label="处理人" min-width="78" show-overflow-tooltip>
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
          <el-tag :type="detail.recoveredAt ? 'success' : 'info'" effect="plain">{{ statusText(detail) }}</el-tag>
          <el-tag v-if="!detail.readAt" type="info" effect="plain">未读</el-tag>
        </div>
        <h3 class="alert-summary">{{ detail.summary }}</h3>
        <el-descriptions :column="2" border>
          <el-descriptions-item label="客户">{{ detail.customerName }}</el-descriptions-item>
          <el-descriptions-item label="设备">{{ detail.deviceName || '—' }}</el-descriptions-item>
          <el-descriptions-item label="设备标识">{{ detail.deviceIdent || '—' }}</el-descriptions-item>
          <el-descriptions-item label="设备类型">{{ detail.deviceType || '—' }}</el-descriptions-item>
          <el-descriptions-item label="报警时间">{{ eventTime(detail.triggeredAt) }}</el-descriptions-item>
          <el-descriptions-item label="恢复时间">{{ eventTime(detail.recoveredAt) }}</el-descriptions-item>
          <el-descriptions-item label="持续时间">{{ duration(detail) }}</el-descriptions-item>
          <el-descriptions-item label="触发值">{{ detail.triggerValue || '—' }}</el-descriptions-item>
          <el-descriptions-item label="规则" :span="2">{{ detail.ruleName }}</el-descriptions-item>
        </el-descriptions>
        <p v-if="detail.details && detail.details !== detail.summary" class="alert-detail-text">{{ detail.details }}</p>

        <div class="alert-handling">
          <h3>处理记录</h3>
          <p v-if="detail.handledAt" class="alert-secondary">{{ detail.handlerName }} · {{ formatDate(detail.handledAt) }}</p>
          <el-form label-position="top" @submit.prevent="saveHandling">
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
        <el-form-item label="Webhook 地址">
          <el-input ref="urlInput" :model-value="webhookURL" readonly>
            <template #append><el-button @click="copy(webhookURL, urlInput)">复制地址</el-button></template>
          </el-input>
        </el-form-item>
        <el-form-item label="客户 VPN">
          <el-select
            v-model="source" filterable placeholder="选择要上报报警的客户" :loading="sourcesLoading"
            no-data-text="暂无已关联客户的 VPN 配置" class="!w-full" @change="token = ''"
          >
            <el-option v-for="item in sources" :key="item.siteId" :value="item.siteId" :label="item.label" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="token" label="Authorization 请求头">
          <el-input ref="tokenInput" :model-value="'Bearer ' + token" readonly autocomplete="off">
            <template #append><el-button @click="copy('Bearer ' + token, tokenInput)">复制请求头</el-button></template>
          </el-input>
        </el-form-item>
        <p class="alert-secondary setup-note">在夜莺 Webhook 设置 POST 地址和 Authorization 请求头。接收 1、2 级故障和恢复事件。</p>
        <el-button type="primary" native-type="submit" :disabled="!source" :loading="generating">生成上报密钥</el-button>
      </el-form>
    </el-dialog>
  </section>
</template>

<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { Bell, CircleCheck, Connection, Refresh, Search } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import {
  getAlertMessages, getCustomerVPN, getSiteControl, issueAlertToken, markAlertMessagesRead, saveAlertHandling
} from '../api/site-control.js'

defineOptions({ name: 'SiteControlAlerts' })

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
const apiBase = (import.meta.env.VITE_BASE_API || '/api').replace(/\/$/, '')
const webhookURL = new URL(apiBase + '/site-control/alerts/ingest', window.location.origin).href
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
    if (request !== requestNumber || result.code !== 0) return
    const lastPage = Math.max(1, Math.ceil(result.data.total / pageSize.value))
    if (page.value > lastPage) {
      page.value = lastPage
      await load()
      return
    }
    records.value = result.data.list
    total.value = result.data.total
    const current = detailOpen.value && records.value.find((row) => row.id === detail.value?.id)
    if (current) detail.value = current
  } catch {
    // The shared request handler shows transport errors.
  } finally {
    if (request === requestNumber) loading.value = false
  }
}

function openAlert(row) {
  detail.value = row
  Object.assign(handling, { rootCause: row.rootCause, handling: row.handling, followUp: row.followUp })
  detailOpen.value = true
}

async function markRead(ids) {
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
  token.value = ''
  source.value = ''
  sources.value = []
  setupOpen.value = true
  sourcesLoading.value = true
  try {
    const [customers, bindings] = await Promise.all([getSiteControl(), getCustomerVPN()])
    if (customers.code !== 0 || bindings.code !== 0) return
    const names = new Map(customers.data.tenants.map((tenant) => [tenant.id, tenant.name]))
    sources.value = bindings.data.filter((item) => names.has(item.tenantId)).map((item) => ({
      siteId: item.siteId,
      label: names.get(item.tenantId) + ' · ' + item.address
    }))
  } catch {
    // The shared request handler shows transport errors.
  } finally {
    sourcesLoading.value = false
  }
}

async function generateToken() {
  if (generating.value || !source.value) return
  const site = source.value
  generating.value = true
  try {
    await ElMessageBox.confirm('生成后，本站原有的上报密钥会立即失效。请同步更新夜莺的请求头。', '生成上报密钥', { type: 'warning' })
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

const severityText = (row) => row.severity === 1 ? '1 级 · 严重' : '2 级 · 警告'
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
.alert-heading,
.alert-actions,
.alert-filters,
.alert-detail-title {
  display: flex;
  align-items: center;
  gap: 10px;
}

.alert-heading {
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
