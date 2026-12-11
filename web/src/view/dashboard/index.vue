<template>
  <section class="dashboard">
    <header class="dashboard-header">
      <h1>仪表盘</h1>
      <p class="dashboard-date">{{ today }}</p>
    </header>

    <div class="dashboard-grid grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-3">
      <gva-card>
        <gva-chart :type="1" title="访问人数" />
      </gva-card>
      <gva-card>
        <gva-chart :type="2" title="新增客户" />
      </gva-card>
      <gva-card>
        <gva-chart :type="3" title="解决数量" />
      </gva-card>
    </div>

    <div class="dashboard-grid grid grid-cols-1 items-start xl:grid-cols-12">
      <gva-card title="内容数据" class="xl:col-span-8">
        <gva-chart :type="4" />
      </gva-card>

      <div class="dashboard-grid flex min-w-0 flex-col xl:col-span-4">
        <gva-card title="快捷功能">
          <gva-quick-link />
        </gva-card>
        <gva-card title="开源许可">
          <gva-notice />
        </gva-card>
      </div>
    </div>
  </section>
</template>

<script setup>
  import { computed } from 'vue'
  import { GvaCard, GvaChart, GvaNotice, GvaQuickLink } from './components'

  const today = computed(() => {
    try {
      const d = new Date()
      return d.toLocaleDateString('zh-CN', {
        year: 'numeric',
        month: '2-digit',
        day: '2-digit'
      })
    } catch {
      return new Date().toISOString().slice(0, 10)
    }
  })

  defineOptions({
    name: 'Dashboard'
  })
</script>

<style scoped>
.dashboard {
  display: grid;
  gap: var(--gva-content-gap);
  min-width: 0;
  color: var(--gva-text);
}

.dashboard-header h1 {
  margin: 0;
  font-size: 18px;
  font-weight: 600;
}

.dashboard-date {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--gva-text-secondary);
  font-variant-numeric: tabular-nums;
}

.dashboard-grid {
  gap: var(--gva-content-gap);
}
</style>

