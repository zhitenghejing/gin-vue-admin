<template>
  <section class="gva-about">
    <header class="gva-about-heading">
      <Logo :size="1.75" />
      <div>
        <h1>{{ CONSOLE_NAME }}</h1>
        <p>管理客户、站点、工程师派工和夜莺访问授权。</p>
      </div>
    </header>

    <el-card shadow="never">
      <template #header>
        <h2>开源组件与授权</h2>
      </template>
      <BottomInfo class="gva-about-credits" />
      <p>本框架版权归属 北京翻转极光科技有限责任公司</p>
      <div class="gva-about-links">
        <el-link href="https://github.com/flipped-aurora/gin-vue-admin/blob/main/LICENSE" type="primary" target="_blank" rel="noopener noreferrer">Apache License 2.0</el-link>
        <el-link :href="COMMERCIAL_LINKS.purchase" type="primary" target="_blank" rel="noopener noreferrer">商用授权说明</el-link>
      </div>
    </el-card>
  </section>
</template>

<script setup>
import BottomInfo from '@/components/bottomInfo/bottomInfo.vue'
import Logo from '@/components/logo/index.vue'
import { COMMERCIAL_LINKS } from '@/config/external-links'
import { CONSOLE_NAME } from '@/core/console-brand'

defineOptions({ name: 'About' })
</script>

<style scoped>
.gva-about {
  display: grid;
  gap: var(--gva-content-gap);
  max-width: 760px;
}

.gva-about-heading {
  display: flex;
  align-items: center;
  gap: 12px;
}

.gva-about h1,
.gva-about h2 {
  margin: 0;
  color: var(--gva-text);
  font-weight: 600;
}

.gva-about h1 {
  font-size: 18px;
}

.gva-about h2 {
  font-size: 16px;
}

.gva-about p {
  margin: 4px 0 0;
  color: var(--gva-text-secondary);
}

.gva-about .gva-about-credits {
  align-items: flex-start;
  justify-content: flex-start;
  flex-wrap: wrap;
  padding: 0;
  color: var(--gva-text);
}

.gva-about-credits :deep(a) {
  color: var(--gva-link);
}

.gva-about-links {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 16px;
  margin-top: 12px;
}
</style>
