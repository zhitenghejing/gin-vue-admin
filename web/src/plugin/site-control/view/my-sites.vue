<template>
  <section class="site-control-page">
    <header class="site-control-page-header">
      <h1>我的客户</h1>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </header>
    <div class="site-control-panel">
      <el-table v-loading="loading" :data="sites" row-key="tenantId" empty-text="当前没有已派工的客户">
        <el-table-column prop="tenantName" label="客户" min-width="140" />
        <el-table-column label="站点" min-width="150">
          <template #default="{ row }">{{ row.siteName || '尚未登记站点' }}</template>
        </el-table-column>
        <el-table-column label="站点健康" width="125">
          <template #default="{ row }">
            <el-tag v-if="row.siteId" :type="row.healthy ? 'success' : 'info'">{{ row.healthy ? '在线' : '暂不可用' }}</el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column label="Web 授权" min-width="140">
          <template #default="{ row }">
            <el-tag :type="status(row.state).tone">{{ status(row.state).label }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="授权到期" min-width="180">
          <template #default="{ row }">{{ new Date(row.endsAt).getTime() > 0 ? formatDate(row.endsAt) : '—' }}</template>
        </el-table-column>
        <el-table-column label="操作" min-width="165">
          <template #default="{ row }">
            <el-button
              v-if="row.siteId && row.state === 'ready'"
              link
              type="primary"
              :loading="opening === row.siteId"
              :disabled="Boolean(opening) && opening !== row.siteId"
              @click="enter(row.siteId)"
            >进入夜莺</el-button>
            <el-button v-else-if="row.state === 'no-site'" link disabled>进入夜莺</el-button>
            <span v-else class="site-control-note">{{ status(row.state).action }}</span>
          </template>
        </el-table-column>
      </el-table>
    </div>
  </section>
</template>

<script setup>
import './site-control.scss'
import { onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { formatDate } from '@/utils/format'
import { getMySites, launchSite } from '../api/site-control.js'

defineOptions({ name: 'SiteControlMySites' })

const states = {
  'no-site': { label: '待登记站点', tone: 'info' },
  ready: { label: '已开通', tone: 'success' },
  unauthorized: { label: '未开通', tone: 'info', action: '联系授权管理员' },
  expired: { label: '已到期', tone: 'info', action: '联系授权管理员' },
  scheduled: { label: '尚未生效', tone: 'warning', action: '等待生效' },
  syncing: { label: '等待站点同步', tone: 'warning', action: '授权待同步' },
  'mapping-error': { label: '夜莺账号关联失败', tone: 'danger', action: '联系站点管理员' },
  offline: { label: '站点不可用', tone: 'danger', action: '站点暂不可用' }
}
const status = (state) => Object.prototype.hasOwnProperty.call(states, state) ? states[state] : states.unauthorized
const sites = ref([])
const loading = ref(false)
const opening = ref('')

async function load() {
  loading.value = true
  try {
    const res = await getMySites()
    if (res.code === 0) sites.value = Array.isArray(res.data) ? res.data : (res.data?.list ?? [])
  } finally {
    loading.value = false
  }
}

async function enter(siteId) {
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

onMounted(load)
</script>
