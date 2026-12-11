<template>
  <div class="flex justify-center">
    <div class="gva-theme-mode-selector">
      <button
        v-for="mode in themeModes"
        :key="mode.value"
        type="button"
        class="gva-theme-mode-item"
        :aria-pressed="modelValue === mode.value"
        @click="handleModeChange(mode.value)"
      >
        <el-icon>
          <component :is="mode.icon" />
        </el-icon>
        {{ mode.label }}
      </button>
    </div>
  </div>
</template>

<script setup>
import { Sunny, Moon, Monitor } from '@element-plus/icons-vue'

defineOptions({
  name: 'ThemeModeSelector'
})

defineProps({
  modelValue: {
    type: String,
    default: 'auto'
  }
})

const emit = defineEmits(['update:modelValue'])

const themeModes = [
  {
    value: 'light',
    label: '浅色',
    icon: Sunny
  },
  {
    value: 'dark',
    label: '深色',
    icon: Moon
  },
  {
    value: 'auto',
    label: '跟随系统',
    icon: Monitor
  }
]

const handleModeChange = (mode) => {
  emit('update:modelValue', mode)
}
</script>
