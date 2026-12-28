<template>
  <div class="policy">
    <section class="schedule">
      <div class="section-bar">
        <h3><el-icon><Calendar /></el-icon>工作日历<small>北京时间</small></h3>
        <el-button type="primary" link :icon="Calendar" @click="calendar.openYear()">查看全年非工作日</el-button>
      </div>
      <div class="schedule-row">
        <span class="policy-label">工作日</span>
        <el-checkbox-group v-model="policy.days" aria-label="正常工作日">
          <el-checkbox-button v-for="(day, i) in days" :key="day" :value="i + 1">{{ day }}</el-checkbox-button>
        </el-checkbox-group>
        <el-switch :model-value="!policy.ignoreNational" active-text="同步法定节假日及补班" @change="policy.ignoreNational = !$event" />
      </div>
      <div class="schedule-row">
        <span class="policy-label">工作时段</span>
        <div class="time-range">
          <el-time-picker v-model="policy.start" format="HH:mm" value-format="HH:mm" :clearable="false" aria-label="上班时间" />
          <small>至</small>
          <el-time-picker v-model="policy.end" format="HH:mm" value-format="HH:mm" :clearable="false" aria-label="下班时间" />
        </div>
      </div>
      <OnCallCalendar
        ref="calendar" :policy="policy" :calendars="calendars" :saving="saving" :save-exceptions="saveExceptions"
      />
    </section>
    <RecoveryDelay v-model="policy" />
    <section class="team">
      <div class="section-bar">
        <h3><el-icon><UserFilled /></el-icon>责任工程师<small>同级同时拨号</small></h3>
        <el-button link type="primary" :icon="Refresh" @click="$emit('refresh')">刷新名单</el-button>
      </div>
      <small v-if="hasUnavailable" class="warning">请重新选择失效账号</small>
      <div class="level-table">
        <div class="level-line level-head">
          <span>呼叫级别</span><span>责任人（可多选）</span><span>联系电话</span>
        </div>
        <div v-for="level in visibleLevels" :key="level" class="call-level level-line">
          <span class="level-label">{{ levels[level - 1] }}</span>
          <el-select
            :model-value="members(level).map(optionValue)" multiple filterable clearable allow-create default-first-option
            collapse-tags collapse-tags-tooltip :max-collapse-tags="2" :reserve-keyword="false"
            :placeholder="choices.length ? '选择工程师或客户账号' : '输入姓名，按回车添加'"
            :aria-label="levels[level - 1] + '工程师'" @change="choose(level, $event)"
          >
            <el-option-group v-for="group in groups" :key="group.label" :label="group.label">
              <el-option
                v-for="e in group.items" :key="e.key" :value="e.key"
                :label="e.name + (e.username && e.username !== e.name ? ' · ' + e.username : '')"
              />
            </el-option-group>
            <el-option
              v-for="c in extraOptions(level)" :key="optionValue(c)" :value="optionValue(c)"
              :label="c.name + (accountKey(c) ? '（已失效）' : '')"
            />
          </el-select>
          <el-popover
            v-if="members(level).length" trigger="click" placement="bottom-end" :width="360"
            :title="levels[level - 1] + '联系电话'" popper-class="oncall-number-editor"
          >
            <template #reference>
              <button
                class="edit-phones" type="button" :class="{ warning: missing(level) }"
                :aria-label="'编辑' + levels[level - 1] + '联系电话'"
              >
                <span>{{ phoneSummary(level) }}</span>
                <PhoneArea v-if="members(level).length === 1" :contact="members(level)[0]" />
                <el-icon><EditPen /></el-icon>
              </button>
            </template>
            <div class="phone-list">
              <div v-for="contact in members(level)" :key="optionValue(contact)" class="phone-item">
                <div class="phone-name">
                  <b>{{ contact.name }}</b>
                  <el-button
                    v-if="profilePhone(contact) && contact.phone !== profilePhone(contact)"
                    type="primary" link size="small" @click="setPhone(contact, profilePhone(contact))"
                  >恢复账号号码</el-button>
                </div>
                <el-input :model-value="contact.phone" type="tel" @update:model-value="setPhone(contact, $event)" maxlength="16" placeholder="填写电话" :aria-label="levels[level - 1] + contact.name + '电话'" />
                <DialOptions v-model="contact.dialMode" :phone="contact.phone" />
              </div>
            </div>
          </el-popover>
          <span v-else class="muted">—</span>
          <el-button v-if="level > 1" link :icon="Delete" class="remove-level" :aria-label="'删除' + levels[level - 1]" @click="removeLevel(level)" />
        </div>
      </div>
      <el-button v-if="visibleLevels < levels.length" :icon="Plus" class="add-level" type="primary" link @click="visibleLevels++">
        添加{{ levels[visibleLevels] }}
      </el-button>
    </section>
    <el-dialog v-model="show" title="策略试算 · 不会真实拨号" width="min(620px, 96vw)" append-to-body destroy-on-close>
      <p class="hint">按当前草稿推演，无需保存或启用。号码和耗时均为模拟数据。</p>
      <div class="line">
        <el-date-picker v-model="at" type="datetime" format="YYYY-MM-DD HH:mm" value-format="YYYY-MM-DD HH:mm" :clearable="false" aria-label="报警时间" />
        <el-radio-group v-model="severity">
          <el-radio-button v-for="level in alertSeverities" :key="level.value" :value="level.value">{{ level.label }}</el-radio-button>
        </el-radio-group>
      </div>
      <div class="line">
        <el-select v-model="scenario" style="width: 230px" aria-label="模拟回执">
          <el-option v-for="(name, key) in options" :key="key" :value="key" :label="name" />
        </el-select>
        <el-button type="primary" :loading="running" @click="run">重新试算</el-button>
      </div>
      <div v-if="result" class="outcome">
        <strong>{{ outcomes[result.callStatus] }}</strong>
        <span>共 {{ result.calls?.length || 0 }} 条拨号记录</span>
        <OnCallHistory :alarm="result" rehearsal />
      </div>
    </el-dialog>
  </div>
</template>
<script setup>
import { computed, ref, watch } from 'vue'
import { Calendar, Delete, EditPen, Plus, Refresh, UserFilled } from '@element-plus/icons-vue'
import { rehearseOnCall } from '../api/site-control.js'
import { ElMessage } from 'element-plus'
import DialOptions from './dial-options.vue'
import PhoneArea from './phone-area.vue'
import RecoveryDelay from './recovery-delay.vue'
import { delaySchedule } from './on-call-delay.js'
import OnCallCalendar from './on-call-calendar.vue'
import { alertSeverities } from './alert-severity.js'
import OnCallHistory from './on-call-history.vue'

defineEmits(['refresh'])
const calendar = ref()
const policy = defineModel({ type: Object, required: true })
const props = defineProps({
  engineers: { type: Array, default: () => [] },
  calendars: { type: Object, required: true },
  saving: Boolean,
  saveExceptions: { type: Function, required: true }
})
const choices = computed(() => props.engineers.map((e) => ({ ...e, key: e.employeeId ? 'employee:' + e.employeeId : e.adminUserId })))
const groups = computed(() => [
  { label: '已派工程师', items: choices.value.filter((e) => !e.employeeId) },
  { label: '客户账号', items: choices.value.filter((e) => e.employeeId) }
].filter((group) => group.items.length))
function accountKey(contact) {
  return contact.employeeId ? 'employee:' + contact.employeeId : contact.engineerId
}
const hasUnavailable = computed(() => policy.value.contacts.some((c) => accountKey(c) && !choices.value.some((e) => e.key === accountKey(c))))
const levels = ['一级', '二级', '三级', '四级']
const visibleLevels = ref(1)
watch(policy, (value) => {
  visibleLevels.value = value.contacts.reduce((last, c) => Math.max(last, c.level), 1)
}, { immediate: true })
const members = (level) => policy.value.contacts.filter((c) => c.level === level)
const optionValue = (contact) => accountKey(contact) || contact.name
function extraOptions(level) {
  return members(level).filter((c) => !choices.value.some((e) => e.key === optionValue(c)))
}
function profilePhone(contact) {
  return choices.value.find((e) => e.key === accountKey(contact))?.phone?.replace(/\s/g, '') || ''
}
function setPhone(contact, value) {
  if (contact.phone !== value.trim()) {
    contact.phone = value.trim()
    contact.dialMode = 'auto'
  }
}
function missing(level) {
  return members(level).filter((c) => !/^\+?[0-9]{7,15}$/.test(c.phone)).length
}
function phoneSummary(level) {
  const people = members(level)
  if (missing(level)) return people.length === 1 ? '填写号码' : missing(level) + ' 个待补全'
  return people.length === 1 ? people[0].phone : people.length + ' 个号码'
}
function choose(level, selected) {
  const existing = new Map(members(level).map((c) => [optionValue(c), c]))
  const next = selected.map((key) => {
    if (existing.has(key)) return existing.get(key)
    const account = choices.value.find((e) => e.key === key)
    const contact = {
      level, engineerId: account?.adminUserId || undefined, employeeId: account?.employeeId,
      name: account?.name || String(key).trim()
    }
    return { ...contact, phone: profilePhone(contact) }
  }).filter((c) => c.name)
  policy.value.contacts = [...policy.value.contacts.filter((c) => c.level !== level), ...next].sort((a, b) => a.level - b.level)
}
function removeLevel(level) {
  policy.value.contacts = policy.value.contacts.filter((c) => c.level !== level)
    .map((c) => c.level > level ? { ...c, level: c.level - 1 } : c)
  visibleLevels.value--
}
const days = ['周一', '周二', '周三', '周四', '周五', '周六', '周日']
const show = ref(false)
const severity = ref(1)
const at = ref(new Date(Date.now() + 8 * 3600000).toISOString().slice(0, 10) + ' 20:00')
const scenario = ref('1')
const sample = computed(() => policy.value.contacts.length ? policy.value.contacts : [{ level: 1, name: '示例工程师' }])
const options = computed(() => ({
  ...Object.fromEntries(sample.value.map((c, i) => [i + 1, levels[c.level - 1] + ' · ' + c.name + ' 按 1 确认'])),
  exhausted: '全部未确认', early: '等待期间恢复', mid: '拨号期间恢复', time_out: '全部回调超时', answer_fail: '近期已接听'
}))
const outcomes = {
  confirmed: '已按 1 确认', exhausted: '全部未确认', answer_fail: '近期已接听，停止升级', stopped: '恢复停拨',
  work_hours: '工作时间，不拨号', not_critical: '非一级报警，不拨号'
}
const result = ref(null)
const running = ref(false)
let request = 0
async function run() {
  const id = ++request
  result.value = null
  running.value = true
  try {
    const confirmAt = Number(scenario.value) || 0
    const response = await rehearseOnCall({
      policy: { ...policy.value, contacts: sample.value.map(({ name, level }) => ({ name, level })) },
      at: at.value, severity: severity.value, scenario: confirmAt ? 'person' : scenario.value, confirmAt
    })
    if (request === id && response.code === 0) result.value = response.data
  } catch {
    // The shared request handler displays the error.
  } finally {
    if (request === id) running.value = false
  }
}
watch([at, scenario, severity], () => { if (show.value) run() })
defineExpose({ open() {
  const { error } = delaySchedule(policy.value)
  if (error) return ElMessage.warning(error)
  if (!options.value[scenario.value]) scenario.value = '1'
  show.value = true
  run()
} })
</script>
<style scoped>
.policy { container: call-policy / inline-size; font-size: 14px; }
.schedule, .team { padding: 18px 0; }
.schedule { border-bottom: 1px solid var(--el-border-color-lighter); }
.section-bar, h3, .time-range, .phone-name, .line {
  display: flex; align-items: center; gap: 10px;
}
.section-bar, .phone-name { justify-content: space-between; }
.section-bar, .line { flex-wrap: wrap; }
h3 { font-size: 15px; font-weight: 600; line-height: 24px; gap: 8px; }
h3 .el-icon { font-size: 17px; color: var(--el-color-primary); }
small, .hint, .muted { font-size: 13px; color: var(--el-text-color-secondary); font-weight: 400; }
h3 small { margin-left: 3px; font-size: 12px; }
.schedule-row { display: grid; align-items: center; grid-template-columns: 78px 380px 1fr; gap: 12px; margin-top: 14px; }
.policy :deep(.policy-label) {
  width: 4em; font-size: 13px; color: var(--el-text-color-regular);
  text-align: justify; text-align-last: justify; text-justify: inter-character;
}
.schedule-row :deep(.el-checkbox-button__inner) { padding: 8px 11px; }
.schedule-row :deep(.el-switch__label *) { font-size: 13px; }
.policy :deep(.el-date-editor--time) { width: 116px; }
.level-table { margin-top: 12px; border: 1px solid var(--el-border-color-lighter); border-radius: 8px; overflow: hidden; }
.level-line { display: grid; grid-template-columns: 86px minmax(0, 1fr) 212px 28px; align-items: center; gap: 14px; padding: 10px 16px; }
.level-head { font-size: 12px; color: var(--el-text-color-regular); background: var(--el-fill-color-light); }
.call-level + .call-level { border-top: 1px solid var(--el-border-color-lighter); }
.level-label { display: flex; align-items: center; gap: 8px; font-weight: 500; }
.level-label::before { content: ''; height: 8px; width: 8px; border-radius: 50%; background: var(--el-color-primary); box-shadow: 0 0 0 3px var(--el-color-primary-light-9); }
.call-level :deep(.el-select__selection) { flex-wrap: nowrap; overflow: hidden; }
.call-level :deep(.el-select__selected-item:not(.el-select__input-wrapper)) { max-width: 40%; }
.call-level :deep(.el-tag) { max-width: 100%; }
.call-level :deep(.el-tag__content) { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.edit-phones { min-width: 0; white-space: nowrap; background: transparent; color: var(--el-color-primary); display: flex; align-items: center; gap: 7px; border: 0; padding: 6px 0; font: inherit; cursor: pointer; font-variant-numeric: tabular-nums; }
.edit-phones:hover span { text-decoration: underline; }
.remove-level { color: var(--el-text-color-secondary); }
.remove-level:hover { color: var(--el-color-danger); }
.add-level { margin: 12px 0 0; }
.warning { color: var(--el-color-danger); }
.phone-list { max-height: min(54vh, 380px); overflow: auto; padding: 1px 3px; }
.phone-name { margin: 6px 0; font-size: 13px; overflow-wrap: anywhere; }
.phone-item + .phone-item { margin-top: 12px; padding-top: 10px; border-top: 1px solid var(--el-border-color-lighter); }
:global(.oncall-number-editor) { max-width: calc(100vw - 24px); }
.line { margin: 10px 0; }
.line :deep(.el-date-editor) { width: 190px; }
.outcome { border-top: 1px solid var(--el-border-color-light); padding-top: 15px; margin-top: 16px; }
.outcome > strong { margin-right: 16px; font-size: 16px; }
@container call-policy (max-width: 735px) {
  .schedule-row { grid-template-columns: 70px minmax(0, 1fr); }
  .schedule-row .el-switch { grid-column: 2; }
  .level-line { grid-template-columns: 64px minmax(0, 1fr) 174px 20px; gap: 8px; padding: 10px; }
}
@container call-policy (max-width: 485px) {
  .schedule-row { grid-template-columns: minmax(0, 1fr); gap: 8px; }
  .schedule-row > *, .schedule-row .el-switch { grid-column: 1; }
  .schedule-row :deep(.el-checkbox-button__inner) { padding: 8px 5px; font-size: 12px; }
  .level-line { grid-template-columns: 30px minmax(0, 1fr) 45px 20px; gap: 5px; padding: 9px 6px; font-size: 12px; }
  .level-label::before, .edit-phones span { display: none; }
  .edit-phones { justify-content: center; font-size: 17px; }
  .level-head span:nth-child(3) { font-size: 0; }
  .level-head span:nth-child(3)::after { content: '电话'; font-size: 12px; }
}
</style>
