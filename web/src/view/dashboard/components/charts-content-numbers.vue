<template>
  <Chart :height="height" :options="chartOption" />
</template>

<script setup>
  import Chart from '@/components/charts/index.vue'
  import useChartOption from '@/hooks/charts'

  defineProps({
    height: {
      type: String,
      default: '128px'
    }
  })

  const months = ['2024-1', '2024-2', '2024-3', '2024-4', '2024-5', '2024-6', '2024-7', '2024-8']
  const data = [12, 22, 32, 45, 32, 78, 89, 92]

  const { chartOption } = useChartOption((theme) => ({
    textStyle: {
      color: theme.text,
      fontFamily: theme.fontFamily,
      fontSize: 12
    },
    grid: {
      left: 8,
      right: 8,
      top: 12,
      bottom: 8,
      containLabel: true
    },
    xAxis: {
      type: 'category',
      data: months,
      boundaryGap: false,
      axisLabel: {
        color: theme.secondaryText,
        formatter(value, index) {
          return index === 0 || index === months.length - 1 ? '' : value
        }
      },
      axisLine: { show: false },
      axisTick: { show: false },
      splitLine: {
        show: true,
        interval: (index) => index > 0 && index < months.length - 1,
        lineStyle: { color: theme.border }
      },
      axisPointer: {
        show: true,
        lineStyle: { color: theme.accent, width: 1 }
      }
    },
    yAxis: {
      type: 'value',
      axisLine: { show: false },
      axisLabel: {
        color: theme.secondaryText,
        formatter(value, index) {
          return index === 0 ? value : `${value}k`
        }
      },
      splitLine: {
        show: true,
        lineStyle: { type: 'dashed', color: theme.border }
      }
    },
    tooltip: {
      trigger: 'axis',
      backgroundColor: theme.surface,
      borderColor: theme.border,
      textStyle: {
        color: theme.text,
        fontFamily: theme.fontFamily,
        fontSize: 12
      },
      formatter(params) {
        const [point] = params
        if (!point) return ''
        return `${point.axisValueLabel}<br>总内容量 ${(Number(point.value) * 10000).toLocaleString()}`
      }
    },
    series: [{
      data,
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
