<template>
  <div class="gva-shell-tools">
    <el-tooltip content="搜索" placement="bottom">
      <button type="button" class="gva-shell-control" aria-label="搜索" @click="handleCommand">
        <el-icon><Search /></el-icon>
      </button>
    </el-tooltip>
    <el-tooltip content="系统设置" placement="bottom">
      <button type="button" class="gva-shell-control" aria-label="系统设置" @click="showSettingDrawer = true">
        <el-icon><Setting /></el-icon>
      </button>
    </el-tooltip>
    <el-dropdown v-if="appStore.device === 'mobile'" trigger="click">
      <button type="button" class="gva-shell-control" aria-label="更多操作">
        <el-icon><MoreFilled /></el-icon>
      </button>
      <template #dropdown>
        <el-dropdown-menu>
          <el-dropdown-item @click="toggleRefresh">刷新页面</el-dropdown-item>
          <el-dropdown-item @click="toggleTheme">{{ themeActionLabel }}</el-dropdown-item>
        </el-dropdown-menu>
      </template>
    </el-dropdown>
    <el-tooltip v-if="appStore.device !== 'mobile'" content="刷新" placement="bottom">
      <button type="button" class="gva-shell-control" aria-label="刷新" @click="toggleRefresh">
        <el-icon :class="{ 'animate-spin': showRefreshAnimation }"><Refresh /></el-icon>
      </button>
    </el-tooltip>
    <el-tooltip v-if="appStore.device !== 'mobile'" :content="themeActionLabel" placement="bottom">
      <button type="button" class="gva-shell-control" :aria-label="themeActionLabel" @click="toggleTheme">
        <el-icon><Sunny v-if="appStore.isDark" /><Moon v-else /></el-icon>
      </button>
    </el-tooltip>
    <gva-setting v-model:drawer="showSettingDrawer" />
    <command-menu ref="command" />
  </div>
</template>

<script setup>
  import { useAppStore } from '@/pinia'
  import GvaSetting from '@/view/layout/setting/index.vue'
  import { computed, onMounted, onUnmounted, ref } from 'vue'
  import { emitter } from '@/utils/bus.js'
  import CommandMenu from '@/components/commandMenu/index.vue'
  import { Moon, MoreFilled, Refresh, Search, Setting, Sunny } from '@element-plus/icons-vue'

  const appStore = useAppStore()
  const showSettingDrawer = ref(false)
  const showRefreshAnimation = ref(false)
  let refreshTimer
  const toggleRefresh = () => {
    showRefreshAnimation.value = true
    emitter.emit('reload')
    window.clearTimeout(refreshTimer)
    refreshTimer = window.setTimeout(() => {
      showRefreshAnimation.value = false
    }, 1000)
  }

  const themeActionLabel = computed(() => appStore.isDark ? '切换浅色模式' : '切换深色模式')
  const toggleTheme = () => {
    appStore.toggleDarkMode(appStore.isDark ? 'light' : 'dark')
  }

  const command = ref()

  const handleCommand = () => {
    command.value?.open()
  }
  const handleKeyDown = (event) => {
    if ((event.ctrlKey || event.metaKey) && event.key === 'k') {
      event.preventDefault()
      handleCommand()
    }
  }

  onMounted(() => window.addEventListener('keydown', handleKeyDown))
  onUnmounted(() => {
    window.removeEventListener('keydown', handleKeyDown)
    window.clearTimeout(refreshTimer)
  })

</script>
