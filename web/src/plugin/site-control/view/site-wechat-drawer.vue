<template>
  <el-drawer
    :model-value="true"
    :title="'微信配置 · ' + site.name"
    :size="appStore.drawerSize"
    :before-close="close"
  >
    <el-form v-loading="loading" label-position="top" :disabled="saving">
      <el-form-item v-if="wechatEnabled" label="启用小程序"><el-switch v-model="mobileEnabled" /></el-form-item>
      <template v-if="apps.length">
        <el-form-item label="启用公众号"><el-switch v-model="official.enabled" /></el-form-item>
        <el-form-item label="公众号">
          <el-select v-model="official.appId" @change="official.templateId = ''">
            <el-option v-for="app in apps" :key="app.appId" :value="app.appId" :label="app.label" />
          </el-select>
        </el-form-item>
        <el-form-item label="模板">
          <el-select v-model="official.templateId">
            <el-option v-for="template in selectedApp?.templates ?? []" :key="template.id" :value="template.id" :label="template.id" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="selectedApp" label="公众号绑定页">
          <el-input :model-value="selectedApp.startUrl" readonly />
        </el-form-item>
      </template>
      <el-alert v-else-if="officialEnabled && !loading && !loadFailed" title="当前环境未配置公众号" type="info" :closable="false" />
      <el-button v-if="loadFailed" type="primary" link @click="loadOfficial">重试读取公众号配置</el-button>
    </el-form>
    <template #footer>
      <el-button :disabled="saving" @click="close">取消</el-button>
      <el-button type="primary" :loading="saving" :disabled="loading || !(wechatEnabled || apps.length)" @click="save">保存</el-button>
    </template>
  </el-drawer>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { useAppStore } from '@/pinia'
import { impactSummary } from './access-review.js'
import { getOfficialChannels, saveOfficialChannel, saveSite } from '../api/site-control.js'

const props = defineProps({
  site: { type: Object, required: true },
  grants: { type: Array, required: true },
  wechatEnabled: Boolean,
  officialEnabled: Boolean
})
const emit = defineEmits(['close', 'saved'])
const appStore = useAppStore()
const site = ref(props.site)
const mobileEnabled = ref(Boolean(props.site.mobileEnabled))
const apps = ref([])
const official = ref({ appId: '', templateId: '', enabled: false })
const savedOfficial = ref({ ...official.value })
const loading = ref(false)
const loadFailed = ref(false)
const saving = ref(false)
const selectedApp = computed(() => apps.value.find((app) => app.appId === official.value.appId))

function close() {
  if (!saving.value) emit('close')
}

async function loadOfficial() {
  loading.value = true
  loadFailed.value = false
  try {
    const res = await getOfficialChannels()
    if (res.code !== 0) {
      loadFailed.value = true
      return
    }
    const setting = res.data.settings?.find((item) => item.siteId === site.value.id)
    apps.value = res.data.apps ?? []
    official.value = {
      appId: setting?.appId ?? '', templateId: setting?.templateId ?? '',
      enabled: Boolean(site.value.notifyEnabled && setting?.enabled)
    }
    savedOfficial.value = { ...official.value }
  } catch {
    loadFailed.value = true
  } finally {
    loading.value = false
  }
}

async function save() {
  if (loading.value || saving.value) return
  const channel = { ...official.value }
  const selectionChanged = channel.appId !== savedOfficial.value.appId || channel.templateId !== savedOfficial.value.templateId
  const officialChanged = selectionChanged || channel.enabled !== savedOfficial.value.enabled
  if (officialChanged && (!channel.appId || !channel.templateId)) {
    ElMessage.warning('请选择公众号和已配置的模板')
    return
  }
  const notifyEnabled = officialChanged ? channel.enabled : Boolean(site.value.notifyEnabled)
  const { id, version } = site.value
  const mobile = mobileEnabled.value
  if (!officialChanged && mobile === Boolean(site.value.mobileEnabled)) return close()
  const disabled = []
  if (site.value.mobileEnabled && !mobile) disabled.push('mobile')
  if (site.value.notifyEnabled && !notifyEnabled) disabled.push('notify')
  saving.value = true
  try {
    if (disabled.length) {
      const impact = impactSummary(props.grants.filter((g) => g.siteId === id && disabled.includes(g.channel)))
      try {
        await ElMessageBox.confirm(impact + '重新开启渠道不会自动恢复授权。', '确认关闭渠道', { type: 'warning', confirmButtonText: '确认关闭', cancelButtonText: '取消' })
      } catch { return }
    }
    const patch = { expectedVersion: version, mobileEnabled: mobile, confirmRevocation: disabled.length > 0 }
    const result = await (officialChanged
      ? saveOfficialChannel({ siteId: id, ...channel, ...patch })
      : saveSite({ id, mobileOnly: true, ...patch }))
    if (result.code !== 0) return
    emit('saved')
    ElMessage.success('微信配置已保存')
    emit('close')
  } finally {
    saving.value = false
  }
}

onMounted(() => {
  if (props.officialEnabled) loadOfficial()
})
</script>
