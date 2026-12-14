<template>
  <div class="gva-login-content">
    <header>
      <div>
        <img :src="CONSOLE_MARK" alt="" />
        {{ CONSOLE_NAME }}
      </div>
      <ThemeModeSelector
        :model-value="appStore.config.darkMode"
        @update:model-value="changeLoginTheme"
      />
    </header>
    <slot />
  </div>
</template>

<script setup>
import { useStorage } from '@vueuse/core'
import { CONSOLE_MARK, CONSOLE_NAME } from '@/core/console-brand'
import { useAppStore } from '@/pinia/modules/app'
import ThemeModeSelector from '@/view/layout/setting/components/themeModeSelector.vue'
import '@/assets/login/scene.css'

defineOptions({ name: 'SignInBrandPanel' })

const appStore = useAppStore()
const loginTheme = useStorage('zhihui.login.theme', 'auto')
appStore.toggleDarkMode(['light', 'dark'].includes(loginTheme.value) ? loginTheme.value : 'auto')

function changeLoginTheme(mode) {
  loginTheme.value = mode
  appStore.toggleDarkMode(mode)
}
</script>
