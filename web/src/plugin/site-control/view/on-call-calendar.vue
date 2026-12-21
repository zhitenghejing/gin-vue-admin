<template>
  <div class="adjustments">
    <span class="policy-label">调班调休</span>
    <div v-for="(dates, key) in dateGroups" :key="key" class="date-column">
      <button type="button" class="add" :class="kindClass[key]" :disabled="saving" @click="openPicker(key)">
        <el-icon><Plus /></el-icon>添加{{ names[key] }}
      </button>
      <ul v-if="dates.length" class="date-list" :aria-label="names[key] + '日期'">
        <li v-for="date in dates" :key="date">
          <time :datetime="date">{{ date }}</time><span class="weekday">周{{ weekdays[weekday(date)] }}</span>
          <el-button link :icon="Delete" :disabled="saving" :aria-label="'删除 ' + date" title="删除" @click="remove(date)" />
        </li>
      </ul>
    </div>

    <el-dialog
      v-model="open" :title="annual ? '全年非工作日' : '添加' + names[mode]" class="oncall-calendar-dialog"
      :width="annual ? 'min(1160px, 96vw)' : 'min(704px, 94vw)'" align-center append-to-body destroy-on-close
      :close-on-click-modal="false" :show-close="!saving" :close-on-press-escape="!saving"
    >
      <div class="calendar-body" :class="{ annual }">
        <div class="calendar-toolbar">
          <div class="pick">
            <el-button :icon="ArrowLeft" :disabled="cursor <= minimum" :aria-label="annual ? '上一年' : '上个月'" @click="move(-1)" />
            <b>{{ year }} 年{{ annual ? '' : ' ' + (cursor % 12 + 1) + ' 月' }}</b>
            <el-button :icon="ArrowRight" :disabled="cursor >= maximum" :aria-label="annual ? '下一年' : '下个月'" @click="move(1)" />
            <span v-if="annual" class="rest-count">{{ total }} 天休息</span>
            <el-button v-else link @click="cursor = currentMonth()">本月</el-button>
          </div>
          <div v-if="annual" class="actions">
            <button v-for="key in ['work', 'holiday', 'reset']" :key="key" type="button" class="add"
              :class="mode === key ? kindClass[key] : 'neutral'" :aria-pressed="mode === key"
              :disabled="saving" @click="mode = key">{{ names[key] }}</button>
          </div>
          <span v-else class="hint">可跨月多选，再次点击取消</span>
        </div>
        <div class="legend">
          <span v-for="(label, key) in legend" :key="key"><i :class="key" />{{ label }}</span>
          <a v-if="annual && !policy.ignoreNational && official" :href="official.source" target="_blank" rel="noreferrer">放假通知 ↗</a>
        </div>
        <div v-if="policy.ignoreNational" class="hint">未同步法定日历</div>
        <div v-else-if="missingYears.length" class="hint">{{ missingYears.join('、') }} 年法定日历未收录，按每周工作日和客户调整计算。</div>
        <div class="months">
          <section v-for="month in months" :key="month.key">
            <header><b>{{ month.title }}</b><small>{{ month.count }} 天休息</small></header>
            <div class="days">
              <span v-for="day in weekdays" :key="day">{{ day }}</span>
              <span v-for="n in month.offset" :key="'pad' + n" />
              <button
                v-for="day in month.days" :key="day.date" type="button" :title="day.date + ' ' + day.label"
                :aria-label="day.date + ' ' + day.label" :aria-pressed="!!changes[day.date]"
                :class="[day.kind, { selected: changes[day.date] }]" :disabled="saving"
                @click="select(day.date)"
              >{{ day.number }}</button>
            </div>
          </section>
        </div>
        <div v-if="selected.length" class="selection">
          <button v-for="date in selected" :key="date" type="button" :disabled="saving" :class="kindClass[changes[date]]"
            :aria-label="'取消选择 ' + date" @click="delete changes[date]">
            {{ date }} {{ names[changes[date]] }} <el-icon><Close /></el-icon>
          </button>
        </div>
      </div>
      <template #footer>
        <div class="calendar-footer">
          <span v-if="!selected.length">客户调整优先于法定日历和每周工作日</span>
          <div v-else class="actions">
            <span>已选 {{ selected.length }} 天</span>
            <el-button link type="primary" :disabled="saving" @click="changes = {}">清空</el-button>
          </div>
          <div class="actions">
            <el-button :disabled="saving" @click="open = false">{{ selected.length || !annual ? '取消' : '关闭' }}</el-button>
            <el-button type="primary" :disabled="!selected.length" :loading="saving" @click="apply">保存</el-button>
          </div>
        </div>
      </template>
    </el-dialog>
  </div>
</template>
<script setup>
import { ref, computed } from 'vue'
import { Plus, ArrowLeft, ArrowRight, Close, Delete } from '@element-plus/icons-vue'

const props = defineProps({
  calendars: { type: Object, required: true },
  policy: { type: Object, required: true },
  saving: Boolean,
  saveExceptions: { type: Function, required: true }
})
const dateGroups = computed(() => {
  const groups = { holiday: [], work: [] }
  const { exceptions } = props.policy
  for (const date of Object.keys(exceptions).sort().reverse()) {
    groups[exceptions[date]].push(date)
  }
  return groups
})
const weekdays = '一二三四五六日'
const weekday = (date) => (new Date(date + 'T00:00:00Z').getUTCDay() + 6) % 7
const currentMonth = () => {
  const now = new Date(Date.now() + 8 * 3600000)
  return now.getUTCFullYear() * 12 + now.getUTCMonth()
}
const open = ref(false)
const annual = ref(false)
const mode = ref('work')
const changes = ref({})
const selected = computed(() => Object.keys(changes.value).sort())
const cursor = ref(currentMonth())
const minimum = 2020 * 12
const maximum = computed(() => 2100 * 12 - (annual.value ? 12 : 1))
const year = computed(() => Math.floor(cursor.value / 12))
const official = computed(() => props.calendars[year.value])
const legend = { rest: '周休', holiday: '法定放假', work: '法定补班', customerWork: '客户调班', customerRest: '客户调休' }
const kindClass = { work: 'customerWork', holiday: 'customerRest', reset: 'reset' }
const names = { work: '调班', holiday: '调休', reset: '恢复默认' }
function openPicker(kind, showYear = false) {
  annual.value = showYear
  mode.value = kind
  changes.value = {}
  cursor.value = showYear ? Math.floor(currentMonth() / 12) * 12 : currentMonth()
  open.value = true
}
defineExpose({ openYear: () => openPicker('work', true) })
function move(step) {
  cursor.value += step * (annual.value ? 12 : 1)
}
function select(date) {
  const old = props.policy.exceptions[date] || 'reset'
  if (changes.value[date] === mode.value || old === mode.value) delete changes.value[date]
  else changes.value[date] = mode.value
}
function dayInfo(date, index, calendar) {
  const p = props.policy
  const override = changes.value[date] || p.exceptions[date]
  if (override && override !== 'reset') return { kind: kindClass[override] }
  if (!p.ignoreNational && calendar?.holidays[date]) return { kind: 'holiday', label: calendar.holidays[date] + '放假' }
  if (!p.ignoreNational && calendar?.workdays[date]) return { kind: 'work' }
  return { kind: p.days.includes(index + 1) ? 'normal' : 'rest' }
}
const months = computed(() => Array.from({ length: annual.value ? 12 : Math.min(2, maximum.value - cursor.value + 1) }, (_, n) => {
  const key = cursor.value + n
  const y = Math.floor(key / 12)
  const i = key % 12
  const length = new Date(Date.UTC(y, i + 1, 0)).getUTCDate()
  const offset = (new Date(Date.UTC(y, i, 1)).getUTCDay() + 6) % 7
  const days = Array.from({ length }, (_, index) => {
    const date = new Date(Date.UTC(y, i, index + 1)).toISOString().slice(0, 10)
    const { kind, label } = dayInfo(date, (offset + index) % 7, props.calendars[y])
    return { number: index + 1, date, kind, label: label || legend[kind] || '工作日' }
  })
  const title = (annual.value ? '' : y + ' 年 ') + (i + 1) + ' 月'
  return { key, year: y, title, offset, days, count: days.filter((d) => ['rest', 'holiday', 'customerRest'].includes(d.kind)).length }
}))
const missingYears = computed(() => [...new Set(months.value.map((m) => m.year))].filter((y) => !props.calendars[y]))
const total = computed(() => months.value.reduce((n, m) => n + m.count, 0))
async function apply() {
  if (!selected.value.length || props.saving) return
  const next = { ...props.policy.exceptions }
  for (const date of selected.value) {
    if (changes.value[date] === 'reset') delete next[date]
    else next[date] = changes.value[date]
  }
  if (await props.saveExceptions(next)) open.value = false
}
function remove(date) {
  const next = { ...props.policy.exceptions }
  delete next[date]
  return props.saveExceptions(next)
}
</script>
<style scoped>
.adjustments, .calendar-body { font-size: 13px; color: var(--el-text-color-regular); }
.adjustments {
  display: grid; grid-template-columns: 72px repeat(2, minmax(0, 374px)); gap: 18px; margin-top: 14px;
}
.adjustments > span { line-height: 32px; }
.date-column > .add { width: fit-content; height: 32px; }
.actions, .add, .pick, .legend, .legend span, .selection, .selection button, .calendar-footer,
.calendar-toolbar, header, .date-list li { display: flex; align-items: center; gap: 8px; }
.calendar-toolbar, .legend, .calendar-footer, .selection { flex-wrap: wrap; }
.actions .el-button + .el-button { margin: 0; }
.add, .selection button {
  border: none; border-radius: 7px; padding: 7px 11px; font: inherit; font-weight: 500; cursor: pointer; gap: 5px;
}
.add:hover, .selection button:hover { box-shadow: inset 0 0 0 1px currentColor; }
button:disabled { cursor: not-allowed; opacity: .65; }
.date-list {
  --row-height: 38px;
  margin: 8px 0 0; list-style: none; padding: 0; overflow-y: auto; scrollbar-width: thin;
  box-sizing: content-box; max-height: calc(4 * var(--row-height));
  border: 1px solid var(--el-border-color-lighter); border-radius: 8px;
}
.date-list li { box-sizing: border-box; height: var(--row-height); padding: 0 14px; gap: 12px; font-variant-numeric: tabular-nums; }
.date-list li:hover { background: var(--el-fill-color-lighter); }
.date-list li + li { border-top: 1px solid var(--el-border-color-lighter); }
.date-list .el-button {
  margin-left: auto; width: 28px; height: 28px; padding: 0; border-radius: 6px;
  font-size: 16px; color: var(--el-text-color-secondary);
}
.date-list .el-button:hover { color: var(--el-color-danger); }
.selection button { font-weight: 500; font-size: 12px; line-height: 18px; border-radius: 5px; padding: 3px 9px; }
.weekday, .hint, .calendar-footer > span, small, .days span { font-size: 12px; color: var(--el-text-color-secondary); }
:global(.el-dialog.oncall-calendar-dialog) { padding: 20px 22px; border-radius: 16px; max-height: 94dvh; overflow-y: auto; }
.calendar-body { display: flex; flex-direction: column; gap: 12px; }
.calendar-toolbar, .calendar-footer, header { justify-content: space-between; }
.calendar-toolbar .el-button:not(.is-link) { width: 30px; height: 30px; margin: 0; padding: 0; }
.pick b { min-width: 92px; text-align: center; font-size: 14px; }
.annual .pick b { min-width: 62px; }
.rest-count, a { color: var(--el-color-primary); margin-left: 6px; }
.legend { font-size: 12px; gap: 8px 16px; }
.legend span { gap: 5px; }
.legend i { width: 12px; height: 12px; border-radius: 3px; }
.actions .add[aria-pressed="true"] { box-shadow: inset 0 0 0 1px currentColor; }
.months { display: grid; grid-template-columns: repeat(2, minmax(0,1fr)); gap: 12px; max-height: 48dvh; overflow-y: auto; }
.annual .months { grid-template-columns: repeat(4, minmax(0,1fr)); max-height: max(200px, calc(90dvh - 320px)); }
section { padding: 13px; border: 1px solid var(--el-border-color-lighter); border-radius: 10px; }
header { margin-bottom: 10px; }
.days { display: grid; grid-template-columns: repeat(7, 1fr); gap: 4px; text-align: center; font-variant-numeric: tabular-nums; }
.days button { padding: 0; line-height: 32px; border-radius: 6px; border: none; cursor: pointer; }
.days .normal { background: transparent; color: inherit; }
.annual .days button { line-height: 24px; font-size: 12px; }
.days button:hover { box-shadow: inset 0 0 0 1px currentColor; }
.days button.selected { box-shadow: inset 0 0 0 2px currentColor; font-weight: 600; }
.rest { background: #e1edff; color: #23528b; }
.holiday { background: #d7f5e9; color: #14644d; }
.work { background: #ffe4da; color: #994325; }
.customerWork { background: #eee6ff; color: #6335b5; }
.customerRest { background: #fff0ae; color: #835500; }
.neutral, .reset { background: var(--el-fill-color-light); color: var(--el-text-color-regular); }
.selection { max-height: 86px; overflow-y: auto; gap: 6px; padding: 1px; }
.calendar-footer { border-top: 1px solid var(--el-border-color-lighter); padding-top: 14px; font-size: 13px; }
.calendar-footer > :last-child { margin-left: auto; }
@container call-policy (max-width: 735px) {
  .adjustments { grid-template-columns: 70px repeat(2, minmax(0, 1fr)); gap: 12px; }
  .date-list li { gap: 8px; padding: 0 9px; }
}
@container call-policy (max-width: 485px) {
  .adjustments { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 8px; }
  .adjustments > span { display: none; }
  .date-list li { font-size: 12px; }
  .date-list li { padding: 0 6px; gap: 4px; }
}
@container call-policy (max-width: 375px) {
  .weekday { display: none; }
}
@media (max-width: 1020px) { .annual .months { grid-template-columns: repeat(3,minmax(0,1fr)); } }
@media (max-width: 790px) { .annual .months { grid-template-columns: repeat(2,minmax(0,1fr)); } }
@media (max-width: 640px) {
  .calendar-body .months { grid-template-columns: 1fr; max-height: 40dvh; }
  .legend { gap: 6px 10px; }
  .calendar-body { gap: 9px; }
  .annual .days button { line-height: 32px; }
  :global(.el-dialog.oncall-calendar-dialog) { padding: 16px; }
}
</style>
