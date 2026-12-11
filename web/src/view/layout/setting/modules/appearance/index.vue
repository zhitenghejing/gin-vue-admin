<template>
  <div>
    <!-- Theme Mode Section -->
    <div class="mb-5">
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">主题模式</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <ThemeModeSelector :model-value="config.darkMode" @update:model-value="appStore.toggleDarkMode" />
      </div>
    </div>

    <!-- Theme Color Section -->
    <div class="mb-5">
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">主题颜色</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <ThemeColorPicker
          :model-value="config.primaryColor"
          :product-theme="config.primaryColorMode === 'product'"
          @update:model-value="appStore.togglePrimaryColor"
          @use-product="appStore.useProductPrimaryColor"
        />
      </div>
    </div>

    <!-- Global Size Section -->
    <div class="mb-5">
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">全局尺寸</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <div class="gva-theme-card-bg">
          <SettingItem label="全局尺寸">
            <template #suffix>
              <span class="text-xs gva-theme-text-sub">设置全局组件尺寸</span>
            </template>
            <div class="w-39">
              <el-select v-model="config.global_size" aria-label="全局尺寸" @change="appStore.toggleGlobalSize">
                <el-option label="默认" value="default" />
                <el-option label="宽松" value="large" />
                <el-option label="紧凑" value="small" />
              </el-select>
            </div>
          </SettingItem>
        </div>
      </div>
    </div>

    <!-- Visual Accessibility Section -->
    <div class="mb-5">
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">视觉辅助</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <div class="gva-theme-card-bg">
          <SettingItem label="灰色模式">
            <template #suffix>
              <span class="text-xs gva-theme-text-sub">降低色彩饱和度</span>
            </template>
            <el-switch v-model="config.grey" aria-label="灰色模式" @change="appStore.toggleGrey" />
          </SettingItem>

          <SettingItem label="色弱模式">
            <template #suffix>
              <span class="text-xs gva-theme-text-sub">优化色彩对比度</span>
            </template>
            <el-switch v-model="config.weakness" aria-label="色弱模式" @change="appStore.toggleWeakness" />
          </SettingItem>

        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { storeToRefs } from 'pinia'
import { useAppStore } from '@/pinia'
import ThemeModeSelector from '../../components/themeModeSelector.vue'
import ThemeColorPicker from '../../components/themeColorPicker.vue'
import SettingItem from '../../components/settingItem.vue'

defineOptions({
  name: 'AppearanceSettings'
})

const appStore = useAppStore()
const { config } = storeToRefs(appStore)
</script>


