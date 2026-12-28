<template>
  <div>
    <el-button type="primary" plain :disabled="disabled" :icon="Phone" @click="open">测试拨号</el-button>
    <el-dialog
      v-model="visible" append-to-body title="测试拨号" width="min(680px, 95vw)" top="6vh" destroy-on-close
      :close-on-click-modal="false" @close="reset"
    >
      <div class="dial">
        <el-alert type="warning" :closable="false" show-icon title="测试将拨打电话，可能产生费用">
          {{ tenantName }} · 立即呼叫指定号码，无需启用策略。接听后按 1 确认，服务商最多拨打 5 次，不转下一位。
        </el-alert>
        <el-form label-position="top" @submit.prevent>
          <CallGatewayFields
            v-if="gateway" v-model="gateway" v-model:password="password" :callback-url="settings.callbackUrl" :keep-secret="canReuse"
          />
          <el-form-item label="测试号码">
            <el-input v-model.trim="phone" @input="mode = 'auto'" maxlength="16" placeholder="请输入本次要接听的电话号码" type="tel" />
            <div v-if="contacts.length" class="numbers">
              <el-button v-for="(c, i) in contacts" :key="i" type="primary" link @click="selectContact(c)">
                {{ ['一级', '二级', '三级', '四级'][c.level - 1] }} · {{ c.name }} · {{ c.phone.slice(-4) }}
              </el-button>
            </div>
          </el-form-item>
          <DialOptions ref="options" v-model="mode" :phone="phone" />
          <p v-if="usesHTTP" class="warning">中控到服务商使用 HTTP，会明文传输口令和号码。</p>
        </el-form>
        <div class="row">
          <b>最近 10 次测试</b>
          <el-button type="primary" link :loading="loading" @click="refresh">刷新回执</el-button>
        </div>
        <el-table :data="history" max-height="185" empty-text="暂无测试记录" size="small">
          <el-table-column label="发起时间" min-width="135">
            <template #default="{ row }">{{ formatDate(row.startedAt) }}</template>
          </el-table-column>
          <el-table-column label="请求编号 csid" min-width="190">
            <template #default="{ row }">{{ row.csid || '—' }}</template>
          </el-table-column>
          <el-table-column label="号码" width="106">
            <template #default="{ row }">
              {{ row.prefixed ? '0' : '' }}{{ row.maskedPhone }}
              <div v-if="row.dialMode" class="test-meta">{{ row.dialArea || '—' }} · {{ row.prefixed ? '加 0' : '不加 0' }}</div>
            </template>
          </el-table-column>
          <el-table-column label="回执" min-width="125">
            <template #default="{ row }">
              <el-tag size="small" :type="results[row.result]?.type">{{ row.csid && !row.submit && row.result === 'calling' ? '提交中' : results[row.result]?.text }}</el-tag>
              <div v-if="row.csid" class="test-meta">{{ row.submit === 'unknown' ? '提交结果未知' : row.submit }} {{ row.finishedAt ? formatDate(row.finishedAt) : '' }}</div>
            </template>
          </el-table-column>
        </el-table>
      </div>
      <template #footer>
        <el-button @click="visible = false">关闭</el-button>
        <el-button type="primary" :loading="submitting" :disabled="!ready || running || !options?.plan" @click="submit">
          {{ running ? '等待回执' : '发起测试拨号' }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>
<script setup>
import { computed, onBeforeUnmount, ref } from 'vue'
import DialOptions from './dial-options.vue'
import CallGatewayFields from './call-gateway-fields.vue'
import { Phone } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import { dialOnCallTest, getTestDials } from '../api/site-control.js'

const props = defineProps({
  policy: { type: Object, required: true },
  settings: { type: Object, required: true },
  tenantName: { type: String, required: true },
  disabled: Boolean,
  keepSecret: Boolean
})
const visible = ref(false)
const phone = ref('')
const mode = ref('auto')
const options = ref()
function selectContact(contact) {
  phone.value = contact.phone
  mode.value = contact.dialMode || 'auto'
}
const gateway = ref(null)
const password = ref('')
const submitting = ref(false)
const history = ref([])
const loading = ref(false)
const ready = ref(false)
const results = {
  Yes: { type: 'success', text: '已按 1 确认' }, No: { type: 'danger', text: '未确认' },
  answer_fail: { type: 'success', text: '近期已接听' }, time_out: { type: 'warning', text: '超时未接听' },
  calling: { type: 'primary', text: '等待回调' }, ok: { type: 'success', text: '已按 1 确认' },
  fail: { type: 'danger', text: '未确认' }, unknown: { type: 'warning', text: '结果未知，请核实' }
}
const contacts = computed(() => props.policy.afterHours.contacts.filter((c) => c.phone))
const running = computed(() => history.value.some((r) => r.result === 'calling'))
const canReuse = computed(() => !!gateway.value && props.keepSecret && ['endpoint', 'entid'].every((k) => gateway.value[k] === props.policy.gateway[k]))
const usesHTTP = computed(() => gateway.value?.endpoint.startsWith('http:'))
let timer
let generation = 0
function reset() {
  generation++
  clearTimeout(timer)
  password.value = phone.value = ''
  mode.value = 'auto'
  gateway.value = null
  ready.value = loading.value = false
  history.value = []
}
onBeforeUnmount(reset)
function open() {
  gateway.value = { ...props.policy.gateway }
  password.value = props.policy.gatewayPassword || ''
  visible.value = true
  refresh()
}
async function refresh() {
  if (!visible.value) return
  clearTimeout(timer)
  const token = ++generation
  loading.value = true
  try {
    const result = await getTestDials(props.policy.tenantId)
    if (token !== generation || result.code !== 0) return
    history.value = result.data || []
    ready.value = true
    if (running.value) timer = setTimeout(refresh, 4000)
  } finally {
    if (token === generation) loading.value = false
  }
}
async function submit() {
  if (!/^\+?\d{7,15}$/.test(phone.value)) return ElMessage.warning('请输入有效测试号码')
  if (!gateway.value?.entid || !gateway.value.callid || !gateway.value.endpoint || (!password.value && !canReuse.value)) {
    return ElMessage.warning('请补全接口参数和口令')
  }
  const expectedDestination = options.value?.plan?.destination
  if (!expectedDestination) return ElMessage.warning('请等待拨号预览')
  submitting.value = true
  try {
    const accepted = await ElMessageBox.confirm(
      '「' + props.tenantName + '」将拨打 ' + expectedDestination + '，最多 5 次，可能产生费用。' +
      (usesHTTP.value ? 'HTTP 将明文传输口令和号码。' : ''),
      '确认测试拨号？', { type: 'warning', confirmButtonText: '确认拨号', cancelButtonText: '取消' }
    ).catch(() => false)
    if (!accepted || !visible.value) return
    ready.value = false
    try {
      const result = await dialOnCallTest({
        tenantId: props.policy.tenantId, version: props.policy.version, requestId: crypto.randomUUID(),
        phone: phone.value, dialMode: mode.value, expectedDestination, confirmRealCall: true, gateway: gateway.value, gatewayPassword: password.value
      })
      if (result.code === 0) ElMessage.success('已提交测试拨号，请接听后按 1')
    } catch {
      ElMessage.warning('提交结果不确定，请先核实回执，避免重复拨号')
    } finally {
      await refresh()
    }
  } finally {
    submitting.value = false
  }
}
</script>
<style scoped>
.test-meta { color: var(--el-text-color-secondary); font-size: 11px; }
.dial { max-height: 72vh; overflow-y: auto; padding-right: 6px; }
.dial :deep(.el-form-item) { margin: 10px 0 0; }
.dial :deep(.el-form-item__label) { margin-bottom: 4px; }
.row, .numbers { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; }
.row { justify-content: space-between; margin-top: 14px; }
.numbers { margin-top: 6px; }
p { margin: 10px 0 0; font-size: 13px; }
.warning { color: var(--el-color-danger); }
</style>
