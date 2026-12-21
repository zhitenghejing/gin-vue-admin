<template>
  <section class="site-control-page">
    <header class="site-control-page-header">
      <h1>我的客户</h1>
      <el-button :loading="loading" @click="load()">刷新</el-button>
    </header>
    <div class="site-control-panel">
      <el-table v-loading="loading" :data="sites" row-key="tenantId" empty-text="当前没有已派工的客户">
        <el-table-column prop="tenantName" label="客户" min-width="140" />
        <el-table-column label="站点" min-width="150">
          <template #default="{ row }">{{ row.siteName || '尚未登记站点' }}</template>
        </el-table-column>
        <el-table-column label="站点健康" width="125">
          <template #default="{ row }">
            <el-tag v-if="row.siteId" :type="!stale && row.healthy ? 'success' : 'info'">{{ stale ? '未知' : row.healthy ? '在线' : '暂不可用' }}</el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column label="Web 授权" min-width="140">
          <template #default="{ row }">
            <el-tag :type="status(stateOf(row)).tone">{{ status(stateOf(row)).label }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="授权到期" min-width="180">
          <template #default="{ row }">{{ new Date(row.endsAt).getTime() > 0 ? formatDate(row.endsAt) : '—' }}</template>
        </el-table-column>
        <el-table-column label="操作" min-width="165">
          <template #default="{ row }">
            <el-button
              v-if="row.siteId && stateOf(row) === 'ready'"
              link
              type="primary"
              :loading="opening === row.siteId"
              :disabled="Boolean(opening) && opening !== row.siteId"
              @click="enter(row)"
            >进入夜莺</el-button>
            <el-button v-else-if="row.state === 'no-site'" link disabled>进入夜莺</el-button>
            <span v-else class="site-control-note">{{ grantHint(row, stateOf(row), status(stateOf(row)).action) }}</span>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </section>
</template>

<script setup>
import './site-control.scss'
import { grantHint, shouldRefreshGrants } from './grant-status.js'
import { onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { formatDate } from '@/utils/format'
import { getMySites, launchSite } from '../api/site-control.js'

defineOptions({ name: 'SiteControlMySites' })

const states = {
  'no-site': { label: '待登记站点', tone: 'info' },
  unknown: { label: '状态未知', tone: 'info', action: '请刷新后重试' },
  ready: { label: '已开通', tone: 'success' },
  unauthorized: { label: '未开通', tone: 'info', action: '联系授权管理员' },
  expired: { label: '已到期', tone: 'info', action: '联系授权管理员' },
  scheduled: { label: '尚未生效', tone: 'warning', action: '等待生效' },
  syncing: { label: '等待站点同步', tone: 'warning', action: '授权待同步' },
  'mapping-error': { label: '夜莺账号关联失败', tone: 'danger', action: '请联系站点管理员核对账号映射与预设角色' },
  offline: { label: '站点不可用', tone: 'danger', action: '站点暂不可用' }
}
const status = (state) => Object.prototype.hasOwnProperty.call(states, state) ? states[state] : states.unauthorized
const sites = ref([])
const loading = ref(false)
const opening = ref('')

const now = ref(Date.now())
const stale = ref(false)
let timer
let refreshTimer
let disposed = false
let fetching = false
function stateOf(row) {
  if (stale.value) return 'unknown'
  const end = Date.parse(row.endsAt)
  return end > 0 && end <= now.value ? 'expired' : row.state
}

async function load(attempts = 0) {
  if (fetching || disposed) return
  window.clearTimeout(refreshTimer)
  fetching = true
  loading.value = attempts === 0
  try {
    const res = await getMySites(attempts > 0)
    stale.value = res.code !== 0
    if (!stale.value) sites.value = Array.isArray(res.data) ? res.data : (res.data?.list ?? [])
  } catch {
    stale.value = true
  } finally {
    fetching = false
    loading.value = false
    if (!disposed && !document.hidden && !stale.value &&
        shouldRefreshGrants(sites.value, Date.now(), attempts)) {
      refreshTimer = window.setTimeout(() => load(attempts + 1), 5000)
    }
  }
}

async function enter(row) {
  now.value = Date.now()
  if (stateOf(row) !== 'ready' || opening.value) return
  const { siteId } = row
  opening.value = siteId
  try {
    const res = await launchSite(siteId)
    if (res.code !== 0) {
      await load()
      return
    }
    const target = new URL(res.data?.url)
    if (target.protocol !== 'https:' || target.username || target.password || target.hash ||
        target.pathname !== '/access/start' || !target.searchParams.get('launch')) {
      ElMessage.error('站点返回了无效的登录入口')
      return
    }
    window.location.assign(target.href)
  } catch {
    ElMessage.error('无法打开站点登录入口')
  } finally {
    opening.value = ''
  }
}

function onVisibility() {
  now.value = Date.now()
  if (document.hidden) window.clearTimeout(refreshTimer)
  else load()
}

onMounted(() => {
  load()
  timer = window.setInterval(() => { now.value = Date.now() }, 1000)
  document.addEventListener('visibilitychange', onVisibility)
})
onUnmounted(() => {
  disposed = true
  window.clearTimeout(refreshTimer)
  window.clearInterval(timer)
  document.removeEventListener('visibilitychange', onVisibility)
})
</script>
