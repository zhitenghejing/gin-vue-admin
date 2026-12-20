<template>
  <section class="site-control-page">
    <header class="site-control-page-header">
      <h1>微信渠道</h1>
      <el-button :disabled="saving" :loading="loading" @click="load">刷新</el-button>
    </header>
    <el-tabs v-model="tab" class="site-control-panel">
      <el-tab-pane v-for="item in channels" :key="item.key" :label="item.label" :name="item.key" :disabled="saving">
        <wechat-channel-form v-if="settings[item.key]" :channel="item.key" :settings="settings[item.key]"
          :mini-app-id="settings.wechat?.apps?.[0]?.appId" @saving="saving = $event" @saved="settings[item.key] = $event" />
        <el-empty v-else-if="unavailable[item.key]" :description="item.label + '服务暂不可用，请联系管理员确认服务已启用并检查接口配置。'" />
        <el-empty v-else :description="loading ? '读取配置中' : '读取配置失败，请刷新重试'" />
      </el-tab-pane>
      <el-tab-pane :disabled="saving || unavailable.wechat" label="绑定状态" name="bindings">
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
      <el-tab-pane :disabled="saving || unavailable.official" label="告警投递" name="deliveries">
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
import { onMounted, ref, watch } from 'vue'
import { channelSettingsState } from './wechat-settings.js'
import WechatChannelForm from './wechat-channel-form.vue'
import { formatDate } from '@/utils/format'
import { getOfficialChannels, getSiteControl, getWechatBindings, getWechatSettings } from '../api/site-control.js'

defineOptions({ name: 'SiteControlWechat' })

const channels = [{ key: 'wechat', label: '小程序渠道' }, { key: 'official', label: '公众号渠道' }]
const tab = ref('wechat')
const settings = ref({})
const unavailable = ref({})
const saving = ref(false)
const sites = ref([])
const people = ref({})
const deliveries = ref([])
const bindings = ref([])
const loading = ref(false)
const siteLabel = (siteId) => sites.value.find((item) => item.id === siteId)?.name ?? siteId

async function load() {
  if (loading.value || saving.value) return
  loading.value = true
  try {
    const results = await Promise.allSettled(channels.map(item => getWechatSettings(item.key)))
    channels.forEach(({ key }, i) => {
      const state = channelSettingsState(results[i])
      settings.value[key] = state.data
      unavailable.value[key] = state.unavailable
    })
    if (tab.value === 'bindings' && unavailable.value.wechat) tab.value = 'wechat'
    if (tab.value === 'deliveries' && unavailable.value.official) tab.value = 'official'
  } finally {
    loading.value = false
  }
  await loadHistory(tab.value)
}

async function loadHistory(key) {
  if (loading.value || !['bindings', 'deliveries'].includes(key)) return
  if (unavailable.value[key === 'bindings' ? 'wechat' : 'official']) return
  if (key === 'bindings') bindings.value = []
  else deliveries.value = []
  const [control, records] = await Promise.all([
    getSiteControl(true), key === 'bindings' ? getWechatBindings() : getOfficialChannels()
  ])
  if (control.code === 0) {
    sites.value = control.data.sites || []
    people.value = Object.fromEntries((control.data.people || []).map(({ id, name }) => [id, name]))
  }
  if (records.code !== 0) return
  if (key === 'bindings') bindings.value = records.data || []
  else deliveries.value = records.data.deliveries || []
}

watch(tab, loadHistory)
onMounted(load)
</script>
