<template>
  <div class="gva-theme-layout-options" role="group" aria-label="导航布局">
    <button
      v-for="layout in layoutModes"
      :key="layout.value"
      type="button"
      class="gva-theme-layout-card"
      :aria-pressed="modelValue === layout.value"
      @click="emit('update:modelValue', layout.value)"
    >
      <span class="gva-theme-layout-diagram" :class="'layout-' + layout.value" aria-hidden="true">
        <span class="gva-theme-layout-shape gva-theme-layout-top"></span>
        <span class="gva-theme-layout-shape gva-theme-layout-side" v-if="layout.value !== 'head'"></span>
        <span class="gva-theme-layout-shape gva-theme-layout-body"></span>
      </span>
      <span class="block font-semibold">{{ layout.label }}</span>
      <span class="block text-xs gva-theme-text-sub">{{ layout.description }}</span>
    </button>
  </div>
</template>

<script setup>
defineOptions({
  name: 'LayoutModeCard'
})

defineProps({
  modelValue: {
    type: String,
    default: 'normal'
  }
})

const emit = defineEmits(['update:modelValue'])

const layoutModes = [
  { value: 'normal', label: '经典布局', description: '左侧导航，顶部标题栏' },
  { value: 'head', label: '顶部导航', description: '水平导航栏布局' },
  { value: 'combination', label: '混合布局', description: '多级导航组合模式' },
  { value: 'sidebar', label: '侧栏常驻', description: '二级菜单会始终打开' }
]
</script>

<style scoped>
.gva-theme-layout-options {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(124px, 1fr));
  gap: 10px;
}

.gva-theme-layout-diagram {
  display: grid;
  width: 80px;
  height: 54px;
  grid-template: 10px 1fr / 16px 1fr;
  gap: 3px;
  margin: 0 auto 8px;
  padding: 4px;
  border: 1px solid var(--gva-border);
  border-radius: 6px;
  background: var(--gva-canvas);
}

.gva-theme-layout-shape {
  border-radius: 2px;
  background: var(--gva-fill-hover);
}

.gva-theme-layout-top {
  grid-column: 1 / -1;
}

.gva-theme-layout-side,
.layout-head .gva-theme-layout-top,
.layout-combination .gva-theme-layout-top {
  background: var(--gva-accent);
}

.layout-head .gva-theme-layout-body {
  grid-column: 1 / -1;
}

.layout-combination .gva-theme-layout-side {
  background: var(--gva-active-bg);
}

.layout-sidebar {
  grid-template-columns: 24px 1fr;
}
</style>
