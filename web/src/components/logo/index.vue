<script setup>
import { CONSOLE_MARK } from '@/core/console-brand'

defineProps({
  // Logo size in 16px units.
  size: {
    type: Number,
    default: 2
  }
})
</script>

<template>
  <img
    :src="CONSOLE_MARK"
    alt="致腾"
    :style="{ width: `${size * 16}px`, height: `${size * 16}px` }"
    class="object-contain shrink-0"
  />
</template>
