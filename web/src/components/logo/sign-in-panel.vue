<template>
  <aside class="sign-in-brand-panel">
    <div class="sign-in-brand-mark">
      <Logo :size="6" />
    </div>
  </aside>
</template>

<script setup>
import Logo from './index.vue'

defineOptions({ name: 'SignInBrandPanel' })
</script>

<style scoped>
.sign-in-brand-panel {
  display: none;
  height: 100%;
  width: 50%;
  flex: 0 0 50%;
  place-items: center;
  background: #152737 url('@/assets/brand/operations-background.webp') center / cover no-repeat;
}

.sign-in-brand-mark {
  display: grid;
  place-items: center;
  padding: 16px;
  border-radius: 16px;
  background: #f7f7f8;
}

@media (min-width: 768px) {
  .sign-in-brand-panel {
    display: grid;
  }
}
</style>
