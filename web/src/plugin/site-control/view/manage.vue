<template>
  <section class="gva-table-box">
    <div class="gva-btn-list">
      <h2>客户与站点</h2>
      <el-button :loading="loading" @click="load(); loadCustomerVPN()">刷新</el-button>
    </div>
    <el-tabs v-model="tab">
      <el-tab-pane label="客户" name="tenants">
        <el-button type="primary" class="mb-3" @click="edit('tenant')">新增客户</el-button>
        <el-table :data="customers" v-loading="loading" row-key="id">
          <el-table-column prop="name" label="客户名称" min-width="160" />
          <el-table-column prop="id" label="客户 UID" min-width="205" show-overflow-tooltip />
          <el-table-column label="VPN 配置" min-width="105">
            <template #default="{ row }">{{ row.vpn ? '已关联' : vpnLoaded ? '未关联' : '—' }}</template>
          </el-table-column>
          <el-table-column label="VPN 状态" min-width="105">
            <template #default="{ row }">
              <el-tag v-if="row.vpn" :type="row.vpn.status === 'online' ? 'success' : 'info'">{{ vpnStatusLabels[row.vpn.status] }}</el-tag>
              <span v-else>—</span>
            </template>
          </el-table-column>
          <el-table-column label="VPN 地址" min-width="130">
            <template #default="{ row }">{{ row.vpn?.address || '—' }}</template>
          </el-table-column>
          <el-table-column label="操作" width="240">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('tenant', row)">编辑</el-button>
              <el-button type="primary" link @click="openRemoteSettings(row)">远程运维设置</el-button>
              <el-button type="danger" link :disabled="!vpnLoaded || Boolean(row.vpn && row.vpn.status !== 'offline')" :loading="deletingCustomer === row.id" @click="removeCustomer(row)">删除</el-button>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="VPN 配置" name="vpn">
        <VPNHub v-if="tab === 'vpn'" :sites="records.sites" :tenants="records.tenants" @enroll="vpnSite = $event" />
      </el-tab-pane>
      <el-tab-pane label="客户人员" name="people">
        <div class="mb-3">
          <el-button type="primary" @click="edit('invite')">邀请客户员工</el-button>
          <el-button @click="edit('person')">登记已有身份</el-button>
          <el-button v-if="localMiniAccount && !localMiniAccount.personId" @click="editLocalAccount">关联 GVA 用户 {{ localMiniAccount.username }}</el-button>
        </div>
        <el-table :data="employees" v-loading="loading" row-key="id" empty-text="暂无客户员工">
          <el-table-column prop="name" label="人员" min-width="140" />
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
            <template #default="{ row }">{{ rosterLabels[isLocalPerson(row.id) ? localMiniAccount.roster : personStatuses[row.id]?.roster] ?? '—' }}</template>
          </el-table-column>
          <el-table-column label="操作" width="180">
            <template #default="{ row }">
              <el-button type="primary" link @click="isLocalPerson(row.id) ? editLocalAccount() : edit('person', row)">编辑</el-button>
              <el-button v-if="row.subject" :loading="checking === row.id" type="primary" link @click="checkPerson(row.id)">核对状态</el-button>
            </template>
          </el-table-column>
        </el-table>
        <h3 class="mt-4">开户邀请</h3>
        <el-table :data="records.invites" row-key="id" empty-text="暂无开户邀请">
          <el-table-column prop="username" label="用户名" />
          <el-table-column prop="email" label="电子邮件" />
          <el-table-column label="客户" min-width="125">
            <template #default="{ row }">{{ nameOf('tenants', row.tenantId) }}</template>
          </el-table-column>
          <el-table-column label="邀请状态">
            <template #default="{ row }">{{ { pending: '待发送', invited: '已发送', 'delivery-failed': '发送失败' }[row.state] ?? row.state }}</template>
          </el-table-column>
          <el-table-column label="操作" width="120">
            <template #default="{ row }"><el-button v-if="row.state !== 'invited'" type="primary" link @click="edit('invite', row)">重试邀请</el-button></template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="工程师派工" name="assignments">
        <el-table :data="customerAssignments" v-loading="loading" row-key="id" empty-text="请先新增客户">
          <el-table-column prop="name" label="客户" min-width="160" />
          <el-table-column label="站点" min-width="160">
            <template #default="{ row }">{{ row.site?.name ?? '尚未登记站点' }}</template>
          </el-table-column>
          <el-table-column label="已派工程师" min-width="260">
            <template #default="{ row }">
              <span v-if="!row.engineers.length">—</span>
              <div v-else class="flex flex-wrap gap-2">
                <el-tag v-for="engineer in row.engineers" :key="engineer.id" :type="engineer.eligible ? 'info' : 'warning'">
                  {{ engineer.label }}
                </el-tag>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="130">
            <template #default="{ row }">
              <el-button type="primary" link @click="edit('assignment', row)">{{ row.engineers.length ? '调整派工' : '分配工程师' }}</el-button>
            </template>
          </el-table-column>
        </el-table>
      </el-tab-pane>
      <el-tab-pane label="站点访问授权" name="grants">
        <div class="mb-3">
          <el-button type="primary" @click="edit('grant')">开通授权</el-button>
          <el-button v-if="localMiniAccount && !localMiniAccount.personId" @click="editLocalAccount">关联 GVA 用户 {{ localMiniAccount.username }}</el-button>
        </div>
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
        <template v-if="kind === 'tenant' || kind === 'site' || kind === 'person'">
          <el-form-item :label="kind === 'tenant' ? '客户名称' : kind === 'site' ? '站点名称' : '姓名'" required>
            <el-input v-model.trim="form.name" maxlength="120" />
          </el-form-item>
        </template>
        <el-form-item v-if="kind === 'site' || kind === 'invite' || kind === 'person' || kind === 'localPerson'" label="所属客户" required>
          <el-select v-model="form.tenantId" filterable :disabled="kind === 'invite' ? Boolean(form.state) : Boolean(form.id)">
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
          <el-form-item label="夜莺旧账号用户名（已核验时填写）"><el-input v-model.trim="form.localUsername" :disabled="Boolean(form.id) && personStatuses[form.id]?.roster !== 'mapping-error'" /></el-form-item>
          <el-form-item label="业务账号"><el-switch v-model="form.active" active-text="启用" /></el-form-item>
        </template>
        <template v-if="kind === 'localPerson'">
          <el-form-item label="GVA 用户名">{{ localMiniAccount?.username }}</el-form-item>
          <el-form-item label="夜莺账号用户名" required>
            <el-input v-model.trim="form.localUsername" maxlength="160" :disabled="Boolean(form.id) && localMiniAccount?.roster !== 'mapping-error'" />
          </el-form-item>
          <el-form-item v-if="form.id" label="业务人员"><el-switch v-model="form.active" active-text="启用" /></el-form-item>
        </template>
        <template v-if="kind === 'invite'">
          <el-form-item label="Keycloak 用户名" required><el-input v-model.trim="form.username" autocomplete="off" /></el-form-item>
          <el-form-item label="电子邮件" required><el-input v-model.trim="form.email" type="email" /></el-form-item>
          <el-form-item label="姓" required><el-input v-model.trim="form.lastName" /> </el-form-item>
          <el-form-item label="名" required><el-input v-model.trim="form.firstName" /> </el-form-item>
          <el-form-item label="夜莺旧账号用户名（已核验时填写）"><el-input v-model.trim="form.localUsername" /></el-form-item>
        </template>
        <template v-if="kind === 'assignment'">
          <el-form-item label="客户">
            {{ nameOf('tenants', form.tenantId) }}
          </el-form-item>
          <el-form-item label="负责工程师">
            <el-select v-model="form.adminUserIds" multiple filterable placeholder="按姓名或 GVA 用户名搜索" no-data-text="暂无符合派工条件的 GVA 账号" class="w-full">
              <el-option v-for="engineer in assignmentOptions" :key="engineer.id" :value="engineer.id" :label="engineer.label" />
            </el-select>
            <div class="mt-2 text-sm">
              可选账号须已启用、绑定统一身份并开通中控准入。派工后可在站点登记并同步后开通访问授权。
            </div>
          </el-form-item>
        </template>
        <template v-if="kind === 'grant'">
          <el-form-item label="站点" required>
            <el-select v-model="form.siteId" filterable :disabled="Boolean(form.id)" @change="form.personId = ''">
              <el-option v-for="site in records.sites" :key="site.id" :value="site.id" :label="site.name" />
            </el-select>
          </el-form-item>
          <el-form-item label="人员" required>
            <el-select v-model="form.personId" filterable :disabled="Boolean(form.id)">
              <el-option v-if="form.id && !grantPersonAvailable" :value="form.personId" :label="nameOf('people', form.personId)" disabled />
              <el-option v-for="person in availablePeople" :key="person.id" :value="person.id" :label="person.name" />
            </el-select>
            <div v-if="form.id && !grantPersonAvailable" class="mt-2 text-sm">当前人员不符合本站点的授权条件。</div>
          </el-form-item>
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
            :title="'站点运维权限 · ' + grantGroups.length + ' 个业务组'"
            :description="'可查看告警和监控对象、修改单台设备备注。拥有相应夜莺本地权限时，可在获准业务组内维护告警规则。获准业务组 ' + (grantGroups.join('、') || '尚未同步')"
            type="info"
            :closable="false"
          />
          <div v-else>获准业务组：{{ grantGroups.join('、') || '尚未同步' }}</div>
        </template>
      </el-form>
      <template #footer>
        <div class="pb-6">
          <el-button @click="visible = false">取消</el-button>
          <el-button type="primary" :loading="saving" :disabled="saveDisabled" @click="submit">{{ kind === 'invite' ? '发送邀请' : '保存' }}</el-button>
        </div>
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
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import { useAppStore } from '@/pinia'
import SiteVPNDialog from './site-vpn-dialog.vue'
import VPNHub from './vpn-hub.vue'
import {
  deleteTenant, getCustomerVPN, getGrantHistory, getLocalMiniAccount, getPersonStatus, getSiteControl, inviteEmployee,
  saveAssignment, saveGrant, saveLocalMiniAccount, savePerson, saveSite, saveTenant, revokeGrant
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
  tenant: '客户', site: '站点', person: '客户员工身份', localPerson: '关联 GVA 用户与夜莺账号', invite: '邀请客户员工',
  assignment: '工程师派工', grant: '站点访问授权'
}
const appStore = useAppStore()
const records = ref({ tenants: [], sites: [], people: [], invites: [], engineers: [], assignments: [], grants: [] })
const tab = ref('tenants')
const localMiniAccount = ref(null)
const vpnByCustomer = ref([])
const vpnLoaded = ref(false)
const deletingCustomer = ref('')
const vpnStatusLabels = { online: '在线', offline: '离线', unknown: '状态未知' }
let customerVPNTimer
let readingCustomerVPN = false
const customers = computed(() => {
  const bindings = new Map()
  for (const vpn of vpnByCustomer.value) {
    const current = bindings.get(vpn.tenantId)
    if (!current || current.status === 'offline') bindings.set(vpn.tenantId, vpn)
  }
  return records.value.tenants.map((customer) => ({ ...customer, vpn: bindings.get(customer.id) }))
})
const vpnSite = ref(null)
const visible = ref(false)
const loading = ref(false)
const saving = ref(false)
const kind = ref('')
const form = ref({})
const originalSubject = ref('')
let overviewRequest = 0
const employees = computed(() => records.value.people.filter((person) => person.kind === 'employee'))
const engineerOptions = computed(() => records.value.engineers.map((engineer) => ({
  id: engineer.adminUserId,
  label: engineer.name && engineer.name !== engineer.username ? `${engineer.name}（${engineer.username}）` : engineer.username,
  eligible: true
})))
const eligibleEngineers = computed(() => new Map(engineerOptions.value.map((engineer) => [engineer.id, engineer])))
const customerAssignments = computed(() => {
  const sites = new Map(records.value.sites.map((site) => [site.tenantId, site]))
  const people = new Map(records.value.people.map((person) => [person.id, person.name]))
  const assignments = new Map()
  for (const assignment of records.value.assignments) {
    if (!assignment.active) continue
    const id = assignment.adminUserId
    const engineer = eligibleEngineers.value.get(id)
    const name = people.get(assignment.personId) || `GVA 用户 #${id}`
    const engineers = assignments.get(assignment.tenantId) ?? []
    engineers.push(engineer ?? { id, label: `${name}（当前不可派工）`, eligible: false })
    assignments.set(assignment.tenantId, engineers)
  }
  return records.value.tenants.map((tenant) => ({
    ...tenant,
    site: sites.get(tenant.id),
    engineers: assignments.get(tenant.id) ?? []
  }))
})
const assignmentOptions = computed(() => {
  const customer = customerAssignments.value.find((row) => row.id === form.value.tenantId)
  const retained = customer?.engineers.filter((engineer) => !engineer.eligible) ?? []
  return [...engineerOptions.value, ...retained]
})
const assignmentChanged = computed(() => {
  if (kind.value !== 'assignment') return false
  const { adminUserIds, expectedAdminUserIds } = form.value
  return adminUserIds.length !== expectedAdminUserIds.length || adminUserIds.some((id) => !expectedAdminUserIds.includes(id))
})
const selectedSite = computed(() => records.value.sites.find((site) => site.id === form.value.siteId))
const grantGroups = computed(() => {
  const site = selectedSite.value
  if (!site?.groupIds) return []
  const approved = site.approvedGroupIds?.length ? site.groupIds.filter((id) => site.approvedGroupIds.includes(id)) : site.groupIds
  return form.value.id && !form.value.updateScope ? approved.filter((id) => form.value.groupIds.includes(id)) : approved
})
const availablePeople = computed(() => records.value.people.filter((person) => {
  const site = selectedSite.value
  if (!person.active || !site || isLocalPerson(person.id) && form.value.channel !== 'mobile') return false
  if (person.kind === 'employee') return form.value.channel !== 'web' && person.tenantId === site.tenantId
  return records.value.assignments.some((assignment) => assignment.active && assignment.tenantId === site.tenantId &&
    assignment.personId === person.id && eligibleEngineers.value.has(assignment.adminUserId))
}))
const grantPersonAvailable = computed(() => availablePeople.value.some((person) => person.id === form.value.personId))
const saveDisabled = computed(() => (kind.value === 'assignment' && !assignmentChanged.value) ||
  (kind.value === 'grant' && Boolean(form.value.id) && !grantPersonAvailable.value))

function nameOf(type, id) {
  return records.value[type].find((item) => item.id === id)?.name ?? (id || '—')
}

function isLocalPerson(id) {
  return Boolean(id && id === localMiniAccount.value?.personId)
}

function activationLabel(row) {
  if (!row.active) return row.subject ? '已停用' : '待绑定'
  if (isLocalPerson(row.id)) return 'GVA 本地用户'
  return activationLabels[personStatuses.value[row.id]?.activation] ?? (row.subject ? '已绑定身份' : '待绑定')
}

async function checkPerson(id) {
  if (checking.value) return
  checking.value = id
  try {
    if (isLocalPerson(id)) {
      await loadLocalMiniAccount(overviewRequest)
      return
    }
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
  const request = ++overviewRequest
  loading.value = true
  try {
    const res = await getSiteControl()
    if (res.code !== 0 || request !== overviewRequest) return
    records.value = Object.fromEntries(Object.keys(records.value).map((key) => [key, res.data[key] ?? []]))
    personStatuses.value = {}
    if (res.data.wechatEnabled) await loadLocalMiniAccount(request)
    else localMiniAccount.value = null
  } finally {
    if (request === overviewRequest) loading.value = false
  }
}

async function loadLocalMiniAccount(request) {
  try {
    const res = await getLocalMiniAccount()
    if (request === overviewRequest && res.code === 0) localMiniAccount.value = res.data ?? null
  } catch {
    if (request === overviewRequest) localMiniAccount.value = null
  }
}

async function loadCustomerVPN() {
  if (readingCustomerVPN) return
  readingCustomerVPN = true
  try {
    const res = await getCustomerVPN()
    vpnLoaded.value = res.code === 0
    if (vpnLoaded.value) vpnByCustomer.value = res.data ?? []
  } catch {
    vpnLoaded.value = false
  } finally {
    readingCustomerVPN = false
  }
}

function openRemoteSettings(customer) {
  const site = records.value.sites.find((item) => item.tenantId === customer.id)
  edit('site', site ?? { tenantId: customer.id, name: customer.name })
}

async function removeCustomer(customer) {
  if (deletingCustomer.value) return
  try {
    await ElMessageBox.confirm(
      `删除「${customer.name}」及其站点、客户人员、派工和访问授权？离线 VPN 配置也会移除。`,
      '删除客户',
      { type: 'warning', confirmButtonText: '删除' }
    )
  } catch {
    return
  }
  deletingCustomer.value = customer.id
  try {
    const res = await deleteTenant(customer.id)
    if (res.code === 0) {
      ElMessage.success('客户已删除')
      await load()
    }
  } finally {
    deletingCustomer.value = ''
    await loadCustomerVPN()
  }
}

function editLocalAccount() {
  const account = localMiniAccount.value
  if (!account) return
  edit('localPerson', { id: account.personId, personId: account.personId, tenantId: account.tenantId,
    localUsername: account.localUsername, active: account.personId ? account.active : true })
}

function edit(type, row = {}) {
  kind.value = type
  originalSubject.value = row.subject ?? ''
  form.value = { active: true, kind: 'employee', channel: 'web', ...row }
  if (type === 'assignment') {
    const expectedAdminUserIds = row.engineers.map((engineer) => engineer.id)
    form.value = { tenantId: row.id, adminUserIds: [...expectedAdminUserIds], expectedAdminUserIds }
  }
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
  person: ['id', 'name', 'kind', 'tenantId', 'issuer', 'subject', 'localUsername', 'active'],
  localPerson: ['personId', 'tenantId', 'localUsername', 'active'],
  invite: ['id', 'tenantId', 'username', 'email', 'firstName', 'lastName', 'localUsername'],
  assignment: ['tenantId', 'adminUserIds', 'expectedAdminUserIds'],
  grant: ['personId', 'siteId', 'channel', 'startsAt', 'endsAt', 'grantId', 'expectedVersion', 'updateScope']
}

async function submit() {
  if (saving.value || saveDisabled.value) return
  const action = kind.value
  const values = { ...form.value }
  const actions = { tenant: saveTenant, site: saveSite, person: savePerson, localPerson: saveLocalMiniAccount,
    invite: inviteEmployee, assignment: saveAssignment, grant: saveGrant }
  if (action === 'grant') {
    if (!values.period?.length || !values.personId || !values.siteId || values.period[0] >= values.period[1]) {
      ElMessage.warning('请选择站点、人员和有效的授权时间')
      return
    }
    const [start, end] = values.period
    Object.assign(values, { startsAt: start.toISOString(), endsAt: end.toISOString() })
    if (values.id) Object.assign(values, { grantId: values.id, expectedVersion: values.version })
    delete values.period
  }
  if (['person', 'invite', 'localPerson'].includes(action) && !values.tenantId) {
    ElMessage.warning('请选择客户员工的所属客户')
    return
  }
  if (action === 'localPerson' && !values.localUsername) {
    ElMessage.warning('请填写夜莺账号用户名')
    return
  }
  saving.value = true
  try {
    if (action === 'assignment' && values.expectedAdminUserIds.some((id) => !values.adminUserIds.includes(id))) {
      try {
        await ElMessageBox.confirm('将结束被移除工程师的派工，并撤销他们在该客户站点已有的访问授权。', '确认调整派工', { type: 'warning' })
      } catch {
        return
      }
    }
    const payload = Object.fromEntries(fields[action].filter((key) => values[key] !== undefined).map((key) => [key, values[key]]))
    const res = await actions[action](payload)
    if (res.code === 0) {
      visible.value = false
      ElMessage.success(action === 'invite' ? '开户请求已提交' : '已保存')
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

onMounted(() => {
  load()
  loadCustomerVPN()
  customerVPNTimer = window.setInterval(() => {
    if (tab.value === 'tenants') loadCustomerVPN()
  }, 5000)
})
watch(tab, (value) => {
  if (value === 'tenants') loadCustomerVPN()
})
onUnmounted(() => window.clearInterval(customerVPNTimer))
</script>
