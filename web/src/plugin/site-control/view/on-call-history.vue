<template>
  <section class="history">
    <p v-if="alarm.callStatus === 'delayed'">等待恢复，计划于 {{ time(alarm.callDue) }} 首次拨号</p>
    <p v-else-if="alarm.callStatus === 'pending' && alarm.calls?.length">本级均未确认，等待呼叫下一级</p>
    <p v-else-if="alarm.callStatus === 'waiting' && !alarm.callMode">按 1 确认截止时间 {{ time(alarm.callDue) }}</p>
    <p v-else-if="alarm.callStatus === 'waiting'">等待话务平台回调，截止 {{ time(alarm.callDue) }}</p>
    <p v-else-if="alarm.callStatus === 'answer_fail' && !alarm.recoveredAt && !alarm.handledAt" class="attention">
      该号码近 10 分钟内已接听，停止升级。本条报警尚无人按 1 确认。
    </p>
    <p v-else-if="alarm.callStatus === 'contact_inactive'" class="warn">责任账号已停用或已结束派工，请人工跟进。</p>
    <p v-else-if="alarm.callStatus === 'unknown'" class="warn">回执未知，已暂停升级，请人工核实。</p>
    <p v-else-if="alarm.callStatus === 'exhausted'" class="warn">所有工程师均未确认，请人工跟进。</p>
    <p v-else-if="alarm.callStatus === 'stopped'">
      {{ alarm.recoveredAt ? '已恢复' : alarm.handledAt ? '已人工处理' : '任务已停止' }}，不再升级。
    </p>
    <div v-if="alarm.calls?.length" class="log">
      <details v-for="(call, index) in alarm.calls" :key="call.callId || index" class="round">
        <summary>
          <b class="level">{{ levelName(call, index) }}</b>
          <span class="contact">
            <strong>{{ call.name }} <span>{{ call.maskedPhone }}</span></strong>
            <time>{{ time(call.startedAt) }}<span v-if="elapsed(call)"> · {{ elapsed(call) }}</span></time>
          </span>
          <el-tag size="small" :type="tone(call.result)">{{ call.csid && call.result === 'calling' ? (call.submit ? '等待回调' : '提交中') : results[call.result] || call.result }}</el-tag>
          <el-icon><ArrowRight /></el-icon>
        </summary>
        <div class="record-details">
          <template v-if="call.result === 'contact_inactive'">账号已停用或已撤派，跳过拨号。</template>
          <template v-else>
            <div v-if="call.dialMode"><span>实际拨号</span>{{ call.dialedPhone || call.maskedPhone }} · {{ call.dialArea || '未识别' }} · {{ call.dialMode === 'auto' ? '自动' : '指定' }}{{ call.prefixed ? '加 0' : '不加 0' }}</div>
            <div v-if="call.csid"><span>请求编号 csid</span>{{ call.csid }}</div>
            <div><span>发起时间</span>{{ time(call.startedAt) }}</div>
            <div v-if="call.csid"><span>提交响应</span>{{ submission(call) }}</div>
            <div v-if="call.deadline"><span>回调截止</span>{{ time(call.deadline) }}</div>
            <div v-if="call.result === 'time_out'"><span>超时未接听</span>{{ time(call.updatedAt) }} · time_out</div>
            <div v-else-if="call.result !== 'calling'"><span>回执时间</span>{{ time(call.updatedAt) }}</div>
            <div v-if="call.answer"><span>平台回执</span>{{ call.answer }} · {{ reasons[call.result] }}</div>
            <div v-if="call.assigned" class="assigned">首次按 1 确认，已设为默认处理人</div>
            <div v-if="!rehearsal && call.callId"><span>呼叫编号</span>{{ call.callId }}</div>
          </template>
        </div>
      </details>
    </div>
    <div v-if="alarm.callMode && alarm.callPeriod" class="rule">
      {{ alarm.callPeriod.replace(/^手动调/, '客户调') }} · 首次接收 {{ time(alarm.callReceivedAt) }}<span v-if="!['work_hours', 'not_critical'].includes(alarm.callStatus) && (alarm.callDelayMinutes || alarm.callDelaySeconds)">
        · 恢复等待 {{ alarm.callDelayMinutes || 0 }} 分 {{ alarm.callDelaySeconds || 0 }} 秒
      </span>
    </div>
  </section>
</template>
<script setup>
import { ArrowRight } from '@element-plus/icons-vue'
defineProps({ alarm: { type: Object, required: true }, rehearsal: Boolean })
const results = {
  time_out: '超时未接听', answer_fail: '近期已接听', contact_inactive: '已跳过',
  calling: '等待回执', answered: '已接通', busy: '忙线', no_answer: '未接听',
  hangup: '挂断未确认', failed: '外呼失败', timeout: '确认超时', confirmed: '已按 1 确认',
  unknown: '结果未知', unconfirmed: '未确认'
}
const levelName = (call, index) => ['一级', '二级', '三级', '四级', '五级'][(call.level || index + 1) - 1]
const time = (value) => value ? new Date(new Date(value).getTime() + 28800000).toISOString().slice(0, 19).replace('T', ' ') : '—'
const reasons = { confirmed: '本次按 1 确认', unconfirmed: '本轮未接听或未按 1', answer_fail: '近 10 分钟内已接听' }
const submission = (call) => {
  if (!call.submit) return '暂无提交响应'
  return time(call.submittedAt) + ' · ' + (call.submit === 'unknown' ? '提交结果未知' : call.submit)
}
const elapsed = (call) => {
  if (call.result === 'calling' || !call.updatedAt || !call.startedAt) return ''
  const seconds = Math.max(0, Math.round((Date.parse(call.updatedAt) - Date.parse(call.startedAt)) / 1000))
  return seconds >= 60 ? Math.floor(seconds / 60) + '分' + (seconds % 60) + '秒' : seconds + '秒'
}
function tone(result) {
  if (result === 'confirmed') return 'success'
  if (['calling', 'answered'].includes(result)) return 'primary'
  if (['unknown', 'failed', 'time_out'].includes(result)) return 'danger'
  return 'warning'
}
</script>
<style scoped>
.history { font-size: 13px; line-height: 1.6; }
.rule { margin-top: 9px; color: var(--el-text-color-secondary); font-size: 12px; }
.attention { color: var(--el-color-warning-dark-2); }
.assigned { color: var(--el-color-success); }
.warn { color: var(--el-color-danger); }
.log { margin-top: 10px; border: 1px solid var(--el-border-color-lighter); border-radius: 9px; overflow: hidden; }
.round + .round { border-top: 1px solid var(--el-border-color-lighter); }
summary { display: grid; grid-template-columns: auto minmax(0, 1fr) auto 14px; align-items: center; gap: 12px; padding: 12px; cursor: pointer; list-style: none; }
summary::-webkit-details-marker { display: none; }
summary:hover, .round[open] { background: var(--el-fill-color-lighter); }
summary .el-icon { color: var(--el-text-color-secondary); transition: transform .15s; }
.round[open] summary .el-icon { transform: rotate(90deg); }
.level { font-size: 12px; color: var(--el-color-primary); background: var(--el-color-primary-light-9); border-radius: 5px; padding: 3px 7px; }
.contact { display: grid; gap: 3px; min-width: 0; overflow-wrap: anywhere; }
.contact strong { font-size: 14px; font-weight: 500; color: var(--el-text-color-primary); }
.contact strong span { font-size: 13px; font-weight: 400; color: var(--el-text-color-regular); margin-left: 4px; }
time, .record-details { color: var(--el-text-color-secondary); font-size: 12px; font-variant-numeric: tabular-nums; }
.record-details > div > span { display: inline-block; min-width: 88px; color: var(--el-text-color-regular); }
.record-details { padding: 0 12px 12px 62px; line-height: 1.85; overflow-wrap: anywhere; }
@media (max-width: 520px) {
  summary { gap: 6px; padding: 10px 6px; }
  .record-details { padding-left: 10px; }
}
</style>
