<template>
  <section class="site-control-page">
    <header class="site-control-page-header">
      <h1>访问审计</h1>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </header>
    <div class="site-control-panel">
      <div class="site-control-filters">
        <el-select v-model="filter.tenantId" clearable filterable aria-label="客户" placeholder="客户" @change="search">
          <el-option v-for="row in labels.tenants" :key="row.id" :label="row.name" :value="row.id" />
        </el-select>
        <el-select v-model="filter.siteId" clearable filterable aria-label="站点" placeholder="站点" @change="search">
          <el-option v-for="row in labels.sites" :key="row.id" :label="row.name" :value="row.id" />
        </el-select>
        <el-select v-model="filter.personId" clearable filterable aria-label="业务人员" placeholder="业务人员" @change="search">
          <el-option v-for="row in labels.people" :key="row.id" :label="row.name" :value="row.id" />
        </el-select>
        <el-date-picker v-model="period" type="daterange" start-placeholder="开始日期" end-placeholder="结束日期" @change="search" />
      </div>
      <el-table v-loading="loading" :data="records" row-key="id" empty-text="暂无匹配的审计记录">
        <el-table-column label="时间" min-width="170">
          <template #default="{ row }">{{ row.at ? formatDate(row.at) : '—' }}</template>
        </el-table-column>
        <el-table-column label="业务人员" min-width="160">
          <template #default="{ row }">{{ nameOf('people', row.personId) }}</template>
        </el-table-column>
        <el-table-column label="客户" min-width="135">
          <template #default="{ row }">{{ nameOf('tenants', row.tenantId) }}</template>
        </el-table-column>
        <el-table-column label="站点" min-width="150">
          <template #default="{ row }">{{ nameOf('sites', row.siteId) }}</template>
        </el-table-column>
        <el-table-column label="操作人 ID" width="105">
          <template #default="{ row }">{{ row.actorId || '—' }}</template>
        </el-table-column>
        <el-table-column label="动作" min-width="140">
          <template #default="{ row }">{{ AUDIT_ACTION_LABELS[row.action] ?? row.action }}</template>
        </el-table-column>
        <el-table-column prop="requestId" label="关联 ID" min-width="200" show-overflow-tooltip />
      </el-table>
      <el-pagination v-model:current-page="page" class="site-control-pagination" :page-size="pageSize" :pager-count="5" :total="total" layout="total, prev, pager, next" @current-change="load" />
    </div>
  </section>
</template>

<script setup>
import './site-control.scss'
import { onMounted, ref } from 'vue'
import { formatDate } from '@/utils/format'
import { getSiteAudit, getSiteControl } from '../api/site-control.js'

defineOptions({ name: 'SiteControlAudit' })

const AUDIT_ACTION_LABELS = {
  'alert.oncall.migrate': '报警策略迁移至真实接口',
  'alert.oncall.enable': '开启报警策略',
  'alert.oncall.disable': '禁用报警策略',
  'alert.oncall.calendar': '更新客户调班调休',
  'alert.oncall.save': '更新报警策略',
  'alert.oncall.delete': '删除报警策略',
  'alert.oncall.prefix': '纠正报警电话号段',
  'alert.oncall.update': '更新报警电话号段库',
  'alert.oncall.test': '测试拨号',
  'alert.oncall.conflict': '电话回执冲突',
  'site.certificates.issue': '签发站点证书',
  'site.channels': '更新站点微信渠道',
  'keycloak.removed': 'Keycloak 清理完成',
  'keycloak.permission': 'Keycloak 清理权限不足',
  'keycloak.ownership': 'Keycloak 归属待核对',
  'keycloak.unavailable': 'Keycloak 清理待重试',
  'site.delete': '删除客户站点',
  'wechat.settings.mobile': '更新小程序渠道配置',
  'wechat.settings.notify': '更新公众号渠道配置',
  'wechat.unlink.user': '解除内部用户微信绑定',
  'wechat.unlink.mobile': '解除小程序微信绑定',
  'person.delete': '删除客户员工',
  'site.pair': '配对夜莺站点',
  'site.renew': '自动续签站点证书',
  'site.replace': '更换站点设备',
  'site.unpair': '解除站点配对',
  'site.oidc.register': '同步单点登录配置',
  'site.oidc.native.export': '获取夜莺单点登录配置',
  'assignment.activate': '分配工程师',
  'assignment.end': '结束派工',
  'person.open': '客户员工开户',
  'person.reset-begin': '发起密码重置',
  'person.reset-password': '完成密码重置'
}
const records = ref([])
const labels = ref({ tenants: [], people: [], sites: [] })
const filter = ref({ tenantId: '', siteId: '', personId: '' })
const page = ref(1)
const pageSize = 30
const total = ref(0)
const period = ref()
const loading = ref(false)
let currentRequest = 0

function nameOf(kind, id) {
  return labels.value[kind].find((row) => row.id === id)?.name ?? (id || '—')
}

function search() {
  if (page.value === 1) load()
  else page.value = 1
}

async function load() {
  const request = ++currentRequest
  const params = { ...filter.value, page: page.value, pageSize }
  if (period.value?.length) {
    const [start, end] = period.value
    const followingDay = new Date(end)
    followingDay.setDate(followingDay.getDate() + 1)
    Object.assign(params, { from: start.toISOString(), to: followingDay.toISOString() })
  }
  loading.value = true
  try {
    const res = await getSiteAudit(params)
    if (res.code === 0 && request === currentRequest) {
      records.value = res.data.list ?? []
      total.value = res.data.total
    }
  } finally {
    if (request === currentRequest) loading.value = false
  }
}

onMounted(async () => {
  const [res] = await Promise.all([getSiteControl(), load()])
  if (res.code !== 0) return
  labels.value = Object.fromEntries(Object.keys(labels.value).map((kind) => [kind, res.data[kind] ?? []]))
})
</script>
