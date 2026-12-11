<template>
  <el-drawer
    v-model="drawer"
    title="系统配置"
    direction="rtl"
    :size="width"
    :show-close="false"
    class="gva-theme-drawer"
  >
    <template #header>
      <div class="gva-theme-drawer-header">
        <h2>系统配置</h2>
        <div class="flex items-center gap-2">
          <el-button plain size="small" @click="resetConfig">重置配置</el-button>
          <button type="button" class="gva-shell-control" aria-label="关闭系统配置" @click="drawer = false">
            <el-icon><Close /></el-icon>
          </button>
        </div>
      </div>
    </template>

    <div class="gva-theme-drawer-content">
      <el-tabs v-model="activeTab" class="gva-theme-drawer-tabs">
        <el-tab-pane name="appearance" label="外观">
          <AppearanceSettings v-if="activeTab === 'appearance'" />
        </el-tab-pane>
        <el-tab-pane name="layout" label="布局">
          <LayoutSettings v-if="activeTab === 'layout'" />
        </el-tab-pane>
        <el-tab-pane name="general" label="通用">
          <GeneralSettings v-if="activeTab === 'general'" />
        </el-tab-pane>
      </el-tabs>
    </div>
  </el-drawer>
</template>

<script setup>
  import { ref, computed, watch } from 'vue'
  import { storeToRefs } from 'pinia'
  import { ElMessage } from 'element-plus'
  import { Close } from '@element-plus/icons-vue'
  import { useAppStore } from '@/pinia'
  import { setSelfSetting } from '@/api/user'
  import AppearanceSettings from './modules/appearance/index.vue'
  import LayoutSettings from './modules/layout/index.vue'
  import GeneralSettings from './modules/general/index.vue'

  defineOptions({
    name: 'GvaSetting'
  })

  const appStore = useAppStore()
  const { config, device } = storeToRefs(appStore)

  const activeTab = ref('appearance')

  const width = computed(() => {
    return device.value === 'mobile' ? '100%' : '500px'
  })

  const drawer = defineModel('drawer', {
    default: true,
    type: Boolean
  })

  const saveConfig = async () => {
    const res = await setSelfSetting(config.value)
    if (res.code === 0) {
      localStorage.setItem('originSetting', JSON.stringify(config.value))
      ElMessage.success('保存成功')
    }
  }

  const resetConfig = () => {
    appStore.resetConfig()
  }

  watch(config, async () => {
    await saveConfig();
  }, { deep: true });
</script>

<style lang="scss">
.gva-theme-drawer {
  --el-drawer-bg-color: var(--gva-surface-raised);

  .el-drawer__header {
    margin: 0;
    padding: 0;
    border-bottom: 1px solid var(--gva-border);
  }

  .el-drawer__body {
    padding: 0;
  }
}

.gva-theme-drawer-header {
  display: flex;
  width: 100%;
  min-height: var(--gva-header-height, 50px);
  align-items: center;
  justify-content: space-between;
  padding-inline: var(--gva-content-gap, 16px);
  color: var(--gva-text);

  h2 {
    margin: 0;
    font-size: 16px;
    font-weight: 600;
  }
}

.gva-theme-drawer-content {
  padding: 0 var(--gva-content-gap, 16px) var(--gva-content-gap, 16px);
}

.gva-theme-drawer-tabs {
  > .el-tabs__header {
    margin-block: 0 16px !important;
  }
}

.gva-theme-card-bg {
  padding: 12px;
  border: 1px solid var(--gva-border);
  border-radius: var(--gva-radius, 8px);
  background: var(--gva-canvas);
}

.gva-theme-card-white {
  padding: 12px;
  border: 1px solid var(--gva-border);
  border-radius: var(--gva-radius, 8px);
  background: var(--gva-surface);
}

.gva-theme-section-header {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}

.gva-theme-section-title {
  color: var(--gva-text);
  font-size: 14px;
  font-weight: 600;
}

.gva-theme-divider {
  height: 1px;
  flex: 1 1 auto;
  background: var(--gva-border);
}

.gva-theme-divider:first-child {
  display: none;
}

.gva-theme-text-main {
  color: var(--gva-text);
}

.gva-theme-text-sub {
  color: var(--gva-text-secondary);
}

.gva-theme-setting-item {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding-block: 10px;
  border-bottom: 1px solid var(--gva-border);

  &:last-child {
    border-bottom: 0;
  }
}

.gva-theme-setting-label {
  color: var(--gva-text);
  font-weight: 500;
}

.gva-theme-mode-selector {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  padding: 4px;
  border: 1px solid var(--gva-border);
  border-radius: var(--gva-radius, 8px);
  background: var(--gva-canvas);
}

.gva-theme-mode-item,
.gva-theme-layout-card,
.gva-theme-color-option {
  padding: 8px;
  border: 1px solid var(--gva-border);
  border-radius: var(--gva-radius, 8px);
  background: var(--gva-surface);
  color: var(--gva-text-secondary);
  font: inherit;
  cursor: pointer;

  &:hover {
    background: var(--gva-fill-hover);
    color: var(--gva-text);
  }

  &[aria-pressed='true'] {
    border-color: var(--gva-accent);
    background: var(--gva-active-bg);
    color: var(--gva-active-text);
  }
}

.gva-theme-mode-item {
  display: inline-flex;
  min-height: 32px;
  align-items: center;
  gap: 6px;
  border-color: transparent;
  background: transparent;
}

@media (pointer: coarse) {
  .gva-theme-mode-item,
  .gva-theme-color-option {
    min-height: 44px;
  }
}
</style>
