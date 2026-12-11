<template>
  <div class="gva-console-embedded">
    <iframe
        v-if="reloadFlag && url"
        id="gva-base-load-dom"
        :title="route.meta.title || '嵌入页面'"
        :src="url"
    ></iframe>
    <el-empty v-else-if="!url" description="未指定嵌入页面" />
  </div>
</template>

<script setup>
  import useResponsive from '@/hooks/responsive'
  import { emitter } from '@/utils/bus.js'
  import { computed, ref, onMounted, onUnmounted, nextTick } from 'vue'
  import { useRouter, useRoute } from 'vue-router'
  import { useUserStore } from '@/pinia/modules/user'

  defineOptions({
    name: 'GvaLayoutIframe'
  })

  useResponsive(true)
  const router = useRouter()
  const route = useRoute()

  const url = computed(() => typeof route.query.url === 'string' ? route.query.url : '')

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

<style scoped>
  .gva-console-embedded {
    height: 100%;
    min-height: 320px;
    background: var(--gva-surface);
  }

  iframe {
    display: block;
    width: 100%;
    height: 100%;
    min-height: inherit;
    border: 1px solid var(--gva-border);
    border-radius: var(--gva-radius, 8px);
  }
</style>
