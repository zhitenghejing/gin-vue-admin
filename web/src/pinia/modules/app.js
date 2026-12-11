import { defineStore } from 'pinia'
import { ref, watchEffect, reactive } from 'vue'
import { setBodyPrimaryColor } from '@/utils/format'
import { useDark, usePreferredDark } from '@vueuse/core'
import {
  consoleAppearanceDefaults,
  customConsoleColors,
  LEGACY_PRIMARY_COLOR,
  normalizePrimaryColor,
  PRODUCT_PRIMARY_COLOR,
  restoreConsoleAppearance
} from '@/utils/console-theme'

export const useAppStore = defineStore('app', () => {
  const device = ref('')
  const drawerSize = ref('')
  const operateMinWith = ref('240')
  const config = reactive({ ...consoleAppearanceDefaults })
  const consoleTheme = ref(false)

  const isDark = useDark({
    selector: 'html',
    attribute: 'class',
    valueDark: 'dark',
    valueLight: 'light'
  })

  const preferredDark = usePreferredDark()

  const toggleTheme = (darkMode) => {
    isDark.value = darkMode
  }

  const toggleWeakness = (e) => {
    config.weakness = e
  }

  const toggleGrey = (e) => {
    config.grey = e
  }

  const togglePrimaryColor = (value) => {
    const color = normalizePrimaryColor(value)
    if (!color) return
    config.primaryColorMode = 'custom'
    config.primaryColor = color
  }

  const useProductPrimaryColor = () => {
    config.primaryColorMode = 'product'
    config.primaryColor = PRODUCT_PRIMARY_COLOR
  }

  const applyAppearance = (preferences) => {
    Object.assign(config, restoreConsoleAppearance(preferences))
  }

  const setConsoleTheme = (enabled) => {
    consoleTheme.value = enabled
    document.documentElement.classList.toggle('gva-console-theme', enabled)
  }

  const toggleTabs = (e) => {
    config.showTabs = e
  }

  const toggleDevice = (e) => {
    if (e === 'mobile') {
      drawerSize.value = '100%'
      operateMinWith.value = '80'
    } else {
      drawerSize.value = '800'
      operateMinWith.value = '240'
    }
    device.value = e
  }

  const toggleDarkMode = (e) => {
    config.darkMode = e
  }

  // 监听系统主题变化
  watchEffect(() => {
    if (config.darkMode === 'auto') {
      isDark.value = preferredDark.value
      return
    }
    isDark.value = config.darkMode === 'dark'
  })

  const toggleConfigSideWidth = (e) => {
    config.layout_side_width = e
  }

  const toggleConfigSideCollapsedWidth = (e) => {
    config.layout_side_collapsed_width = e
  }

  const toggleConfigSideItemHeight = (e) => {
    config.layout_side_item_height = e
  }

  const toggleSideMode = (e) => {
    config.side_mode = e
  }

  const toggleTransition = (e) => {
    config.transition_type = e
  }

  const toggleGlobalSize = (e) => {
    config.global_size = e
  }

  const resetConfig = () => {
    applyAppearance()
  }

  // 监听色弱模式和灰色模式
  watchEffect(() => {
    document.documentElement.classList.toggle('html-weakenss', config.weakness)
    document.documentElement.classList.toggle('html-grey', config.grey)
  })

  watchEffect((onCleanup) => {
    if (!consoleTheme.value) {
      onCleanup(setBodyPrimaryColor(LEGACY_PRIMARY_COLOR, isDark.value ? 'dark' : 'light'))
      return
    }
    if (config.primaryColorMode !== 'custom') return

    const colors = customConsoleColors(config.primaryColor, isDark.value)
    const style = document.documentElement.style
    for (const [property, value] of Object.entries(colors)) {
      style.setProperty(property, value)
    }
    onCleanup(() => {
      for (const property of Object.keys(colors)) style.removeProperty(property)
    })
  })

  return {
    isDark,
    device,
    drawerSize,
    operateMinWith,
    config,
    toggleTheme,
    toggleDevice,
    toggleWeakness,
    toggleGrey,
    togglePrimaryColor,
    useProductPrimaryColor,
    applyAppearance,
    setConsoleTheme,
    toggleTabs,
    toggleDarkMode,
    toggleConfigSideWidth,
    toggleConfigSideCollapsedWidth,
    toggleConfigSideItemHeight,
    toggleSideMode,
    toggleTransition,
    resetConfig,
    toggleGlobalSize
  }
})
