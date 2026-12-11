<template>
  <el-dialog :model-value="true" :title="`${site.name} · VPN 接入`" width="min(37rem, 92vw)" @close="$emit('close')">
    <el-alert v-if="error" class="mb-4" :title="error" type="error" :closable="false" />
    <div v-if="checking || status" v-loading="checking" class="site-control-vpn-status">
      <el-descriptions v-if="status" :column="1" border>
        <el-descriptions-item label="接入服务">{{ status.available ? '可用' : '该站点尚未配置 VPN 接入' }}</el-descriptions-item>
        <el-descriptions-item v-if="site.tunnelAddress" label="固定隧道 IP">{{ site.tunnelAddress }}</el-descriptions-item>
        <el-descriptions-item v-if="status.available" label="站点证书">
          {{ status.enrolled ? `有效至 ${formatDate(status.expiresAt)}` : '待配对' }}
        </el-descriptions-item>
        <el-descriptions-item v-if="!site.vpnOnly" label="夜莺远程端口">
          <el-tag :type="status.gatewayHealthy ? 'success' : 'warning'">{{ status.gatewayHealthy ? '探测通过' : '探测未通过' }}</el-tag>
        </el-descriptions-item>
        <el-descriptions-item v-if="!site.vpnOnly" label="站点同步">
          <el-tag :type="status.healthy ? 'success' : 'info'">{{ status.healthy ? '在线' : '待就绪' }}</el-tag>
        </el-descriptions-item>
      </el-descriptions>
    </div>
    <div v-if="activation" class="site-control-vpn-code">
      <label for="site-vpn-code">一次性接入码</label>
      <div class="site-control-inline-controls">
        <el-input id="site-vpn-code" ref="codeInput" :model-value="activation.code" readonly autocomplete="off" />
        <el-button @click="copyCode">复制</el-button>
      </div>
      <p class="site-control-note site-control-note--field">在本站夜莺的「系统配置 → 站点设置 → OpenVPN 客户端」粘贴接入码，再点「保存并连接」。有效至 {{ formatDate(activation.expiresAt) }}。</p>
    </div>
    <template #footer>
      <el-button :loading="checking" :disabled="issuing" @click="loadStatus">刷新接入状态</el-button>
      <el-button v-if="status?.available" type="primary" :loading="issuing" :disabled="checking" @click="issueCode">
        {{ activation ? '重新生成接入码' : '生成接入码' }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import './site-control.scss'
import { onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { formatDate } from '@/utils/format'
import { getSiteVPNStatus, issueSiteVPNCode } from '../api/site-control.js'

const props = defineProps({ site: { type: Object, required: true } })
defineEmits(['close'])

const status = ref(null)
const activation = ref(null)
const codeInput = ref(null)
const checking = ref(false)
const issuing = ref(false)
const error = ref('')

async function loadStatus() {
  if (checking.value || issuing.value) return
  checking.value = true
  error.value = ''
  try {
    const res = await getSiteVPNStatus(props.site.id)
    if (res.code === 0) {
      status.value = res.data
    } else {
      error.value = res.msg || '无法读取接入状态'
    }
  } catch {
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
    if (activation.value || status.value.enrolled) {
      try {
        await ElMessageBox.confirm('新接入码将替换本站尚未使用的接入码。请仅交给本站管理员。', '生成接入码', { type: 'warning' })
      } catch {
        return
      }
    }
    const res = await issueSiteVPNCode(props.site.id)
    if (res.code === 0) {
      activation.value = res.data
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
  try {
    await navigator.clipboard.writeText(activation.value.code)
    ElMessage.success('已复制接入码')
  } catch {
    codeInput.value?.select()
    ElMessage.info('接入码已选中，请使用系统复制快捷键')
  }
}

onMounted(async () => {
  await loadStatus()
  if (props.site.autoIssue && status.value?.available && !status.value.enrolled) await issueCode()
})
</script>
