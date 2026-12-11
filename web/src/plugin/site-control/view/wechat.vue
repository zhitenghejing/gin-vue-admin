<template>
  <section class="site-control-page">
    <header class="site-control-page-header">
      <h1>微信渠道</h1>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </header>
    <el-tabs v-model="tab" class="site-control-panel">
      <el-tab-pane label="站点渠道" name="sites">
        <el-table v-loading="loading" :data="sites" row-key="id" empty-text="暂无站点渠道">
          <el-table-column prop="name" label="站点" min-width="150" />
          <el-table-column label="小程序" width="100">
            <template #default="{ row }">
              <el-tag :type="row.mobileEnabled ? 'success' : 'info'">{{ row.mobileEnabled ? '已开通' : '已关闭' }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="公众号" min-width="180">
            <template #default="{ row }">
              {{ row.notifyEnabled && setting(row.id)?.enabled ? appLabel(setting(row.id).appId) : '已关闭' }}
            </template>
          </el-table-column>
          <el-table-column label="操作" width="126">
            <template #default="{ row }"><el-button link type="primary" @click="edit(row)">配置渠道</el-button></template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="绑定状态" name="bindings">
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
      <el-tab-pane label="告警投递" name="deliveries">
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

    <el-drawer v-model="visible" :title="'站点微信渠道 · ' + (selected?.name ?? '')" :size="appStore.drawerSize">
      <el-form label-position="top">
        <el-form-item label="启用小程序"><el-switch v-model="form.mobileEnabled" /></el-form-item>
        <template v-if="apps.length">
          <el-form-item label="启用公众号"><el-switch v-model="form.notifyEnabled" /></el-form-item>
          <el-form-item label="公众号">
            <el-select v-model="form.appId" @change="form.templateId = ''">
              <el-option v-for="app in apps" :key="app.appId" :value="app.appId" :label="app.label" />
            </el-select>
          </el-form-item>
          <el-form-item label="模板">
            <el-select v-model="form.templateId">
              <el-option v-for="template in selectedApp?.templates ?? []" :key="template.id" :value="template.id" :label="template.id" />
            </el-select>
          </el-form-item>
          <el-form-item v-if="selectedApp" label="公众号绑定页">
            <el-input :model-value="selectedApp.startUrl" readonly />
          </el-form-item>
        </template>
        <el-alert v-else title="当前环境未配置公众号" type="info" :closable="false" />
      </el-form>
      <template #footer>
        <el-button @click="visible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="save">保存</el-button>
      </template>
    </el-drawer>
  </section>
</template>

<script setup>
import './site-control.scss'
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { useAppStore } from '@/pinia'
import { formatDate } from '@/utils/format'
import { getOfficialChannels, getSiteControl, getWechatBindings, saveOfficialChannel, saveSite } from '../api/site-control.js'

defineOptions({ name: 'SiteControlWechat' })

const appStore = useAppStore()
const tab = ref('sites')
const sites = ref([])
const people = ref({})
const apps = ref([])
const settings = ref([])
const deliveries = ref([])
const bindings = ref([])
const loading = ref(false)
const saving = ref(false)
const visible = ref(false)
const selected = ref()
const form = ref({})
const selectedApp = computed(() => apps.value.find((app) => app.appId === form.value.appId))
const setting = (siteId) => settings.value.find((item) => item.siteId === siteId)
const siteLabel = (siteId) => sites.value.find((item) => item.id === siteId)?.name ?? siteId
const appLabel = (appId) => apps.value.find((item) => item.appId === appId)?.label ?? appId

async function load() {
  loading.value = true
  try {
    const [control, official, links] = await Promise.allSettled([getSiteControl(), getOfficialChannels(), getWechatBindings()])
    if (control.status === 'fulfilled' && control.value.code === 0) {
      sites.value = control.value.data.sites ?? []
      people.value = Object.fromEntries((control.value.data.people ?? []).map(({ id, name }) => [id, name]))
    }
    if (official.status === 'fulfilled' && official.value.code === 0) {
      apps.value = official.value.data.apps ?? []
      settings.value = official.value.data.settings ?? []
      deliveries.value = official.value.data.deliveries ?? []
    }
    if (links.status === 'fulfilled' && links.value.code === 0) bindings.value = links.value.data ?? []
  } finally {
    loading.value = false
  }
}

function edit(site) {
  selected.value = site
  const config = setting(site.id)
  form.value = {
    mobileEnabled: Boolean(site.mobileEnabled), notifyEnabled: Boolean(site.notifyEnabled && config?.enabled),
    appId: config?.appId ?? '', templateId: config?.templateId ?? ''
  }
  visible.value = true
}

async function save() {
  if (!selected.value || saving.value) return
  const channel = form.value
  if (channel.notifyEnabled && (!channel.appId || !channel.templateId)) {
    ElMessage.warning('请选择公众号和已配置的模板')
    return
  }
  saving.value = true
  try {
    const { id, tenantId, name, remoteOrigin, consent, agentFingerprint, gatewayFingerprint, approvedGroupIds } = selected.value
    const current = setting(id)
    if (channel.appId && channel.templateId && (current?.appId !== channel.appId || current?.templateId !== channel.templateId)) {
      const staged = await saveOfficialChannel({ siteId: id, appId: channel.appId, templateId: channel.templateId, enabled: false })
      if (staged.code !== 0) return
    }
    const result = await saveSite({ id, tenantId, name, remoteOrigin, consent, agentFingerprint, gatewayFingerprint, approvedGroupIds,
      mobileEnabled: channel.mobileEnabled, notifyEnabled: channel.notifyEnabled })
    if (result.code !== 0) return
    selected.value = result.data
    if (channel.appId && channel.templateId) {
      const official = await saveOfficialChannel({ siteId: id, appId: channel.appId, templateId: channel.templateId, enabled: channel.notifyEnabled })
      if (official.code !== 0) { await load(); return }
    }
    visible.value = false
    ElMessage.success('站点渠道已保存')
    await load()
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
