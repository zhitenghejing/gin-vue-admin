<template>
  <header class="gva-about">
    <Logo :size="1.75" />
    <div>
      <h1>{{ CONSOLE_NAME }}</h1>
      <p>管理客户、站点、工程师派工和夜莺访问授权。</p>
    </div>
  </header>
</template>

<script setup>
import Logo from '@/components/logo/index.vue'
import { CONSOLE_NAME } from '@/core/console-brand'

defineOptions({ name: 'About' })
</script>

<style scoped>
.gva-about {
  display: flex;
  align-items: center;
  gap: 12px;
}

.gva-about h1 {
  margin: 0;
  color: var(--gva-text);
  font-weight: 600;
  font-size: 18px;
}

.gva-about p {
  margin: 4px 0 0;
  color: var(--gva-text-secondary);
}
</style>
