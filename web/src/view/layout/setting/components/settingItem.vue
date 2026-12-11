<template>
  <div class="gva-theme-setting-item">
    <div class="flex items-center flex-wrap gap-2">
      <span class="gva-theme-setting-label">{{ label }}</span>
      <slot name="suffix" />
    </div>
    <div class="flex items-center">
      <slot />
    </div>
  </div>
</template>

<script setup>
defineOptions({
  name: 'SettingItem'
})

defineProps({
  label: {
    type: String,
    required: true
  }
})
</script>
