<template>
  <div class="gva-theme-card-bg">
    <button
      type="button"
      class="gva-theme-color-option gva-theme-colors-product"
      :aria-pressed="productTheme"
      @click="emit('use-product')"
    >
      <span class="gva-theme-swatch product-swatch" aria-hidden="true"></span>
      跟随产品主题
    </button>

    <div class="gva-theme-colors-grid" aria-label="预设颜色">
      <button
        v-for="item in presetColors"
        :key="item.color"
        type="button"
        class="gva-theme-color-option"
        :aria-pressed="!productTheme && modelValue.toLowerCase() === item.color"
        @click="selectColor(item.color)"
      >
        <span class="gva-theme-swatch" :style="{ backgroundColor: item.color }" aria-hidden="true"></span>
        {{ item.name }}
      </button>
    </div>

    <div class="gva-theme-custom-color">
      <div>
        <div class="gva-theme-text-main font-medium">自定义颜色</div>
        <code class="gva-theme-text-sub">{{ modelValue.toUpperCase() }}</code>
      </div>
      <el-color-picker
        v-model="customColor"
        aria-label="自定义颜色"
        :predefine="presetColors.map(item => item.color)"
        @change="selectColor"
      />
    </div>
  </div>
</template>

<script setup>
import { ref, watch } from 'vue'

defineOptions({
  name: 'ThemeColorPicker'
})

const props = defineProps({
  modelValue: {
    type: String,
    required: true
  },
  productTheme: Boolean
})

const emit = defineEmits(['update:modelValue', 'use-product'])
const customColor = ref(props.modelValue)

const presetColors = [
  { color: '#3b82f6', name: '经典蓝' },
  { color: '#8bb5d1', name: '晨雾蓝' },
  { color: '#a8c8a8', name: '薄荷绿' },
  { color: '#d4a5a5', name: '玫瑰粉' },
  { color: '#c8a8d8', name: '薰衣草' },
  { color: '#f0c674', name: '暖阳黄' },
  { color: '#b8b8b8', name: '月光银' },
  { color: '#d8a8a8', name: '珊瑚橙' },
  { color: '#a8d8d8', name: '海雾青' },
  { color: '#c8c8a8', name: '橄榄绿' },
  { color: '#d8c8a8', name: '奶茶棕' },
  { color: '#a8a8d8', name: '梦幻紫' },
  { color: '#c8d8a8', name: '抹茶绿' }
]

function selectColor(color) {
  if (color) {
    emit('update:modelValue', color)
  } else {
    customColor.value = props.modelValue
  }
}

watch(() => props.modelValue, (color) => {
  customColor.value = color
})
</script>

<style scoped>
.gva-theme-color-option {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  gap: 6px;
  text-align: start;
}

.gva-theme-colors-product {
  width: 100%;
  margin-bottom: 8px;
}

.gva-theme-colors-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(96px, 1fr));
  gap: 6px;
}

.gva-theme-swatch {
  width: 14px;
  height: 14px;
  flex-shrink: 0;
  border: 1px solid var(--gva-border);
  border-radius: 4px;
}

.product-swatch {
  background: #6c53b1;
}

.gva-theme-custom-color {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-top: 10px;
  padding-top: 10px;
  border-top: 1px solid var(--gva-border);
}
</style>
