<template>
  <section class="site-control-page">
    <header class="site-control-page-header">
      <h1>微信渠道</h1>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </header>
    <el-tabs v-model="tab" class="site-control-panel">
      <el-tab-pane v-if="wechatEnabled" label="绑定状态" name="bindings">
        <el-table v-loading="loading" :data="bindings" empty-text="暂无绑定">
          <el-table-column label="人员" min-width="130">
            <template #default="{ row }">{{ people[row.personId] ?? row.personId }}</template>
          </el-table-column>
          <el-table-column label="渠道" min-width="110">
            <template #default="{ row }">{{ row.channel === 'mobile' ? '小程序' : '公众号' }}</template>
          </el-table-column>
          <el-table-column prop="appId" label="AppID" min-width="160" />
          <el-table-column label="绑定时间" min-width="175">
            <template #default="{ row }">{{ formatDate(row.createdAt) }}</template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane v-if="officialEnabled" label="告警投递" name="deliveries">
        <el-table v-loading="loading" :data="deliveries" empty-text="暂无公众号投递记录">
          <el-table-column label="站点" min-width="130">
            <template #default="{ row }">{{ siteLabel(row.siteId) }}</template>
          </el-table-column>
          <el-table-column prop="alertId" label="告警 ID" min-width="95" />
          <el-table-column label="人员" min-width="135">
            <template #default="{ row }">{{ people[row.personId] ?? row.personId }}</template>
          </el-table-column>
          <el-table-column prop="status" label="状态" min-width="120" />
          <el-table-column prop="attempts" label="尝试" width="75" />
          <el-table-column prop="detail" label="结果" min-width="170" show-overflow-tooltip />
          <el-table-column label="更新时间" min-width="170">
            <template #default="{ row }">{{ formatDate(row.updatedAt) }}</template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
    </el-tabs>

  </section>
</template>

<script setup>
import './site-control.scss'
import { onMounted, ref } from 'vue'
import { formatDate } from '@/utils/format'
import { getOfficialChannels, getSiteControl, getWechatBindings } from '../api/site-control.js'

defineOptions({ name: 'SiteControlWechat' })

const tab = ref('bindings')
const wechatEnabled = ref(false)
const officialEnabled = ref(false)
const sites = ref([])
const people = ref({})
const deliveries = ref([])
const bindings = ref([])
const loading = ref(false)
const siteLabel = (siteId) => sites.value.find((item) => item.id === siteId)?.name ?? siteId

async function load() {
  loading.value = true
  try {
    const control = await getSiteControl()
    if (control.code !== 0) return
    const data = control.data
    sites.value = data.sites ?? []
    people.value = Object.fromEntries((data.people ?? []).map(({ id, name }) => [id, name]))
    wechatEnabled.value = Boolean(data.wechatEnabled)
    officialEnabled.value = Boolean(data.officialEnabled)
    if (!wechatEnabled.value) tab.value = 'deliveries'
    else if (!officialEnabled.value) tab.value = 'bindings'
    const [official, links] = await Promise.allSettled([
      officialEnabled.value && getOfficialChannels(),
      wechatEnabled.value && getWechatBindings()
    ])
    if (official.status === 'fulfilled' && official.value.code === 0) {
      deliveries.value = official.value.data.deliveries ?? []
    }
    if (links.status === 'fulfilled' && links.value.code === 0) bindings.value = links.value.data ?? []
  } finally {
    loading.value = false
  }
}

onMounted(load)
</script>
