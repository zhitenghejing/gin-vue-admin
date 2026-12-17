<template>
  <div v-loading="loading" class="min-h-24">
    <section v-if="hub?.connection" class="mb-6 max-w-3xl">
      <div class="mb-3 flex flex-wrap items-center gap-3">
        <h3 class="font-semibold">OpenVPN 服务端连接</h3>
        <el-tag v-if="error || hub.connection.unavailable" type="info">状态未知</el-tag>
        <el-tag v-else-if="hub.enabled" type="success">{{ hub.enrollment ? '已连接 · 可签发接入码' : '已连接 · 只读' }}</el-tag>
        <el-tag v-else-if="hub.connection.selectedId" type="warning">连接暂不可用</el-tag>
        <el-tag v-else type="info">未连接</el-tag>
      </div>
      <el-form label-position="top" @submit.prevent="connectServer">
        <el-form-item label="选择服务端">
          <div class="flex w-full flex-wrap items-center gap-2">
            <el-select v-model="profileDraft" class="!w-72" placeholder="选择部署时登记的服务端" :disabled="connecting">
              <el-option v-for="profile in hub.connection.profiles" :key="profile.id"
                :label="`${profile.label}（${profile.remoteHost}:${profile.remotePort}/${profile.protocol.toUpperCase()}）`" :value="profile.id" />
            </el-select>
            <el-button type="primary" native-type="submit" :disabled="!profileDraft || loading" :loading="connecting">
              {{ profileDraft === hub.connection.selectedId ? '重新测试' : '测试并连接' }}
            </el-button>
          </div>
        </el-form-item>
      </el-form>
      <el-alert v-if="connectionError" :title="connectionError" type="error" :closable="false" />
      <el-alert v-else-if="hub.connection.unavailable" title="暂时无法读取服务端。确认 OpenVPN 正在运行后重新测试。"
        type="warning" :closable="false" />
    </section>
    <el-alert v-if="error" :title="error" type="error" :closable="false" class="mb-4" />
    <el-alert v-else-if="hub && !hub.enabled && !hub.connection" title="当前 GVA 未连接 OpenVPN 服务端。请在部署时登记可用连接。" type="info" :closable="false" class="mb-4" />
    <section v-if="hub?.enrollment" class="mb-6">
      <div class="mb-3 flex flex-wrap items-center justify-between gap-2">
        <h3 class="font-semibold">客户 VPN 配置</h3>
        <span class="text-sm">服务端 {{ hub.enrollment.remoteHost }}:{{ hub.enrollment.remotePort }}/{{ hub.enrollment.protocol.toUpperCase() }}</span>
      </div>
      <div class="mb-3 flex flex-wrap items-center gap-2">
        <el-button v-if="hub.enrollment.managedSubnet" type="primary" @click="openSiteForm">新建 VPN 配置</el-button>
        <el-select v-model="siteId" aria-label="筛选 VPN 站点" placeholder="全部 VPN 站点" clearable filterable class="!w-72">
          <el-option v-for="site in vpnSites" :key="site.id" :label="`${site.name}（${site.tunnelAddress}）`" :value="site.id" />
        </el-select>
      </div>
      <el-table :data="visibleSites" row-key="id" empty-text="暂无 VPN 站点">
        <el-table-column label="客户 / VPN 站点" min-width="185" show-overflow-tooltip>
          <template #default="{ row }">
            {{ row.name }}
            <el-tag v-if="!row.tenantId" class="ml-1" size="small" type="info">未关联客户</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="tunnelAddress" label="固定隧道 IP" min-width="135" />
        <el-table-column label="连接状态" width="110">
          <template #default="{ row }">
            <el-tag :type="row.connection && !error && !hub.connection?.unavailable ? 'success' : 'info'">{{ error || hub.connection?.unavailable ? '状态未知' : row.connection ? '已连接' : '未连接' }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="来源地址" min-width="160" show-overflow-tooltip>
          <template #default="{ row }">{{ row.connection?.realAddress || '—' }}</template>
        </el-table-column>
        <el-table-column label="连接时间" min-width="170">
          <template #default="{ row }">{{ row.connection ? formatDate(row.connection.connectedAt) : '—' }}</template>
        </el-table-column>
        <el-table-column prop="notes" label="备注" min-width="140" show-overflow-tooltip />
        <el-table-column label="操作" width="175">
          <template #default="{ row }">
            <el-button type="primary" link :disabled="working" @click="enrollSite(row)">获取接入码</el-button>
            <el-button v-if="row.vpnOnly || hub.enrollment.managedSubnet" type="danger" link :disabled="working || Boolean(error || hub.connection?.unavailable)" :loading="deleting === row.id" @click="deleteSite(row)">{{ row.vpnOnly ? '删除' : '移除 VPN' }}</el-button>
          </template>
        </el-table-column>
      </el-table>
    </section>
    <template v-if="hub?.enabled && !error && !hub.connection?.unavailable">
      <div class="mb-3 flex flex-wrap items-center justify-between gap-3">
        <h3 class="font-semibold">在线客户端 · {{ hub.clients.length }}</h3>
        <div class="flex flex-wrap items-center gap-2">
          <el-input v-model="query" placeholder="搜索证书名或地址" clearable class="!w-52" />
          <el-button :disabled="working" @click="load()">刷新</el-button>
        </div>
      </div>
      <el-table :data="clients" row-key="session" empty-text="没有符合条件的在线客户端">
        <el-table-column v-if="hub.enrollment" label="VPN 站点" min-width="140" show-overflow-tooltip>
          <template #default="{ row }">{{ siteName(row) }}</template>
        </el-table-column>
        <el-table-column prop="name" label="客户端证书名" min-width="185" show-overflow-tooltip />
        <el-table-column prop="virtualAddress" label="隧道地址" min-width="130" />
        <el-table-column prop="realAddress" label="来源地址" min-width="165" show-overflow-tooltip />
        <el-table-column label="连接时间" min-width="170">
          <template #default="{ row }">{{ formatDate(row.connectedAt) }}</template>
        </el-table-column>
        <el-table-column label="接收 / 发送" min-width="145">
          <template #default="{ row }">{{ bytes(row.received) }} / {{ bytes(row.sent) }}</template>
        </el-table-column>
        <el-table-column v-if="!hub.connection" label="操作" width="110">
          <template #default="{ row }">
            <el-button type="danger" link :disabled="working || loading" :loading="disconnecting === row.session" @click="disconnect(row)">临时断开</el-button>
          </template>
        </el-table-column>
      </el-table>

      <el-collapse class="mt-5">
        <el-collapse-item title="服务端配置" name="settings">
          <div class="mb-5 max-w-3xl">
            <el-form label-position="top">
              <div v-if="!hub.connection" class="grid gap-x-4 sm:grid-cols-3">
                <el-form-item label="心跳间隔（秒）">
                  <el-input-number v-model="draft.ping" :min="1" :max="120" :disabled="working" />
                </el-form-item>
                <el-form-item label="断线超时（秒）">
                  <el-input-number v-model="draft.timeout" :min="2" :max="600" :disabled="working" />
                </el-form-item>
                <el-form-item label="日志级别">
                  <el-input-number v-model="draft.verb" :min="0" :max="6" :disabled="working" />
                </el-form-item>
              </div>
              <el-form-item label="当前文件 settings.conf">
                <el-input :model-value="hub.config.file.trimEnd()" type="textarea" :rows="2" readonly />
              </el-form-item>
              <template v-if="!hub.connection">
                <el-button type="primary" :disabled="!changed || !valid || loading" :loading="saving" @click="save">保存并重载</el-button>
                <el-button v-if="changed" :disabled="working || loading" @click="load(true)">放弃修改</el-button>
                <span v-if="!valid" class="ml-3 text-sm text-red-600">断线超时至少为心跳间隔的两倍。</span>
              </template>
            </el-form>
          </div>
        </el-collapse-item>
      </el-collapse>
    </template>
    <el-button v-else-if="error" :disabled="loading" @click="load()">重新连接</el-button>
    <el-dialog v-model="siteFormOpen" title="新建 VPN 配置" width="min(32rem, 92vw)" :close-on-click-modal="!creating">
      <el-alert v-if="siteFormError" class="mb-3" :title="siteFormError" type="error" :closable="false" />
      <el-form label-position="top" @submit.prevent="createSite">
        <el-form-item label="客户" required>
          <el-select v-model="newSite.tenantId" placeholder="选择尚未配置 VPN 的客户" filterable :disabled="creating">
            <el-option v-for="tenant in availableCustomers" :key="tenant.id" :label="tenant.name" :value="tenant.id" />
          </el-select>
        </el-form-item>
        <el-form-item label="固定隧道 IP" required>
          <div class="flex w-full flex-wrap items-center gap-2">
            <el-input :model-value="hub?.enrollment?.managedSubnet" aria-label="固定网段" readonly class="!w-40" />
            <el-input-number v-model="newSite.host" aria-label="主机位" :min="hostRange.min" :max="hostRange.max" :precision="0" :disabled="creating" />
          </div>
          <div v-if="hub?.enrollment?.managedPool" class="mt-1 text-sm">可分配地址段 {{ hub.enrollment.managedPool }}</div>
          <div class="mt-1 text-sm">固定网段 + 主机位偏移 → {{ tunnelAddress || '—' }}</div>
        </el-form-item>
        <el-form-item label="备注">
          <el-input v-model="newSite.notes" type="textarea" maxlength="500" :disabled="creating" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button :disabled="creating" @click="siteFormOpen = false">取消</el-button>
        <el-button type="primary" :loading="creating" :disabled="!newSite.tenantId || !tunnelAddress" @click="createSite">保存并获取接入配置</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import { getVPNHub, selectVPNServer, saveVPNHub, disconnectVPNHub, createVPNHubSite, deleteVPNHubSite } from '../api/site-control.js'

const props = defineProps({ sites: { type: Array, required: true }, tenants: { type: Array, required: true } })
const emit = defineEmits(['enroll', 'changed'])

const hub = ref(null)
const profileDraft = ref('')
const connecting = ref(false)
const connectionError = ref('')
const siteId = ref('')
const siteFormOpen = ref(false)
const siteFormError = ref('')
const creating = ref(false)
const deleting = ref('')
const newSite = reactive({ tenantId: '', host: 2, notes: '' })
let timer
let overviewRequest = 0
let refreshing = false

const tenantNames = computed(() => new Map(props.tenants.map((tenant) => [tenant.id, tenant.name])))
const availableCustomers = computed(() => {
  const configured = new Set(vpnSites.value.map((site) => site.tenantId).filter(Boolean))
  return props.tenants.filter((tenant) => !configured.has(tenant.id))
})
function parseSubnet(subnet = '') {
  const [address, prefix] = subnet.split('/')
  return {
    base: address.split('.').reduce((sum, octet) => sum * 256 + Number(octet), 0),
    size: 2 ** (32 - Number(prefix))
  }
}

const network = computed(() => parseSubnet(hub.value?.enrollment?.managedSubnet))
const hostRange = computed(() => {
  const subnet = network.value
  const pool = hub.value?.enrollment?.managedPool
  if (!pool) return { min: 2, max: subnet.size - 2 }
  const addresses = parseSubnet(pool)
  const offset = addresses.base - subnet.base
  return { min: Math.max(2, offset), max: Math.min(subnet.size - 2, offset + addresses.size - 1) }
})
const tunnelAddress = computed(() => {
  const host = newSite.host
  if (!Number.isInteger(host) || host < hostRange.value.min || !(host <= hostRange.value.max)) return ''
  const ip = network.value.base + host
  return [24, 16, 8, 0].map((shift) => (ip >>> shift) & 255).join('.')
})
const connections = computed(() => new Map((hub.value?.clients ?? []).map((row) => [row.name + '/' + row.virtualAddress, row])))
const vpnSites = computed(() => {
  const enrollment = hub.value?.enrollment
  const addresses = enrollment?.siteAddresses ?? {}
  const business = props.sites.filter((site) => addresses[site.id]).map((site) => ({
    id: site.id,
    name: tenantNames.value.get(site.tenantId) ?? site.name,
    tenantId: site.tenantId,
    tunnelAddress: addresses[site.id]
  }))
  const auto = new Set(props.sites.filter((site) => site.autoConnect).map((site) => site.vpnSiteId))
  const managed = (enrollment?.managedSites ?? []).map((site) => ({
    ...site, name: tenantNames.value.get(site.tenantId) ?? site.name, vpnOnly: !auto.has(site.id), autoConnect: auto.has(site.id)
  }))
  return [...business, ...managed].map((site) => ({
    ...site,
    connection: connections.value.get(site.id + '/' + site.tunnelAddress)
  }))
})
const visibleSites = computed(() => siteId.value ? vpnSites.value.filter((site) => site.id === siteId.value) : vpnSites.value)
const siteNames = computed(() => new Map(vpnSites.value.map((site) => [site.id + '/' + site.tunnelAddress, site.name])))

function siteName(row) {
  return siteNames.value.get(row.name + '/' + row.virtualAddress) ?? '未登记客户端'
}

function enrollSite(site) {
  emit('enroll', { id: site.id, tenantId: site.tenantId, name: site.name, tunnelAddress: site.tunnelAddress, vpnOnly: site.vpnOnly, autoIssue: site.autoIssue })
}

async function deleteSite(site) {
  try {
    const message = site.autoConnect
      ? `移除「${site.name}」的 VPN 会断开连接、清除配对凭据并撤销本站现有授权。原业务组范围须重新确认。站点资料会保留，重新配对后需再次授权。`
      : site.vpnOnly
      ? `删除「${site.name}」将断开 VPN 会话、停用原接入凭据并释放 ${site.tunnelAddress}。`
      : `移除「${site.name}」的 VPN 接入将断开其会话、停用原接入凭据并释放 ${site.tunnelAddress}，业务站点资料会保留。`
    await ElMessageBox.confirm(message,
      site.vpnOnly ? '删除 VPN 站点' : '移除 VPN 接入',
      { type: 'warning', confirmButtonText: site.vpnOnly ? '删除' : '移除 VPN' }
    )
  } catch {
    return
  }
  deleting.value = site.id
  try {
    const res = await deleteVPNHubSite(site.id)
    if (res.code !== 0) return
    if (siteId.value === site.id) siteId.value = ''
    ElMessage.success(site.vpnOnly ? 'VPN 站点已删除' : 'VPN 接入已移除')
    await load()
    emit('changed')
  } catch {
    ElMessage.error('操作未完成，请刷新后确认当前状态')
  } finally {
    deleting.value = ''
  }
}

function openSiteForm() {
  const used = new Set(vpnSites.value.map((site) => site.tunnelAddress))
  Object.assign(newSite, { tenantId: '', host: hostRange.value.min, notes: '' })
  while (used.has(tunnelAddress.value) && newSite.host < hostRange.value.max) newSite.host++
  siteFormError.value = ''
  siteFormOpen.value = true
}

async function createSite() {
  if (creating.value || !newSite.tenantId || !tunnelAddress.value) return
  creating.value = true
  siteFormError.value = ''
  try {
    const res = await createVPNHubSite({ tenantId: newSite.tenantId, tunnelAddress: tunnelAddress.value, notes: newSite.notes })
    if (res.code !== 0) {
      siteFormError.value = res.msg || '登记 VPN 站点失败'
      return
    }
    siteFormOpen.value = false
    await load()
    emit('changed')
    enrollSite({ ...res.data, vpnOnly: true, autoIssue: true })
  } catch {
    siteFormError.value = '登记 VPN 站点失败'
  } finally {
    creating.value = false
  }
}
const draft = reactive({ ping: 10, timeout: 60, verb: 3 })
const query = ref('')
const error = ref('')
const loading = ref(false)
const saving = ref(false)
const disconnecting = ref('')
const working = computed(() => connecting.value || saving.value || Boolean(disconnecting.value) || Boolean(deleting.value))
const changed = computed(() => ['ping', 'timeout', 'verb'].some((key) => draft[key] !== hub.value?.config[key]))
const valid = computed(() => Number.isInteger(draft.ping) && Number.isInteger(draft.timeout) &&
  Number.isInteger(draft.verb) && draft.timeout >= 2 * draft.ping)
const clients = computed(() => {
  const search = query.value.trim().toLowerCase()
  return (hub.value?.clients ?? []).filter((row) =>
    [row.name, row.virtualAddress, row.realAddress].some((value) => value.toLowerCase().includes(search)))
})
const number = new Intl.NumberFormat(undefined, { maximumFractionDigits: 1 })

function bytes(value) {
  if (value < 1024) return `${value} B`
  const units = ['KiB', 'MiB', 'GiB', 'TiB']
  const index = Math.min(units.length - 1, Math.floor(Math.log(value) / Math.log(1024)) - 1)
  return `${number.format(value / 1024 ** (index + 1))} ${units[index]}`
}

function setConfig(config) {
  hub.value.config = config
  Object.assign(draft, { ping: config.ping, timeout: config.timeout, verb: config.verb })
}

async function load(reset = false, silent = false) {
  if (silent && refreshing) return
  const request = ++overviewRequest
  refreshing = true
  loading.value = !silent
  if (!silent) error.value = ''
  try {
    const res = await getVPNHub()
    if (request !== overviewRequest) return
    if (res.code !== 0) {
      error.value = res.msg || '读取 OpenVPN 状态失败'
      return
    }
    error.value = ''
    if (res.data.connection) {
      const selected = res.data.connection.selectedId
      if (reset || selected !== hub.value?.connection?.selectedId) {
        profileDraft.value = res.data.connection.profiles.some((profile) => profile.id === selected) ? selected : ''
      }
      hub.value = res.data
    } else if (!reset && hub.value?.enabled && changed.value && res.data.enabled) {
      hub.value.clients = res.data.clients
      hub.value.enrollment = res.data.enrollment
    } else {
      hub.value = res.data
      if (hub.value.enabled) setConfig(hub.value.config)
    }
  } catch {
    if (request === overviewRequest) error.value = '读取 OpenVPN 状态失败'
  } finally {
    if (request === overviewRequest) {
      loading.value = false
      refreshing = false
    }
  }
}

async function connectServer() {
  if (connecting.value || !profileDraft.value) return
  connecting.value = true
  connectionError.value = ''
  try {
    const res = await selectVPNServer({ profileId: profileDraft.value, previousId: hub.value.connection.selectedId })
    if (res.code === 0) {
      ElMessage.success('OpenVPN 服务端连接验证成功')
    } else {
      connectionError.value = res.msg || '连接 OpenVPN 服务端失败'
    }
  } catch {
    connectionError.value = '连接 OpenVPN 服务端失败'
  } finally {
    await load()
    connecting.value = false
  }
}

async function save() {
  try {
    await ElMessageBox.confirm('重载会断开所有在线客户端，客户端可在服务恢复后重新连接。', '保存并重载 OpenVPN', { type: 'warning' })
  } catch {
    return
  }
  saving.value = true
  try {
    const res = await saveVPNHub({ ...draft, revision: hub.value.config.revision })
    if (res.code === 0) {
      setConfig(res.data)
      hub.value.clients = []
      ElMessage.success('配置已保存，已请求 OpenVPN 重载')
    } else {
      ElMessage.error(res.msg || '保存配置失败')
    }
  } finally {
    saving.value = false
  }
}

async function disconnect(row) {
  try {
    await ElMessageBox.confirm(`断开客户端「${row.name}」的当前会话？客户端仍可重新连接。`, '临时断开客户端', { type: 'warning' })
  } catch {
    return
  }
  disconnecting.value = row.session
  try {
    const res = await disconnectVPNHub(row.session)
    if (res.code === 0) {
      ElMessage.success('已断开当前会话，客户端可自动重连')
    } else {
      ElMessage.error(res.msg || '断开客户端失败')
    }
    await load()
  } finally {
    disconnecting.value = ''
  }
}

defineExpose({ refresh: () => { if (!working.value) return load() } })

onMounted(() => {
  load()
  timer = window.setInterval(() => {
    if (!working.value && !creating.value && !siteFormOpen.value && !document.hidden) load(false, true)
  }, 5000)
})
onUnmounted(() => window.clearInterval(timer))
</script>
