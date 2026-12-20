<template>
  <el-drawer
    v-model="visible" title="报警电话 · OnCall 排班" size="min(690px, 96vw)"
    destroy-on-close :close-on-click-modal="false" :before-close="close" @closed="clear"
  >
    <el-form v-if="settings" label-position="top" :disabled="saving" @submit.prevent>
      <el-alert
        v-if="!settings.gatewayReady" type="warning" :closable="false" show-icon
        title="外呼网关未配置。可先保存停用的排班，配置网关后再启用。"
      />
      <el-form-item label="客户" class="mt-3">
        <el-select
          :model-value="draft?.tenantId" filterable placeholder="选择客户配置独立排班"
          no-data-text="暂无客户" @change="selectTenant"
        >
          <el-option
            v-for="tenant in settings.tenants" :key="tenant.id" :value="tenant.id"
            :label="tenant.name + (policies.get(tenant.id)?.enabled ? ' · 已启用' : '')"
          />
        </el-select>
      </el-form-item>
      <template v-if="draft">
        <div class="line">
          <el-switch v-model="draft.enabled" active-text="启用报警电话" :disabled="!settings.gatewayReady && !draft.enabled" />
          <el-checkbox v-model="draft.includeWarnings">同时呼叫 2 级警告</el-checkbox>
        </div>
        <div class="line">
          <span>每人确认时限</span>
          <el-input-number v-model="draft.timeoutSeconds" :min="30" :max="300" :precision="0" :step="10" aria-label="确认时限（秒）" />
          <span>秒</span>
        </div>
        <p class="note">
          默认呼叫 1 级严重报警。按中控收到报警时的北京时间匹配班次，无人值班时不拨号。
          接通后按 1 确认，未接、挂断或超时未确认时按顺序呼叫下一位，每人一次。
        </p>
        <section v-for="(shift, i) in draft.shifts" :key="i" class="shift">
          <div class="line between">
            <strong>班次 {{ i + 1 }}</strong>
            <el-button type="danger" link @click="draft.shifts.splice(i, 1)">删除班次</el-button>
          </div>
          <el-checkbox-group v-model="shift.days" aria-label="每周重复">
            <el-checkbox v-for="(day, d) in DAYS" :key="day" :value="d + 1">{{ day }}</el-checkbox>
          </el-checkbox-group>
          <div class="line">
            <el-time-picker v-model="shift.start" format="HH:mm" value-format="HH:mm" :clearable="false" aria-label="上班时间" />
            <span>至</span>
            <el-time-picker v-model="shift.end" format="HH:mm" value-format="HH:mm" :clearable="false" aria-label="下班时间" />
            <span v-if="shift.end <= shift.start" class="note">{{ shift.end === shift.start ? '24 小时' : '次日结束' }}</span>
          </div>
          <div v-for="(contact, j) in shift.contacts" :key="j" class="contact">
            <span>{{ j + 1 }}</span>
            <el-input v-model.trim="contact.name" maxlength="40" placeholder="值班人" aria-label="值班人" />
            <el-input v-model.trim="contact.phone" type="tel" maxlength="16" placeholder="电话号码" aria-label="电话号码" />
            <el-button link :disabled="j === 0" @click="moveUp(shift, j)">上移</el-button>
            <el-button link type="danger" :disabled="shift.contacts.length === 1" @click="shift.contacts.splice(j, 1)">移除</el-button>
          </div>
          <el-button type="primary" link :disabled="shift.contacts.length >= 5" @click="shift.contacts.push(newContact())">
            + 添加下一位值班人
          </el-button>
        </section>
        <el-button class="mt-3" :disabled="draft.shifts.length >= 32" @click="draft.shifts.push(newShift())">+ 添加班次</el-button>
        <p class="note">班次每周重复，起止相同表示连续 24 小时。各班次时间不能重叠。</p>
      </template>
    </el-form>
    <template #footer>
      <el-button v-if="draft" :disabled="saving" @click="reloadTenant">重新加载排班</el-button>
      <el-button :disabled="saving" @click="close()">取消</el-button>
      <el-button type="primary" :disabled="!dirty" :loading="saving" @click="save">保存排班</el-button>
    </template>
  </el-drawer>
</template>

<script setup>
import { computed, ref, shallowRef } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { getOnCall, saveOnCall } from '../api/site-control.js'

const emit = defineEmits(['saved'])
const DAYS = ['周一', '周二', '周三', '周四', '周五', '周六', '周日']
const newContact = () => ({ name: '', phone: '' })
const newShift = () => ({
  days: [1, 2, 3, 4, 5, 6, 7], start: '00:00', end: '00:00', contacts: [newContact()]
})
const visible = ref(false)
const saving = ref(false)
const settings = shallowRef(null)
const policies = computed(() => new Map(settings.value?.policies.map((p) => [p.tenantId, p])))
const draft = ref(null)
const original = ref('')
const dirty = computed(() => Boolean(draft.value) && JSON.stringify(draft.value) !== original.value)

async function open() {
  try {
    const result = await getOnCall()
    if (result.code !== 0) return
    settings.value = result.data
    visible.value = true
    if (result.data.tenants.length === 1) selectTenant(result.data.tenants[0].id)
  } catch {
    // Transport errors are shown by the shared request handler.
  }
}
defineExpose({ open })

function clear() {
  settings.value = null
  draft.value = null
  original.value = ''
}

async function canDiscard() {
  if (saving.value) return false
  if (!dirty.value) return true
  return ElMessageBox.confirm('放弃当前客户未保存的排班修改？', '未保存的排班').then(() => true, () => false)
}

async function close(done) {
  if (!(await canDiscard())) return
  if (done) done()
  else visible.value = false
}

async function selectTenant(tenantId) {
  if (!(await canDiscard())) return
  loadDraft(tenantId)
}

async function reloadTenant() {
  if (!(await canDiscard())) return
  saving.value = true
  try {
    const tenantId = draft.value.tenantId
    const result = await getOnCall()
    if (result.code !== 0) return
    settings.value = result.data
    if (result.data.tenants.some((tenant) => tenant.id === tenantId)) {
      loadDraft(tenantId)
    } else {
      draft.value = null
      ElMessage.warning('该客户已被删除，请重新选择客户')
    }
  } catch {
    // Keep the draft if the request fails.
  } finally {
    saving.value = false
  }
}

function loadDraft(tenantId) {
  const prior = policies.value.get(tenantId)
  draft.value = prior ? structuredClone(prior) : {
    tenantId, version: 0, enabled: false, includeWarnings: false, timeoutSeconds: 90, shifts: [newShift()]
  }
  original.value = JSON.stringify(draft.value)
}

function moveUp(shift, index) {
  const [person] = shift.contacts.splice(index, 1)
  shift.contacts.splice(index - 1, 0, person)
}

async function save() {
  const policy = draft.value
  if (saving.value || !policy) return
  if (policy.enabled && !settings.value.gatewayReady) return ElMessage.warning('请先停用报警电话或配置网关')
  if (policy.enabled && !policy.shifts.length) return ElMessage.warning('请至少添加一个班次')
  if (policy.shifts.some((s) => !s.days.length || s.contacts.some((c) => !c.name || !/^\+?[0-9]{7,15}$/.test(c.phone)))) {
    return ElMessage.warning('请为每班选择星期，填写姓名和 7–15 位电话号码，可带 + 前缀')
  }
  saving.value = true
  try {
    const tenant = settings.value.tenants.find((t) => t.id === policy.tenantId)
    const action = policy.enabled ? '启用新排班，后续报警将自动拨号' : '停用报警电话'
    await ElMessageBox.confirm('「' + tenant.name + '」将' + action + '。保存后旧排班未拨出的电话将取消。', '确认保存排班', { type: 'warning' })
    if ((await saveOnCall(policy)).code !== 0) return
    ElMessage.success('已保存报警电话排班')
    visible.value = false
    emit('saved')
  } catch {
    // Cancellation keeps the draft open.
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.line, .contact {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin-bottom: 12px;
}
.between { justify-content: space-between; }
.shift {
  margin-top: 16px;
  padding: 16px;
  border: 1px solid var(--el-border-color);
  border-radius: 6px;
}
.shift :deep(.el-checkbox) { margin-right: 14px; }
.shift :deep(.el-date-editor) { width: 120px; }
.contact .el-input { flex: 1 1 100px; }
.contact .el-input:nth-child(3) { flex-grow: 2; }
.contact .el-button { margin-left: 0; }
.note {
  color: var(--el-text-color-secondary);
  line-height: 1.6;
  font-size: 13px;
  margin-top: 8px;
}
</style>
