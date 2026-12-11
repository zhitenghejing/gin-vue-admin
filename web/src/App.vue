<template>
  <div
    id="app"
    class="bg-gray-50 text-slate-700 !dark:text-slate-500 dark:bg-slate-800"
  >
    <el-config-provider :locale="zhCn" :size="appStore.config.global_size">
      <router-view />
      <Application />
    </el-config-provider>
  </div>
</template>

<script setup>
  import zhCn from 'element-plus/dist/locale/zh-cn.mjs'
  import Application from '@/components/application/index.vue'
  import { computed, watch } from 'vue'
  import { useRoute } from 'vue-router'
  import { useAppStore, useUserStore } from '@/pinia'
  import { CONSOLE_NAME } from '@/core/console-brand'
  import getPageTitle from '@/utils/page'

  const appStore = useAppStore()
  const userStore = useUserStore()
  const route = useRoute()
  const isConsoleRoute = computed(() => Boolean(userStore.token && route.matched.length &&
    !route.meta.client && route.meta.consoleTheme !== false))
  watch([isConsoleRoute, () => route.fullPath], ([enabled], [wasEnabled] = []) => {
    appStore.setConsoleTheme(enabled)
    if (enabled) {
      document.title = getPageTitle(route.meta.title, route, CONSOLE_NAME)
    } else if (wasEnabled) {
      document.title = getPageTitle(route.meta.title, route)
    }
  }, { immediate: true })

  defineOptions({
    name: 'App'
  })
</script>
<style lang="scss">
  // 引入初始化样式
  #app {
    height: 100vh;
    overflow: hidden;
    font-weight: 400 !important;
  }

  .el-button {
    font-weight: 400 !important;
  }

  .gva-body-h {
    min-height: calc(100% - 3rem);
  }

  .gva-container {
    height: calc(100% - 2.5rem);
  }

  .gva-container2 {
    height: calc(100% - 4.5rem);
  }
</style>
