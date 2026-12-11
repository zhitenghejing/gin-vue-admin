<template>
  <div class="gva-console-shell">
    <gva-header :navigation-open="mobileNavigationOpen" @open-navigation="mobileNavigationOpen = true" />
    <el-drawer
      v-if="device === 'mobile'"
      v-model="mobileNavigationOpen"
      append-to-body
      direction="ltr"
      title="控制台导航"
      size="min(280px, 88vw)"
      class="gva-mobile-nav"
    >
      <gva-aside mode="drawer" @navigate="mobileNavigationOpen = false" />
    </el-drawer>
    <div class="gva-console-body">
      <gva-aside v-if="device !== 'mobile' && config.side_mode !== 'head'" mode="normal" />
      <div class="gva-console-main">
        <gva-tabs v-if="config.showTabs" />
        <main class="gva-console-scroll">
          <router-view v-if="reloadFlag" v-slot="{ Component, route }">
            <div id="gva-base-load-dom" class="gva-console-page">
              <transition
                mode="out-in"
                :name="route.meta.transitionType || config.transition_type"
              >
                <keep-alive :include="routerStore.keepAliveRouters">
                  <component :is="Component" :key="route.fullPath" />
                </keep-alive>
              </transition>
            </div>
          </router-view>
          <BottomInfo class="gva-console-footer" />
        </main>
      </div>
    </div>
  </div>
</template>

<script setup>
  import GvaAside from '@/view/layout/aside/index.vue'
  import GvaHeader from '@/view/layout/header/index.vue'
  import useResponsive from '@/hooks/responsive'
  import GvaTabs from './tabs/index.vue'
  import BottomInfo from '@/components/bottomInfo/bottomInfo.vue'
  import { emitter } from '@/utils/bus.js'
  import { ref, onMounted, onUnmounted, nextTick, watch } from 'vue'
  import { useRouter, useRoute } from 'vue-router'
  import { useRouterStore } from '@/pinia/modules/router'
  import { useUserStore } from '@/pinia/modules/user'
  import { useAppStore } from '@/pinia'
  import { storeToRefs } from 'pinia'
  import '@/style/transition.scss'
  import './shell.scss'
  const appStore = useAppStore()
  const { config, device } = storeToRefs(appStore)

  defineOptions({
    name: 'GvaLayout'
  })

  useResponsive(true)

  const router = useRouter()
  const route = useRoute()
  const routerStore = useRouterStore()
  const mobileNavigationOpen = ref(false)

  watch(device, (value) => {
    if (value !== 'mobile') {
      mobileNavigationOpen.value = false
    }
  })

  onMounted(() => {
    // 挂载一些通用的事件
    emitter.on('reload', reload)
    if (userStore.loadingInstance) {
      userStore.loadingInstance.close()
    }
  })

  const userStore = useUserStore()

  const reloadFlag = ref(true)
  let reloadTimer = null
  const reload = async () => {
    if (reloadTimer) {
      window.clearTimeout(reloadTimer)
    }
    reloadTimer = window.setTimeout(async () => {
      if (route.meta.keepAlive) {
        reloadFlag.value = false
        await nextTick()
        reloadFlag.value = true
      } else {
        const title = route.meta.title
        router.push({ name: 'Reload', params: { title } })
      }
    }, 400)
  }

  onUnmounted(() => {
    emitter.off('reload', reload)
    window.clearTimeout(reloadTimer)
  })
</script>
