<template>
  <div>
    <p class="license-notice">使用开源版时请遵守 Apache License 2.0，并按许可证要求保留适用声明。</p>
    <a :href="COMMERCIAL_LINKS.purchase" target="_blank" rel="noopener noreferrer" class="license-link">
      购买商业授权
    </a>
  </div>
</template>

<script setup>
  import { COMMERCIAL_LINKS } from '@/config/external-links'
</script>

<style scoped>
.license-notice {
  margin: 0 0 8px;
  color: var(--gva-text-secondary);
}

.license-link {
  color: var(--gva-link);
  text-decoration: underline;
  text-underline-offset: 2px;
}
</style>

