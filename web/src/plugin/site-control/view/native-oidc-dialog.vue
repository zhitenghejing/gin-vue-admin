<template>
  <el-dialog
    :model-value="true"
    :title="site.name + ' · 夜莺 SSO 配置'"
    width="min(680px, 94vw)"
    :close-on-click-modal="false"
    :close-on-press-escape="!loading"
    :show-close="!loading"
    @close="close"
  >
    <p>将完整 TOML 粘贴到夜莺「系统配置 → 单点登录管理 → OIDC」并保存。请从下方院内地址打开夜莺，确保浏览器能在回调时读取登录状态。</p>
    <el-descriptions :column="1" border class="my-3">
      <el-descriptions-item label="院内地址">{{ site.localOrigin }}</el-descriptions-item>
      <el-descriptions-item label="院内登录回调">{{ site.localOrigin }}/callback</el-descriptions-item>
      <el-descriptions-item label="远程访问回调">{{ site.remoteOrigin }}/site/v17/callback</el-descriptions-item>
    </el-descriptions>
    <el-alert type="info" :closable="false" title="接入码和证书续签不会启用或修改单点登录。院内和远程登录均使用夜莺保存的 OIDC 配置，人员访问权限仍由站点授权决定。" />
    <p v-if="!toml" class="mt-3">院内与远程登录分别使用独立客户端。旧站点请重新生成并完整替换夜莺中的 OIDC 配置。请复制到夜莺并保存后再使用。重复获取沿用同一密钥。</p>
    <template v-else>
      <div class="secret-header">
        <span>包含客户端密钥，请勿公开或转发。</span>
        <el-button link type="primary" @click="revealed = !revealed">{{ revealed ? '隐藏密钥' : '显示密钥' }}</el-button>
      </div>
      <el-input :model-value="preview" type="textarea" readonly :rows="18" class="config" aria-label="夜莺 OIDC TOML" />
      <div v-if="!revealed" class="mt-2">预览已隐藏密钥。「复制完整配置」会包含真实密钥。</div>
    </template>
    <template #footer>
      <el-button :disabled="loading" @click="close">关闭</el-button>
      <el-button v-if="!toml" type="primary" :loading="loading" @click="generate">生成 OIDC 配置</el-button>
      <el-button v-else type="primary" @click="copy">复制完整配置</el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { getNativeOIDC } from '../api/site-control.js'

const props = defineProps({ site: { type: Object, required: true } })
const emit = defineEmits(['close'])
const loading = ref(false)
const revealed = ref(false)
const toml = ref('')
const preview = computed(() => revealed.value ? toml.value : toml.value.replace(/^((?:Remote)?ClientSecret)\s*=.*$/gm, '$1 = "••••••••"'))

async function generate() {
  if (loading.value) return
  loading.value = true
  try {
    const res = await getNativeOIDC(props.site)
    if (res.code === 0) toml.value = res.data.toml
  } finally {
    loading.value = false
  }
}
async function copy() {
  try {
    await navigator.clipboard.writeText(toml.value)
    ElMessage.success('已复制完整 OIDC 配置，包含客户端密钥')
  } catch {
    ElMessage.warning('浏览器无法写入剪贴板，请显示密钥后手动全选复制')
  }
}
function close() {
  toml.value = ''
  revealed.value = false
  emit('close')
}
</script>

<style scoped>
.secret-header { display: flex; justify-content: space-between; margin: 12px 0 6px; }
.config :deep(textarea) { font: 13px/1.5 monospace; }
</style>
