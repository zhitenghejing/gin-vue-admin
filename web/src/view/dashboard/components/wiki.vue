<template>
  <div class="grid grid-cols-2 gap-2">
    <a
      v-for="item in wikis"
      :key="item.url"
      :href="item.url"
      class="dashboard-doc-link"
      target="_blank"
    >
      {{ item.title }}
    </a>
  </div>
</template>

<script setup>
  const wikis = [
    {
      title: 'Vue3',
      url: 'https://v3.cn.vuejs.org/guide/introduction.html'
    },
    {
      title: 'GIN 文档',
      url: 'https://gin-gonic.com/'
    },
    {
      title: '上游框架文档',
      url: 'https://www.gin-vue-admin.com/'
    },
    {
      title: '插件市场',
      url: 'https://plugin.gin-vue-admin.com/'
    },
    {
      title: 'github 仓库',
      url: 'https://github.com/flipped-aurora/gin-vue-admin'
    }
  ]
</script>

<style scoped>
.dashboard-doc-link {
  color: var(--gva-link);
  text-decoration: underline;
  text-underline-offset: 2px;
}
</style>
