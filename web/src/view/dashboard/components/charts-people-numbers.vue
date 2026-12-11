<template>
  <Chart :height="height" :options="chartOption" />
</template>

<script setup>
  import Chart from '@/components/charts/index.vue'
  import useChartOption from '@/hooks/charts'

  const props = defineProps({
    height: {
      type: String,
      default: '128px'
    },
    data: {
      type: Array,
      default: () => []
    }
  })

  const { chartOption } = useChartOption((theme) => ({
    grid: { left: 2, right: 2, top: 8, bottom: 4 },
    xAxis: { type: 'category', show: false, boundaryGap: false },
    yAxis: { type: 'value', show: false },
    series: [{
      data: props.data,
      type: 'line',
      smooth: true,
      symbolSize: 12,
      emphasis: { focus: 'series', itemStyle: { borderWidth: 2 } },
      itemStyle: { color: theme.accent },
      lineStyle: { width: 2, color: theme.accent },
      showSymbol: false,
      areaStyle: { opacity: 0.12, color: theme.accent }
    }]
  }))
</script>
