<template>
  <el-dialog :model-value="true" :title="`${site.name} · ${site.autoConnect ? '夜莺自动接入' : 'VPN 接入'}`" width="min(37rem, 92vw)" @close="$emit('close')">
    <el-alert v-if="error" class="mb-4" :title="error" type="error" :closable="false" />
    <el-alert v-if="notice" class="mb-4" :title="notice" type="info" :closable="false" show-icon />
    <div v-if="activation" class="site-control-vpn-code mb-4">
      <label for="site-vpn-code">一次性接入码</label>
      <div class="site-control-inline-controls">
        <el-input id="site-vpn-code" ref="codeInput" :model-value="activation.code" readonly autocomplete="off" />
        <el-button @click="copyCode">复制</el-button>
      </div>
      <p class="site-control-note site-control-note--field">
        <template v-if="site.autoConnect">仅交给本站管理员。在夜莺「系统配置 → 站点设置 → OpenVPN 客户端」粘贴完整接入码，点击「保存并连接」。接入码只配置连接和同步。需要单点登录时，另行复制本站「SSO 配置」到夜莺。</template>
        <template v-else>此码仅连接 VPN。请在夜莺的高级设置中填写中控地址并粘贴接入码。需要站点同步时，请从「客户站点」获取站点接入码。</template>
        仅限使用一次，有效至 {{ formatDate(activation.expiresAt) }}。
      </p>
    </div>
    <div v-if="checking || status" v-loading="checking && !status" class="site-control-vpn-status">
      <el-alert v-if="site.autoConnect && status?.enrolled && !status.accessExpiresAt" class="mb-4" type="info" :closable="false" show-icon
        title="已有 VPN 证书，尚未完成站点配对" description="保留原连接，在同一台夜莺使用本站接入码即可领取业务证书。无需删除 VPN。" />
      <el-alert v-if="!activation && status?.codeExpiresAt" class="mb-4" type="info" :closable="false" show-icon
        :title="'已有未使用的接入码，有效至 ' + formatDate(status.codeExpiresAt)" description="接入码只在生成时显示一次。重新生成后旧码立即失效。" />
      <el-descriptions v-if="status" :column="1" border>
        <el-descriptions-item label="接入服务">{{ status.available ? '可用' : site.autoConnect && !status.enrollmentOrigin ? '请检查中控的 HTTPS 登录回调地址和自动接入配置' : '该站点尚未配置 VPN 接入' }}</el-descriptions-item>
        <el-descriptions-item v-if="site.autoConnect && status.enrollmentOrigin" label="中控地址">{{ status.enrollmentOrigin }}</el-descriptions-item>
        <el-descriptions-item v-if="site.localOrigin" label="院内夜莺">{{ site.localOrigin }}</el-descriptions-item>
        <el-descriptions-item v-if="site.remoteOrigin" label="远程入口">{{ site.remoteOrigin }}</el-descriptions-item>
        <el-descriptions-item v-if="status.endpoint" label="VPN 服务端">
          {{ status.endpoint }}
          <div v-if="status.privateEndpoint" class="site-control-endpoint-warning">当前下发内网地址。院端需有可达路由，只有互联网出口时请先配置可达的 VPN 服务端地址。</div>
        </el-descriptions-item>
        <el-descriptions-item v-if="site.tunnelAddress" label="固定隧道 IP">{{ site.tunnelAddress }}</el-descriptions-item>
        <el-descriptions-item v-if="status.available" label="VPN 证书">
          {{ status.enrolled ? `有效至 ${formatDate(status.expiresAt)}` : '待配对' }}
        </el-descriptions-item>
        <el-descriptions-item v-if="site.autoConnect" label="站点凭据">
          {{ status.accessExpiresAt ? `有效至 ${formatDate(status.accessExpiresAt)}` : '待配对' }}
        </el-descriptions-item>
        <el-descriptions-item v-if="!site.vpnOnly" label="远程网关">
          <el-tag :type="status.gatewayHealthy ? 'success' : 'warning'">{{ status.gatewayHealthy ? '探测通过' : '探测未通过' }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item v-if="!site.vpnOnly" label="同步心跳">
          <el-tag :type="status.healthy ? 'success' : 'info'">{{ status.healthy ? '在线' : '待就绪' }}</el-tag>
        </el-descriptions-item>
      </el-descriptions>
      <el-collapse v-if="site.autoConnect && status">
        <el-collapse-item title="自动下发的连接参数" name="routing">
          <el-descriptions :column="1" border>
            <el-descriptions-item label="身份来源">{{ status.issuer }}</el-descriptions-item>
            <el-descriptions-item label="站点同步">{{ status.controlTarget || '使用中控同步地址' }}</el-descriptions-item>
            <el-descriptions-item label="身份服务转发">{{ status.issuerTarget || '未配置转发' }}</el-descriptions-item>
          </el-descriptions>
        </el-collapse-item>
        <el-collapse-item v-if="status?.ingressCaFingerprint" title="院内无外网时如何配置登录" name="lan">
          <p>在院内 DNS 中，将下面两个域名指向本站连接服务的内网地址。仅在院内启用此解析，并开启夜莺的院内 HTTPS 入口。</p>
          <div>夜莺站点 <code>{{ host(site.remoteOrigin) }}</code></div>
          <div>统一登录 <code>{{ host(status.issuer) }}</code></div>
          <p>从夜莺下载本站公开根证书。请院方 IT 核对以下 SHA-256 指纹，再将证书导入需要访问本站的受管电脑。</p>
          <code class="site-control-fingerprint">{{ status.ingressCaFingerprint }}</code>
          <p>根证书有效至 {{ formatDate(status.ingressCaExpiresAt) }}。换机或换根后请重新核对。</p>
        </el-collapse-item>
      </el-collapse>
    </div>
    <template #footer>
      <el-button :loading="checking" :disabled="issuing" @click="loadStatus">刷新接入状态</el-button>
      <el-button v-if="status?.available" type="primary" :loading="issuing" :disabled="checking" @click="issueCode">
        {{ activation || status.codeExpiresAt ? '重新生成接入码' : status.accessExpiresAt ? '重新配对' : '生成接入码' }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import './site-control.scss'
import { onMounted, onUnmounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import { codeNotice, shouldIssueOnOpen } from './site-onboarding.js'
import { getSiteVPNStatus, issueSiteVPNCode } from '../api/site-control.js'

const props = defineProps({ site: { type: Object, required: true } })
defineEmits(['close'])

const status = ref(null)
const activation = ref(null)
const codeInput = ref(null)
const checking = ref(false)
const issuing = ref(false)
const error = ref('')
const notice = ref('')
let refreshTimer
let closed = false

function host(origin) {
  try { return new URL(origin).hostname } catch { return '—' }
}

function clearInactiveCode(currentStatus) {
  const message = codeNotice(activation.value, currentStatus)
  if (message) {
    notice.value = message
    activation.value = null
  }
  return Boolean(message)
}

async function loadStatus() {
  if (checking.value || issuing.value) return
  checking.value = true
  try {
    const res = await getSiteVPNStatus(props.site.id)
    if (res.code === 0) {
      if (!status.value) error.value = ''
      status.value = res.data
      clearInactiveCode(res.data)
    } else {
      status.value = null
      error.value = res.msg || '无法读取接入状态'
    }
  } catch {
    status.value = null
    error.value = '无法读取接入状态'
  } finally {
    checking.value = false
  }
}

async function issueCode() {
  if (!status.value?.available || issuing.value || checking.value) return
  issuing.value = true
  error.value = ''
  try {
    if (activation.value || status.value.codeExpiresAt || status.value.accessExpiresAt || (!props.site.autoConnect && status.value.enrolled)) {
      try {
        const message = props.site.autoConnect && status.value.accessExpiresAt
          ? '新码会替换未使用的接入码。若在不同设备上完成配对，旧设备将失效，本站现有授权将撤销，业务组范围须重新确认。正常续签由连接服务自动完成。'
          : '新接入码将替换本站尚未使用的接入码。请仅交给本站管理员。'
        await ElMessageBox.confirm(message, '生成接入码', { type: 'warning' })
      } catch {
        return
      }
    }
    const res = await issueSiteVPNCode(props.site.id)
    if (res.code === 0) {
      notice.value = ''
      activation.value = { ...res.data, previous: status.value.accessExpiresAt }
    } else {
      error.value = res.msg || '无法生成接入码'
    }
  } catch {
    error.value = '无法生成接入码'
  } finally {
    issuing.value = false
  }
}

async function copyCode() {
  if (!activation.value || clearInactiveCode()) return
  try {
    await navigator.clipboard.writeText(activation.value.code)
    ElMessage.success('已复制接入码')
  } catch {
    codeInput.value?.select()
    ElMessage.info('接入码已选中，请使用系统复制快捷键')
  }
}

onUnmounted(() => {
  closed = true
  clearInterval(refreshTimer)
  activation.value = null
})

onMounted(async () => {
  refreshTimer = window.setInterval(() => {
    clearInactiveCode()
    if (props.site.autoConnect && !document.hidden) loadStatus()
  }, 5000)
  await loadStatus()
  if (!closed && shouldIssueOnOpen(props.site, status.value)) await issueCode()
})
</script>
