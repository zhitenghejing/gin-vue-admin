<template>
  <section class="recovery-delay">
    <h3><el-icon><Timer /></el-icon>恢复等待时间</h3>
    <div v-for="(row, index) in [policy, ...policy.delayPeriods]" :key="index"
      class="delay-row" :class="{ editing: active?.index === index }">
      <span class="policy-label">{{ label(index) }}</span>
      <div class="delay-box">
        <div v-if="!index" class="remaining">
          <time v-for="range in schedule.ranges" :key="range">{{ range }}</time>
          <span v-if="!schedule.ranges.length">无剩余时段</span>
        </div>
        <div v-else-if="active?.index === index" class="range">
          <el-time-picker v-model="row.start" format="HH:mm" value-format="HH:mm" placeholder="开始时间"
            :clearable="false" :aria-label="label(index) + ' 开始时间'" />
          <span>至</span>
          <el-time-picker v-model="row.end" format="HH:mm" value-format="HH:mm" placeholder="结束时间"
            :clearable="false" :aria-label="label(index) + ' 结束时间'" />
          <small v-if="row.start && row.end && row.end < row.start">次日</small>
        </div>
        <div v-else class="range">
          <time>{{ row.start }} – {{ row.end }}</time>
          <small v-if="row.end < row.start">次日</small>
        </div>
        <div v-if="active?.index === index" class="duration">
          <el-input-number v-model="row.delayMinutes" :min="0" :max="120" :step="1" :precision="0"
            :aria-label="label(index) + ' 等待分钟数'" />
          <span>分</span>
          <el-input-number v-model="row.delaySeconds" :min="0" :max="59" :step="1" :precision="0"
            :aria-label="label(index) + ' 等待秒数'" />
          <span>秒</span>
        </div>
        <span v-else class="duration-text">{{ row.delayMinutes }} 分 {{ row.delaySeconds }} 秒</span>
      </div>
      <div class="actions">
        <template v-if="active?.index === index">
          <el-button link type="primary" :icon="Check" :disabled="!!schedule.error"
            title="完成" :aria-label="'完成' + label(index)" @click="active = null" />
          <el-button link :icon="Close" title="取消" :aria-label="'取消' + label(index)" @click="cancel" />
        </template>
        <template v-else>
          <el-button link type="primary" :icon="EditPen" :disabled="!!schedule.error"
            title="编辑" :aria-label="'编辑' + label(index)" @click="edit(index, row)" />
          <el-button v-if="index" class="delete" link :icon="Delete" :disabled="!!active"
            title="删除" :aria-label="'删除' + label(index)" @click="policy.delayPeriods.splice(index - 1, 1)" />
        </template>
      </div>
    </div>
    <div v-if="schedule.error && !incomplete" class="error" role="alert">{{ schedule.error }}</div>
    <el-button v-if="policy.delayPeriods.length < maxCustomPeriods && schedule.ranges.length"
      class="add-period" type="primary" link :icon="Plus" :disabled="!!schedule.error" @click="addPeriod">添加时间段</el-button>
  </section>
</template>
<script setup>
import { computed, shallowRef, watch } from 'vue'
import { Check, Close, Delete, EditPen, Plus, Timer } from '@element-plus/icons-vue'
import { delaySchedule, maxCustomPeriods, periodLabel as label } from './on-call-delay.js'

const policy = defineModel({ type: Object, required: true })
const schedule = computed(() => delaySchedule(policy.value))
const incomplete = computed(() => policy.value.delayPeriods.some((p) => !p.start || !p.end))
const active = shallowRef(null)

watch(policy, () => { active.value = null })
function edit(index, row) {
  // The default row shares its model with the calendar and contacts.
  const before = index ? { ...row } : { delayMinutes: row.delayMinutes, delaySeconds: row.delaySeconds }
  active.value = { index, before }
}
function addPeriod() {
  const index = policy.value.delayPeriods.push({ start: '', end: '', delayMinutes: 5, delaySeconds: 0 })
  active.value = { index }
}
function cancel() {
  const { index, before } = active.value
  const periods = policy.value.delayPeriods
  if (!before) periods.splice(index - 1, 1)
  else Object.assign(index ? periods[index - 1] : policy.value, before)
  active.value = null
}
</script>
<style scoped>
.recovery-delay { padding: 18px 0; border-bottom: 1px solid var(--el-border-color-lighter); }
h3, .range, .duration, .remaining, .actions { display: flex; align-items: center; gap: 10px; }
h3 { font-size: 15px; font-weight: 600; line-height: 24px; }
h3 .el-icon { font-size: 17px; color: var(--el-color-primary); }
.delay-row {
  display: grid; grid-template-columns: 78px minmax(0, 484px) 60px; align-items: center;
  min-height: 32px; gap: 12px; margin-top: 10px; font-size: 13px; color: var(--el-text-color-regular);
  font-variant-numeric: tabular-nums;
}
.delay-box {
  display: grid; grid-template-columns: minmax(0, 1fr) 80px; align-items: center; gap: 12px;
  padding: 6px 11px; border: 1px solid var(--el-border-color-lighter); border-radius: 8px;
}
.editing { grid-template-columns: 78px minmax(0, 690px) 60px; }
.editing .delay-box { grid-template-columns: minmax(0, 1fr) auto; border-color: var(--el-color-primary-light-5); }
.remaining { flex-wrap: wrap; gap: 5px 8px; color: var(--el-text-color-secondary); }
time { padding: 4px 10px; border-radius: 6px; background: var(--el-fill-color-light); color: var(--el-text-color-regular); }
.range :deep(.el-date-editor--time) { width: 116px; }
.range small, .delete { color: var(--el-text-color-secondary); }
.duration-text { white-space: nowrap; }
.duration .el-input-number { width: 112px; }
.duration span + .el-input-number { margin-left: 6px; }
.actions { gap: 4px; }
.actions .el-button { width: 28px; height: 28px; padding: 0; margin: 0; font-size: 16px; border-radius: 6px; }
.actions .el-button:not(:disabled):hover { background: var(--el-fill-color-light); }
.add-period { margin: 12px 0 0 90px; }
.delete:hover, .error { color: var(--el-color-danger); }
.error { margin: 8px 0 0 90px; font-size: 12px; }
@container call-policy (max-width: 800px) {
  .editing .delay-box { grid-template-columns: 1fr; gap: 8px; }
}
@container call-policy (max-width: 735px) {
  .delay-row { grid-template-columns: 70px minmax(0, 484px) 60px; }
  .error, .add-period { margin-left: 82px; }
}
@container call-policy (max-width: 485px) {
  .delay-row { grid-template-columns: 1fr 60px; gap: 4px; }
  .delay-box { grid-column: 1 / -1; grid-template-columns: minmax(0, 1fr) auto; padding: 6px 8px; gap: 6px; }
  .duration, .range, .remaining { gap: 6px; }
  .actions { grid-column: 2; grid-row: 1; }
  .error, .add-period { margin-left: 0; }
  .duration .el-input-number { width: min(108px, 36cqw); }
  .range :deep(.el-date-editor--time) { width: min(116px, 37cqw); }
}
</style>
