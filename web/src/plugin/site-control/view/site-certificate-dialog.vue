<template>
  <el-dialog
    :model-value="true" title="签发站点证书" width="min(560px, 94vw)" append-to-body
    :close-on-click-modal="false" :close-on-press-escape="!busy" :show-close="!busy"
    :before-close="close"
  >
    <el-form label-position="top" @submit.prevent>
      <el-form-item label="所属客户" required>
        <el-select v-model="tenantId" filterable :disabled="busy || !!bundle || !!props.tenantId" placeholder="选择要接入致慧的客户">
          <el-option v-for="item in tenants" :key="item.id" :value="item.id" :label="item.name" />
        </el-select>
      </el-form-item>
      <p v-if="site" class="site-meta">{{ site.name }} · {{ site.remoteOrigin }}</p>
      <template v-if="!bundle">
        <p>一次签发两张客户端证书，各自使用独立私钥。签发不会更改当前站点绑定。</p>
        <ul>
          <li>夜莺同步使用 agent.crt 和 agent.key</li>
          <li>远程网关访问中控使用 gateway.crt 和 gateway.key</li>
        </ul>
        <el-alert type="info" :closable="false" show-icon title="请在本窗口下载加密包并保存密码。关闭后无法再次获取私钥和密码。" />
      </template>
      <template v-else>
        <el-alert type="success" :closable="false" show-icon :title="'已签发，尚未绑定。有效至 ' + formatDate(bundle.expiresAt)" />
        <el-form-item v-for="field in fingerprints" :key="field.key" :label="field.label + ' · SHA-256'">
          <div class="digest">
            <code>{{ bundle[field.key] }}</code>
            <el-button link type="primary" @click="copy(bundle[field.key])">复制</el-button>
          </div>
        </el-form-item>
        <el-form-item label="ZIP 解压密码">
          <el-input :model-value="bundle.password" readonly type="password" show-password autocomplete="off">
            <template #append><el-button @click="copy(bundle.password)">复制</el-button></template>
          </el-input>
        </el-form-item>
        <p>请用支持 AES-256 的工具（如 7-Zip）解压。仅将各自的私钥交给对应服务。</p>
        <el-button type="primary" plain @click="download">{{ downloaded ? '重新下载' : '下载加密证书包' }}</el-button>
        <div><el-checkbox v-model="saved" :disabled="!downloaded">我已妥善保存证书包和解压密码</el-checkbox></div>
      </template>
    </el-form>
    <template #footer>
      <el-button :disabled="busy" @click="close">{{ bundle ? '关闭' : '取消' }}</el-button>
      <el-button v-if="!bundle" type="primary" :loading="busy" :disabled="!tenantId" @click="issue">确认签发</el-button>
      <el-button v-else type="primary" :disabled="!saved" @click="apply">填入站点指纹</el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { computed, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import { issueSiteCertificates } from '../api/site-control.js'

const props = defineProps({ tenants: Array, sites: Array, tenantId: String })
const emit = defineEmits(['close', 'apply'])
const tenantId = ref(props.tenantId ?? '')
const site = computed(() => props.sites.find((item) => item.tenantId === tenantId.value))
const busy = ref(false)
const downloaded = ref(false)
const saved = ref(false)
const bundle = ref(null)
const fingerprints = [
  { key: 'agentFingerprint', label: '夜莺同步' },
  { key: 'gatewayFingerprint', label: '远程网关访问中控' }
]

async function issue() {
  if (!tenantId.value || busy.value || bundle.value) return
  busy.value = true
  try {
    const res = await issueSiteCertificates(tenantId.value)
    if (res.code === 0) bundle.value = res.data
  } finally {
    busy.value = false
  }
}

function download() {
  const data = Uint8Array.from(atob(bundle.value.archive), (c) => c.charCodeAt(0))
  const link = document.createElement('a')
  link.href = URL.createObjectURL(new Blob([data], { type: 'application/zip' }))
  link.download = `site-${tenantId.value}-${bundle.value.id.slice(0, 8)}.zip`
  link.click()
  setTimeout(() => URL.revokeObjectURL(link.href), 30000)
  downloaded.value = true
}

async function copy(value) {
  try {
    await navigator.clipboard.writeText(value)
    ElMessage.success('已复制')
  } catch {
    ElMessage.warning('无法访问剪贴板，请手动复制')
  }
}

async function close() {
  if (busy.value) return
  if (bundle.value && !saved.value) {
    try {
      await ElMessageBox.confirm('关闭后无法再次下载这份证书包或查看密码。确定关闭？', '确认关闭', { type: 'warning' })
    } catch { return }
  }
  bundle.value = null
  emit('close')
}

function apply() {
  if (!saved.value) return
  const { tenantId, agentFingerprint, gatewayFingerprint } = bundle.value
  bundle.value = null
  emit('apply', { tenantId, agentFingerprint, gatewayFingerprint })
}
</script>

<style scoped>
.site-meta { overflow-wrap: anywhere; color: var(--el-text-color-secondary); }
.digest { display: flex; align-items: center; width: 100%; gap: 12px; }
.digest code { overflow-wrap: anywhere; line-height: 1.5; user-select: all; }
p, ul { line-height: 1.7; margin: 10px 0; }
ul { padding-left: 20px; }
.el-alert { margin-bottom: 16px; }
</style>
