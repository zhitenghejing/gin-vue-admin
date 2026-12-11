<template>
  <nav class="gva-console-navigation" aria-label="控制台导航">
    <normal-mode
      v-if="mode === 'drawer' || config.side_mode === 'normal'"
      :drawer="mode === 'drawer'"
      @navigate="$emit('navigate')"
    />
    <head-mode v-else-if="config.side_mode === 'head'" />
    <combination-mode
      v-else-if="config.side_mode === 'combination'"
      :mode="mode"
    />
    <sidebar-mode v-else-if="config.side_mode === 'sidebar'" />
  </nav>
</template>

<script setup>
  import NormalMode from './normalMode.vue'
  import HeadMode from './headMode.vue'
  import CombinationMode from './combinationMode.vue'
  import SidebarMode from './sidebarMode.vue'

  defineProps({
    mode: {
      type: String,
      default: 'normal'
    }
  })
  defineEmits(['navigate'])

  import { storeToRefs } from 'pinia'
  import { useAppStore } from '@/pinia'
  const appStore = useAppStore()
  const { config } = storeToRefs(appStore)
</script>
