// 本组件参考 arco-pro 的实现
// https://github.com/arco-design/arco-design-pro-vue/blob/main/arco-design-pro-vite/src/hooks/chart-option.ts

import { computed, shallowRef, watchPostEffect } from 'vue'
import { useAppStore } from '@/pinia'

export default function useChartOption(sourceOption) {
  const appStore = useAppStore()
  const theme = shallowRef()

  // ECharts draws to a canvas, so its options need the resolved console colors.
  watchPostEffect(() => {
    const { primaryColor, primaryColorMode } = appStore.config
    const isDark = appStore.isDark
    const styles = getComputedStyle(document.documentElement)
    const token = (name, fallback) => styles.getPropertyValue(name).trim() || fallback

    theme.value = {
      accent: token('--gva-accent', primaryColorMode === 'custom' ? primaryColor : isDark ? '#9470ff' : '#6c53b1'),
      border: token('--gva-border', isDark ? '#333337' : '#e5e7eb'),
      surface: token('--gva-surface-raised', isDark ? '#1b1b1d' : '#ffffff'),
      text: token('--gva-text', isDark ? '#f2f2f2' : '#0c1018'),
      secondaryText: token('--gva-text-secondary', isDark ? '#c9c9cf' : '#4b5563'),
      fontFamily: token('--gva-font-family', 'Inter, system-ui, sans-serif')
    }
  })

  return { chartOption: computed(() => theme.value ? sourceOption(theme.value) : {}) }
}
