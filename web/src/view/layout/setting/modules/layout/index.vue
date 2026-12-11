<template>
  <div>
    <div class="mb-5">
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">布局模式</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <LayoutModeCard
          :model-value="config.side_mode"
          @update:model-value="appStore.toggleSideMode"
        />
      </div>
    </div>

    <div class="mb-5">
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">界面配置</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <div class="gva-theme-card-bg">
          <SettingItem label="显示标签页">
            <template #suffix>
              <span class="text-xs gva-theme-text-sub">页面标签导航</span>
            </template>
            <el-switch
              v-model="config.showTabs"
              aria-label="显示标签页"
              @change="appStore.toggleTabs"
            />
          </SettingItem>

          <SettingItem label="页面切换动画">
            <template #suffix>
              <span class="text-xs gva-theme-text-sub">页面过渡效果</span>
            </template>
            <el-select
              v-model="config.transition_type"
              aria-label="页面切换动画"
              @change="appStore.toggleTransition"
              class="w-32"
              size="small"
            >
              <el-option value="fade" label="淡入淡出" />
              <el-option value="slide" label="滑动" />
              <el-option value="zoom" label="缩放" />
              <el-option value="none" label="无动画" />
            </el-select>
          </SettingItem>
        </div>
      </div>
    </div>

    <div class="mb-5">
      <div class="gva-theme-section-header">
        <div class="gva-theme-divider"></div>
        <span class="gva-theme-section-title">尺寸配置</span>
        <div class="gva-theme-divider"></div>
      </div>

      <div class="gva-theme-section-content">
        <div class="gva-theme-card-bg">
          <div class="space-y-4">
            <div class="gva-theme-card-white">
              <div class="flex flex-wrap gap-2 items-center justify-between">
                <div>
                  <h4 class="text-sm font-medium gva-theme-text-main">侧边栏展开宽度</h4>
                  <p class="text-xs gva-theme-text-sub mt-1">侧边栏完全展开时的宽度</p>
                </div>
                <div class="flex items-center gap-2">
                  <el-input-number
                    v-model="config.layout_side_width"
                    aria-label="侧边栏展开宽度"
                    :min="150"
                    :max="400"
                    :step="10"
                    size="small"
                    class="w-24"
                  />
                  <span class="text-xs font-medium text-gray-500 dark:text-gray-400">px</span>
                </div>
              </div>
            </div>

            <div class="gva-theme-card-white">
              <div class="flex flex-wrap gap-2 items-center justify-between">
                <div>
                  <h4 class="text-sm font-medium gva-theme-text-main">侧边栏收缩宽度</h4>
                  <p class="text-xs gva-theme-text-sub mt-1">侧边栏收缩时的最小宽度</p>
                </div>
                <div class="flex items-center gap-2">
                  <el-input-number
                    v-model="config.layout_side_collapsed_width"
                    aria-label="侧边栏收缩宽度"
                    :min="48"
                    :max="100"
                    size="small"
                    class="w-24"
                  />
                  <span class="text-xs font-medium text-gray-500 dark:text-gray-400">px</span>
                </div>
              </div>
            </div>

            <div class="gva-theme-card-white">
              <div class="flex flex-wrap gap-2 items-center justify-between">
                <div>
                  <h4 class="text-sm font-medium gva-theme-text-main">菜单项高度</h4>
                  <p class="text-xs gva-theme-text-sub mt-1">侧边栏菜单项的行高</p>
                </div>
                <div class="flex items-center gap-2">
                  <el-input-number
                    v-model="config.layout_side_item_height"
                    aria-label="菜单项高度"
                    :min="30"
                    :max="50"
                    size="small"
                    class="w-24"
                  />
                  <span class="text-xs font-medium text-gray-500 dark:text-gray-400">px</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { storeToRefs } from 'pinia'
import { useAppStore } from '@/pinia'
import LayoutModeCard from '../../components/layoutModeCard.vue'
import SettingItem from '../../components/settingItem.vue'

defineOptions({
  name: 'LayoutSettings'
})

const appStore = useAppStore()
const { config } = storeToRefs(appStore)
</script>
