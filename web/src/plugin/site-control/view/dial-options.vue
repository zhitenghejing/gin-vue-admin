<template>
  <div v-if="valid" class="dial-options">
    <div v-if="mobile" class="rule">
      <span>拨号方式</span>
      <el-segmented
        :model-value="mode || 'auto'" :options="dialModes" size="small" aria-label="拨号方式"
        @update:model-value="mode = $event"
      />
    </div>
    <div class="preview" aria-live="polite">
      <span v-if="mobile && plan" class="region" :class="{ missing: !plan.area }">
        {{ plan.area || '未识别' }}{{ plan.corrected ? ' · 已纠正' : '' }}
      </span>
      <span v-if="plan">实际拨号 <b>{{ plan.destination }}</b></span>
      <span v-else>待查询</span>
    </div>
    <small v-if="mobile && plan && !plan.area && plan.mode === 'auto'">按原号码拨打，请核对是否需要加 0。</small>
  </div>
</template>
<script setup>
import { computed } from 'vue'
import { isMobile, dialModes, useDialPlan } from './dial-plan.js'
const props = defineProps({ phone: { type: String, default: '' } })
const mode = defineModel({ type: String, default: 'auto' })
const mobile = computed(() => isMobile(props.phone))
const valid = computed(() => /^\+?\d{7,15}$/.test(props.phone))
const plan = useDialPlan(() => props.phone, () => mode.value)
defineExpose({ plan })
</script>
<style scoped>
.dial-options { display: grid; gap: 8px; margin-top: 10px; font-size: 13px; color: var(--el-text-color-regular); }
.rule, .preview { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 6px; }
.rule :deep(.el-segmented) { --el-segmented-item-selected-bg-color: var(--el-color-primary); }
.preview { color: var(--el-text-color-secondary); min-height: 22px; }
.preview b { color: var(--el-text-color-primary); font-weight: 500; font-variant-numeric: tabular-nums; margin-left: 4px; }
.region { background: var(--el-fill-color-light); color: var(--el-text-color-regular); border-radius: 4px; font-size: 12px; padding: 3px 6px; }
small, .missing { color: var(--el-color-warning-dark-2); font-size: 12px; }
</style>
