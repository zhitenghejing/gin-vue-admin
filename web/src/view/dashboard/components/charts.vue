<template>
  <div>
    <h2 v-if="title" class="chart-title">{{ title }}</h2>
    <slot v-else name="title" />

    <charts-content-number v-if="type === 4" height="14rem" />
    <div v-else class="chart-stat">
      <div>
        <el-statistic class="chart-stat-value" :value="268500" />
        <div class="chart-stat-change">
          +80% <el-icon class="align-middle"><TopRight /></el-icon>
        </div>
      </div>
      <charts-people-number v-if="data[type - 1]" :data="data[type - 1]" height="56px" />
    </div>
  </div>
</template>

<script setup>
  import chartsPeopleNumber from './charts-people-numbers.vue'
  import chartsContentNumber from './charts-content-numbers.vue'
  defineProps({
    type: {
      type: Number,
      default: 1
    },
    title: {
      type: String,
      default: ''
    }
  })

  const data = [
    [12, 22, 32, 45, 32, 78, 89, 92],
    [1, 2, 43, 5, 67, 78, 89, 12],
    [12, 22, 32, 45, 32, 78, 89, 92]
  ]
</script>

<style scoped>
.chart-title {
  margin: 0 0 8px;
  font-size: 14px;
  font-weight: 600;
}

.chart-stat {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: center;
  gap: 12px;
}

.chart-stat-value {
  --el-statistic-content-font-size: 24px;
  --el-statistic-content-font-weight: 600;
  --el-statistic-content-color: var(--gva-text);
  font-variant-numeric: tabular-nums;
}

.chart-stat-change {
  color: var(--gva-text-secondary);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
</style>
