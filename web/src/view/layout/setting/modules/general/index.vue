<template>
  <div>
    <div class="mb-5">
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">系统信息</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <div class="gva-theme-card-bg">
          <div class="gva-theme-system-info">
            <div>
              <span class="gva-theme-text-sub font-medium">浏览器</span>
              <span class="font-mono gva-theme-text-main font-semibold">{{ browserInfo }}</span>
            </div>
            <div>
              <span class="gva-theme-text-sub font-medium">屏幕分辨率</span>
              <span class="font-mono gva-theme-text-main font-semibold">{{ screenResolution }}</span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div class="mb-5">
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">配置管理</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <div class="gva-theme-card-bg">
          <div class="space-y-2">
            <div
              class="gva-theme-card-white flex flex-wrap gap-2 items-center justify-between">
              <div>
                <h4 class="text-sm font-semibold gva-theme-text-main">重置配置</h4>
                <p class="text-xs gva-theme-text-sub mt-1">将所有设置恢复为默认值</p>
              </div>
              <el-button type="danger" plain size="small" @click="handleResetConfig">
                重置配置
              </el-button>
            </div>

            <div
              class="gva-theme-card-white flex flex-wrap gap-2 items-center justify-between">
              <div>
                <h4 class="text-sm font-semibold gva-theme-text-main">导出配置</h4>
                <p class="text-xs gva-theme-text-sub mt-1">导出当前配置为 JSON 文件</p>
              </div>
              <el-button plain size="small" @click="handleExportConfig">
                导出配置
              </el-button>
            </div>

            <div
              class="gva-theme-card-white flex flex-wrap gap-2 items-center justify-between">
              <div>
                <h4 class="text-sm font-semibold gva-theme-text-main">导入配置</h4>
                <p class="text-xs gva-theme-text-sub mt-1">从 JSON 文件导入配置</p>
              </div>
              <el-upload ref="uploadRef" :auto-upload="false" :show-file-list="false" accept=".json"
                @change="handleImportConfig">
                <el-button plain size="small">
                  导入配置
                </el-button>
              </el-upload>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div>
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">关于平台</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <div class="gva-theme-card-bg">
          <div class="flex items-start gap-3">
            <div class="gva-theme-project-logo">
              <Logo />
            </div>
            <div class="flex-1">
              <h4 class="text-base font-semibold gva-theme-text-main mb-2">{{ CONSOLE_NAME }}</h4>
              <p class="text-sm gva-theme-text-sub mb-2 leading-relaxed">
                管理客户、站点、工程师派工和夜莺访问授权。
              </p>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { ref, onMounted } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { storeToRefs } from 'pinia'
import { useAppStore } from '@/pinia'
import Logo from '@/components/logo/index.vue'
import { CONSOLE_NAME } from '@/core/console-brand'

defineOptions({
  name: 'GeneralSettings'
})

const appStore = useAppStore()
const { config } = storeToRefs(appStore)
const uploadRef = ref()

const browserInfo = ref('')
const screenResolution = ref('')

onMounted(() => {
  const userAgent = navigator.userAgent
  if (userAgent.includes('Chrome')) {
    browserInfo.value = 'Chrome'
  } else if (userAgent.includes('Firefox')) {
    browserInfo.value = 'Firefox'
  } else if (userAgent.includes('Safari')) {
    browserInfo.value = 'Safari'
  } else if (userAgent.includes('Edge')) {
    browserInfo.value = 'Edge'
  } else {
    browserInfo.value = 'Unknown'
  }

  screenResolution.value = `${screen.width}×${screen.height}`
})

const handleResetConfig = async () => {
  try {
    await ElMessageBox.confirm(
      '确定要重置所有配置吗？此操作不可撤销。',
      '重置配置',
      {
        confirmButtonText: '确定',
        cancelButtonText: '取消',
        type: 'warning'
      }
    )

    appStore.resetConfig()
    ElMessage.success('配置已重置')
  } catch {
    // User cancelled
  }
}

const handleExportConfig = () => {
  const configData = JSON.stringify(config.value, null, 2)
  const blob = new Blob([configData], { type: 'application/json' })
  const url = URL.createObjectURL(blob)

  const link = document.createElement('a')
  link.href = url
  link.download = `zhiteng-console-config-${new Date().toISOString().split('T')[0]}.json`
  document.body.appendChild(link)
  link.click()
  document.body.removeChild(link)
  URL.revokeObjectURL(url)

  ElMessage.success('配置已导出')
}

const handleImportConfig = (file) => {
  const reader = new FileReader()
  reader.onload = (e) => {
    try {
      const importedConfig = JSON.parse(e.target.result)
      if (!importedConfig || Array.isArray(importedConfig) || typeof importedConfig !== 'object') {
        throw new TypeError('Appearance settings must be an object')
      }
      const preferences = { ...config.value, ...importedConfig }
      if ('primaryColor' in importedConfig && !('primaryColorMode' in importedConfig)) {
        delete preferences.primaryColorMode
      }
      appStore.applyAppearance(preferences)
      ElMessage.success('配置已导入')
    } catch (error) {
      ElMessage.error('配置文件格式错误')
    }
  }
  reader.readAsText(file.raw)
}
</script>

<style scoped>
.gva-theme-system-info {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
  gap: 0 12px;
  font-size: 13px;
}

.gva-theme-system-info > div {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 4px;
  padding-block: 8px;
  border-bottom: 1px solid var(--gva-border);
}

.gva-theme-project-logo {
  display: grid;
  width: 42px;
  height: 42px;
  flex-shrink: 0;
  place-items: center;
  border: 1px solid var(--gva-border);
  border-radius: var(--gva-radius, 8px);
  background: var(--gva-surface);
}

</style>

