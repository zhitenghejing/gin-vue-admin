<template>
  <span v-if="isMobile(contact.phone) && plan" class="area" :class="{ missing: !plan.area }" :title="plan.area || '请核对拨号方式'">{{ plan.area || '未识别' }}</span>
</template>
<script setup>
import { isMobile, useDialPlan } from './dial-plan.js'
const props = defineProps({ contact: { type: Object, required: true } })
const plan = useDialPlan(() => props.contact.phone, () => props.contact.dialMode)
</script>
<style scoped>
.area { font-size: 12px; border-radius: 4px; padding: 2px 6px; color: var(--el-text-color-regular); background: var(--el-fill-color-light); white-space: nowrap; text-overflow: ellipsis; overflow: hidden; }
.missing { color: var(--el-color-warning-dark-2); background: var(--el-color-warning-light-9); }
</style>
