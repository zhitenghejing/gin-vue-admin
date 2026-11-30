<template>
  <section class="gva-table-box">
    <div class="gva-btn-list">
      <h2>客户与站点</h2>
      <el-button :loading="loading" @click="load">刷新</el-button>
    </div>
    <el-tabs v-model="tab">
      <el-tab-pane label="客户" name="tenants">
        <el-button type="primary" class="mb-3" @click="edit('tenant')">新增客户</el-button>
        <el-table :data="records.tenants" v-loading="loading" row-key="id">
          <el-table-column prop="name" label="客户" />
          <el-table-column prop="id" label="客户 ID" show-overflow-tooltip />
          <el-table-column label="操作" width="105">
            <template #default="{ row }"><el-button type="primary" link @click="edit('tenant', row)">编辑</el-button></template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="站点" name="sites">
        <el-button type="primary" class="mb-3" @click="edit('site')">登记站点</el-button>
        <el-table :data="records.sites" v-loading="loading" row-key="id">
          <el-table-column prop="name" label="站点" min-width="150" />
          <el-table-column label="客户" min-width="140">
            <template #default="{ row }">{{ nameOf('tenants', row.tenantId) }}</template>
          </el-table-column>
          <el-table-column prop="remoteOrigin" label="远程入口" min-width="190" show-overflow-tooltip />
          <el-table-column label="健康" min-width="100">
            <template #default="{ row }"><el-tag :type="row.healthy ? 'success' : 'info'">{{ row.healthy ? '在线' : '待就绪' }}</el-tag></template>
          </el-table-column>
          <el-table-column prop="consent" label="院方线下约定" min-width="170" show-overflow-tooltip />
          <el-table-column label="操作" width="175">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('site', row)">编辑</el-button>
              <el-button type="primary" link @click="vpnSite = row">VPN 接入</el-button>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="客户人员" name="people">
        <div class="mb-3">
          <el-button type="primary" @click="edit('invite')">邀请客户员工</el-button>
          <el-button @click="edit('person')">登记已有身份</el-button>
        </div>
        <el-table :data="records.people" v-loading="loading" row-key="id">
          <el-table-column prop="name" label="人员" min-width="140" />
          <el-table-column label="类型" width="110">
            <template #default="{ row }">{{ row.kind === 'engineer' ? '工程师' : '客户员工' }}</template>
          </el-table-column>
          <el-table-column label="客户" min-width="125">
            <template #default="{ row }">{{ nameOf('tenants', row.tenantId) }}</template>
          </el-table-column>
          <el-table-column label="身份状态" min-width="140">
            <template #default="{ row }">
              <el-tag :type="row.active && row.subject ? 'success' : 'info'">
                {{ activationLabel(row) }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="站点名册" width="125">
            <template #default="{ row }">{{ rosterLabels[personStatuses[row.id]?.roster] ?? '—' }}</template>
          </el-table-column>
          <el-table-column label="操作" width="180">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('person', row)">编辑</el-button>
              <el-button v-if="row.kind === 'employee' && row.subject" :loading="checking === row.id" type="primary" link @click="checkPerson(row.id)">核对状态</el-button>
            </template>
          </el-table-column>
        </el-table>
        <h3 class="mt-4">开户邀请</h3>
        <el-table :data="records.invites" row-key="id" empty-text="暂无开户邀请">
          <el-table-column prop="username" label="用户名" />
          <el-table-column prop="email" label="电子邮件" />
          <el-table-column label="邀请状态">
            <template #default="{ row }">{{ { pending: '待发送', invited: '已发送', 'delivery-failed': '发送失败' }[row.state] ?? row.state }}</template>
          </el-table-column>
          <el-table-column label="操作" width="120">
            <template #default="{ row }"><el-button v-if="row.state !== 'invited'" type="primary" link @click="edit('invite', row)">重试邀请</el-button></template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="工程师派工" name="assignments">
        <el-button type="primary" class="mb-3" @click="edit('assignment')">派工</el-button>
        <el-table :data="records.assignments" v-loading="loading" row-key="id">
          <el-table-column label="工程师">
            <template #default="{ row }">{{ nameOf('people', row.personId) }}</template>
          </el-table-column>
          <el-table-column label="站点">
            <template #default="{ row }">{{ nameOf('sites', row.siteId) }}</template>
          </el-table-column>
          <el-table-column label="状态">
            <template #default="{ row }">{{ row.active ? '生效' : '已结束' }}</template>
          </el-table-column>
          <el-table-column label="操作" width="110">
            <template #default="{ row }"><el-button type="primary" link @click="edit('assignment', row)">编辑</el-button></template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="站点访问授权" name="grants">
        <el-button type="primary" class="mb-3" @click="edit('grant')">开通授权</el-button>
        <el-table :data="records.grants" v-loading="loading" row-key="id">
          <el-table-column label="人员" min-width="140">
            <template #default="{ row }">{{ nameOf('people', row.personId) }}</template>
          </el-table-column>
          <el-table-column label="站点" min-width="130">
            <template #default="{ row }">{{ nameOf('sites', row.siteId) }}</template>
          </el-table-column>
          <el-table-column label="渠道" width="100">
            <template #default="{ row }">{{ channels[row.channel] }}</template>
          </el-table-column>
          <el-table-column label="有效至" min-width="175">
            <template #default="{ row }">{{ row.endsAt ? formatDate(row.endsAt) : '—' }}</template>
          </el-table-column>
          <el-table-column label="状态" min-width="130">
            <template #default="{ row }">
              <el-tag :type="grantStatus(row).tone">{{ grantStatus(row).label }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="190">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('grant', row)">续期</el-button>
              <el-button v-if="row.active" type="danger" link @click="revoke(row)">撤销</el-button>
              <el-button type="primary" link @click="openHistory(row)">历史</el-button>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
    </el-tabs>

    <SiteVPNDialog v-if="vpnSite" :key="vpnSite.id" :site="vpnSite" @close="vpnSite = null" />

    <el-drawer v-model="visible" :title="titles[kind]" :size="appStore.drawerSize" destroy-on-close>
      <el-form :model="form" label-position="top" @submit.prevent="submit">
        <template v-if="kind === 'tenant' || kind === 'site' || kind === 'person' || kind === 'invite'">
          <el-form-item :label="kind === 'tenant' ? '客户名称' : kind === 'site' ? '站点名称' : '姓名'" required>
            <el-input v-model.trim="form.name" maxlength="120" />
          </el-form-item>
        </template>
        <el-form-item v-if="kind === 'person'" label="人员类型" required>
          <el-select v-model="form.kind" :disabled="Boolean(form.id)">
            <el-option value="engineer" label="公司工程师" />
            <el-option value="employee" label="客户员工" />
          </el-select>
        </el-form-item>
        <el-form-item v-if="kind === 'site' || kind === 'invite' || (kind === 'person' && form.kind === 'employee')" label="所属客户" required>
          <el-select v-model="form.tenantId" filterable :disabled="kind !== 'invite' && Boolean(form.id)">
            <el-option v-for="tenant in records.tenants" :key="tenant.id" :value="tenant.id" :label="tenant.name" />
          </el-select>
        </el-form-item>
        <template v-if="kind === 'site'">
          <el-form-item label="固定 HTTPS 远程地址" required><el-input v-model.trim="form.remoteOrigin" placeholder="https://site.example.com" /></el-form-item>
          <el-form-item label="院方线下约定" required><el-input v-model.trim="form.consent" type="textarea" :rows="3" /></el-form-item>
          <el-form-item v-if="form.id" label="院方允许的业务组">
            <el-select v-model="form.approvedGroupIds" multiple filterable placeholder="留空表示允许本站点当前同步的全部业务组">
              <el-option v-for="id in form.groupIds ?? []" :key="id" :value="id" :label="'业务组 #' + id" />
            </el-select>
            <div v-if="!form.groupIds?.length">等待站点同步业务组后可配置细分范围。</div>
          </el-form-item>
          <el-form-item label="站点同步证书 SHA-256 指纹" required><el-input v-model.trim="form.agentFingerprint" maxlength="64" /></el-form-item>
          <el-form-item label="远程入口证书 SHA-256 指纹" required><el-input v-model.trim="form.gatewayFingerprint" maxlength="64" /></el-form-item>
        </template>
        <template v-if="kind === 'person'">
          <el-form-item label="认证发行方 Issuer" required><el-input v-model.trim="form.issuer" :disabled="Boolean(form.subject && originalSubject)" /></el-form-item>
          <el-form-item label="Keycloak 用户 ID" required><el-input v-model.trim="form.subject" :disabled="Boolean(originalSubject)" /></el-form-item>
          <el-form-item v-if="form.kind === 'engineer'" label="已关联的 GVA 用户 ID" required><el-input-number v-model="form.adminUserId" :min="1" /></el-form-item>
          <el-form-item v-else label="夜莺旧账号用户名（已核验时填写）"><el-input v-model.trim="form.localUsername" :disabled="Boolean(form.id) && personStatuses[form.id]?.roster !== 'mapping-error'" /></el-form-item>
          <el-form-item label="业务账号"><el-switch v-model="form.active" active-text="启用" /></el-form-item>
        </template>
        <template v-if="kind === 'invite'">
          <el-form-item label="Keycloak 用户名" required><el-input v-model.trim="form.username" autocomplete="off" /></el-form-item>
          <el-form-item label="电子邮件" required><el-input v-model.trim="form.email" type="email" /></el-form-item>
          <el-form-item label="姓" required><el-input v-model.trim="form.lastName" /> </el-form-item>
          <el-form-item label="名" required><el-input v-model.trim="form.firstName" /> </el-form-item>
          <el-form-item label="夜莺旧账号用户名（已核验时填写）"><el-input v-model.trim="form.localUsername" /></el-form-item>
        </template>
        <template v-if="kind === 'assignment' || kind === 'grant'">
          <el-form-item label="站点" required>
            <el-select v-model="form.siteId" filterable :disabled="kind === 'grant' && Boolean(form.id)" @change="form.personId = ''">
              <el-option v-for="site in records.sites" :key="site.id" :value="site.id" :label="site.name" />
            </el-select>
          </el-form-item>
          <el-form-item :label="kind === 'assignment' ? '工程师' : '人员'" required>
            <el-select v-model="form.personId" filterable :disabled="kind === 'grant' && Boolean(form.id)">
              <el-option v-for="person in availablePeople" :key="person.id" :value="person.id" :label="person.name" />
            </el-select>
          </el-form-item>
        </template>
        <el-form-item v-if="kind === 'assignment'" label="派工状态"><el-switch v-model="form.active" active-text="生效" /></el-form-item>
        <template v-if="kind === 'grant'">
          <el-form-item label="渠道" required>
            <el-select v-model="form.channel" :disabled="Boolean(form.id)" @change="form.personId = ''">
              <el-option v-for="(label, value) in channels" :key="value" :value="value" :label="label" />
            </el-select>
          </el-form-item>
          <el-form-item label="生效与到期" required>
            <el-date-picker v-model="form.period" type="datetimerange" start-placeholder="生效时间" end-placeholder="到期时间" />
          </el-form-item>
          <el-form-item v-if="form.id" label="业务组范围">
            <el-checkbox v-model="form.updateScope">更新为站点当前批准的全部业务组</el-checkbox>
          </el-form-item>
          <el-alert
            v-if="form.channel === 'web'"
            :title="'全站运维预设 · ' + grantGroups.length + ' 个业务组'"
            :description="'查看告警和监控对象，修改单台设备备注。范围：' + (grantGroups.join('、') || '无已批准且已同步的业务组')"
            type="info"
            :closable="false"
          />
          <div v-else>获准业务组：{{ grantGroups.join('、') || '尚未同步' }}</div>
        </template>
      </el-form>
      <template #footer>
        <el-button @click="visible = false">取消</el-button>
        <el-button type="primary" :loading="saving" @click="submit">{{ kind === 'invite' ? '发送邀请' : '保存' }}</el-button>
      </template>
    </el-drawer>
    <el-drawer v-model="historyVisible" title="授权历史" :size="appStore.drawerSize">
      <el-table :data="historyRows" v-loading="historyLoading" row-key="version">
        <el-table-column prop="version" label="版本" width="66" />
        <el-table-column label="时间" min-width="145"><template #default="{ row }">{{ formatDate(row.at) }}</template></el-table-column>
        <el-table-column label="状态" width="80"><template #default="{ row }">{{ row.active ? '已开通' : '已撤销' }}</template></el-table-column>
        <el-table-column prop="actorId" label="操作人 ID" width="100" />
        <el-table-column label="范围" min-width="110"><template #default="{ row }">{{ row.groupIds.join('、') }}</template></el-table-column>
        <el-table-column prop="consent" label="院方约定" min-width="150" show-overflow-tooltip />
        <el-table-column label="有效至" min-width="145"><template #default="{ row }">{{ formatDate(row.endsAt) }}</template></el-table-column>
      </el-table>
      <el-pagination v-model:current-page="historyPage" :page-size="30" :total="historyTotal" layout="prev, pager, next" @current-change="loadHistory" />
    </el-drawer>
  </section>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import { useAppStore } from '@/pinia'
import SiteVPNDialog from './site-vpn-dialog.vue'
import {
  getGrantHistory, getPersonStatus, getSiteControl, inviteEmployee, saveAssignment, saveGrant, savePerson, saveSite, saveTenant, revokeGrant
} from '../api/site-control.js'

defineOptions({ name: 'SiteControlManage' })

const channels = { web: 'Web', mobile: '小程序', notify: '告警通知' }
const rosterLabels = { synced: '已同步', syncing: '待同步', 'no-site': '尚未登记站点', 'mapping-error': '账号关联失败' }
const activationLabels = { active: '已激活', pending: '待激活', disabled: '已禁用' }
const personStatuses = ref({})
const checking = ref('')
const historyVisible = ref(false)
const historyLoading = ref(false)
const historyID = ref('')
const historyRows = ref([])
const historyPage = ref(1)
const historyTotal = ref(0)
const titles = {
  tenant: '客户', site: '站点', person: '人员与身份', invite: '邀请客户员工',
  assignment: '工程师派工', grant: '站点访问授权'
}
const appStore = useAppStore()
const records = ref({ tenants: [], sites: [], people: [], invites: [], assignments: [], grants: [] })
const tab = ref('tenants')
const vpnSite = ref(null)
const visible = ref(false)
const loading = ref(false)
const saving = ref(false)
const kind = ref('')
const form = ref({})
const originalSubject = ref('')
const selectedSite = computed(() => records.value.sites.find((site) => site.id === form.value.siteId))
const grantGroups = computed(() => {
  const site = selectedSite.value
  if (!site?.groupIds) return []
  const approved = site.approvedGroupIds?.length ? site.groupIds.filter((id) => site.approvedGroupIds.includes(id)) : site.groupIds
  return form.value.id && !form.value.updateScope ? approved.filter((id) => form.value.groupIds.includes(id)) : approved
})
const availablePeople = computed(() => records.value.people.filter((person) => {
  if (!person.active) return false
  if (kind.value === 'assignment') return person.kind === 'engineer'
  if (!selectedSite.value) return false
  if (person.kind === 'employee') return form.value.channel !== 'web' && person.tenantId === selectedSite.value.tenantId
  return records.value.assignments.some((assignment) => assignment.active && assignment.siteId === selectedSite.value.id && assignment.personId === person.id)
}))

function nameOf(type, id) {
  return records.value[type].find((item) => item.id === id)?.name ?? (id || '—')
}

function activationLabel(row) {
  if (!row.active) return row.subject ? '已停用' : '待绑定'
  return activationLabels[personStatuses.value[row.id]?.activation] ?? (row.subject ? '已绑定身份' : '待绑定')
}

async function checkPerson(id) {
  if (checking.value) return
  checking.value = id
  try {
    const res = await getPersonStatus(id)
    if (res.code === 0) personStatuses.value[id] = res.data
  } finally {
    checking.value = ''
  }
}

function openHistory(row) {
  historyID.value = row.id
  historyPage.value = 1
  historyRows.value = []
  historyTotal.value = 0
  historyVisible.value = true
  loadHistory()
}

async function loadHistory() {
  const id = historyID.value
  const page = historyPage.value
  historyLoading.value = true
  try {
    const res = await getGrantHistory({ id, page })
    if (res.code === 0 && id === historyID.value && page === historyPage.value) {
      historyRows.value = res.data.list ?? []
      historyTotal.value = res.data.total
    }
  } finally {
    if (id === historyID.value && page === historyPage.value) historyLoading.value = false
  }
}

function grantStatus(row) {
  if (!row.active) return { tone: 'info', label: '已撤销' }
  if (new Date(row.endsAt) <= new Date()) return { tone: 'info', label: '已过期' }
  if (new Date(row.startsAt) > new Date()) return { tone: 'warning', label: '未生效' }
  if (row.synced === false) return { tone: 'warning', label: '待同步' }
  return { tone: 'success', label: '有效' }
}

async function load() {
  loading.value = true
  try {
    const res = await getSiteControl()
    if (res.code !== 0) return
    records.value = Object.fromEntries(Object.keys(records.value).map((key) => [key, res.data[key] ?? []]))
    personStatuses.value = {}
  } finally {
    loading.value = false
  }
}

function edit(type, row = {}) {
  kind.value = type
  originalSubject.value = row.subject ?? ''
  form.value = { active: true, kind: 'engineer', channel: 'web', ...row }
  if (type === 'site') form.value.approvedGroupIds = row.approvedGroupIds ?? []
  if (type === 'grant' && row.startsAt && row.endsAt) form.value.period = [new Date(row.startsAt), new Date(row.endsAt)]
  if (type === 'invite' && !row.id) {
    const bytes = crypto.getRandomValues(new Uint8Array(16))
    bytes[6] = (bytes[6] & 15) | 64
    bytes[8] = (bytes[8] & 63) | 128
    const hex = Array.from(bytes, (value) => value.toString(16).padStart(2, '0')).join('')
    form.value.id = [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join('-')
  }
  visible.value = true
}

const fields = {
  tenant: ['id', 'name'],
  site: ['id', 'tenantId', 'name', 'remoteOrigin', 'consent', 'agentFingerprint', 'gatewayFingerprint', 'approvedGroupIds', 'mobileEnabled', 'notifyEnabled'],
  person: ['id', 'name', 'kind', 'tenantId', 'issuer', 'subject', 'localUsername', 'adminUserId', 'active'],
  invite: ['id', 'tenantId', 'username', 'email', 'firstName', 'lastName', 'localUsername'],
  assignment: ['personId', 'siteId', 'active'],
  grant: ['personId', 'siteId', 'channel', 'startsAt', 'endsAt', 'grantId', 'expectedVersion', 'updateScope']
}

async function submit() {
  if (saving.value) return
  const values = { ...form.value }
  const actions = { tenant: saveTenant, site: saveSite, person: savePerson, invite: inviteEmployee, assignment: saveAssignment, grant: saveGrant }
  if (kind.value === 'grant') {
    if (!values.period?.length || !values.personId || !values.siteId || values.period[0] >= values.period[1]) {
      ElMessage.warning('请选择站点、人员和有效的授权时间')
      return
    }
    const [start, end] = values.period
    Object.assign(values, { startsAt: start.toISOString(), endsAt: end.toISOString() })
    if (values.id) Object.assign(values, { grantId: values.id, expectedVersion: values.version })
    delete values.period
  }
  if (kind.value === 'assignment' && (!values.siteId || !values.personId)) {
    ElMessage.warning('请选择站点和工程师')
    return
  }
  saving.value = true
  try {
    const payload = Object.fromEntries(fields[kind.value].filter((key) => values[key] !== undefined).map((key) => [key, values[key]]))
    const res = await actions[kind.value](payload)
    if (res.code === 0) {
      visible.value = false
      ElMessage.success(kind.value === 'invite' ? '开户请求已提交' : '已保存')
      await load()
    }
  } finally {
    saving.value = false
  }
}

async function revoke(row) {
  try {
    await ElMessageBox.confirm(`撤销“${nameOf('people', row.personId)}”在“${nameOf('sites', row.siteId)}”的${channels[row.channel]}授权？`, '撤销授权', { type: 'warning' })
  } catch {
    return
  }
  const res = await revokeGrant(row.id)
  if (res.code === 0) {
    ElMessage.success('已撤销')
    await load()
  }
}

onMounted(load)
</script>
