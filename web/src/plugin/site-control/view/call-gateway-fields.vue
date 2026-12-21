<template>
  <div class="gateway">
    <el-form-item label="报警接口 URL">
      <el-input v-model.trim="gateway.endpoint" aria-label="报警接口 URL" :prefix-icon="Link" maxlength="1024" placeholder="话务平台请求地址" />
    </el-form-item>
    <div class="fields">
      <el-form-item label="接口账号"><el-input v-model.trim="gateway.entid" maxlength="128" /></el-form-item>
      <el-form-item label="接口口令">
        <el-input
          v-model="password" :title="keepSecret ? '已配置，输入可替换' : ''" type="password" autocomplete="new-password" maxlength="256"
          :placeholder="keepSecret ? '••••••••' : '请输入接口口令'"
        />
      </el-form-item>
      <el-form-item label="主叫号码"><el-input v-model.trim="gateway.callid" maxlength="128" /></el-form-item>
      <el-form-item label="语音内容"><el-input v-model.trim="gateway.ttscontent" maxlength="256" placeholder="warn" /></el-form-item>
    </div>
    <div class="callback">
      <span>回调接口 URL</span>
      <div class="address">
        <el-icon aria-hidden="true"><Link /></el-icon>
        <span ref="callback" class="url">{{ callbackUrl }}</span>
        <el-button link type="primary" :icon="CopyDocument" :disabled="!callbackUrl" @click="copyAddress">复制</el-button>
      </div>
    </div>
  </div>
</template>
<script setup>
import { computed, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { CopyDocument, Link } from '@element-plus/icons-vue'
const gateway = defineModel({ type: Object, required: true })
const password = defineModel('password', { type: String, default: '' })
const props = defineProps({ keepSecret: Boolean, callbackPath: { type: String, required: true } })
const callbackUrl = computed(() => props.callbackPath ? 'https://' + window.location.host + '/api' + props.callbackPath : '')
const callback = ref()
async function copyAddress() {
  try {
    await navigator.clipboard.writeText(callbackUrl.value)
    ElMessage.success('已复制回调地址')
  } catch {
    window.getSelection()?.selectAllChildren(callback.value)
    ElMessage.info('已选中回调地址，请手动复制')
  }
}
</script>
<style scoped>
.gateway { container-type: inline-size; }
.fields { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 0 14px; }
.gateway :deep(.el-form-item) { min-width: 0; margin: 12px 0 0; }
.gateway :deep(.el-form-item__label) { margin-bottom: 5px; font-size: 13px; line-height: 20px; }
.callback { margin-top: 14px; font-size: 14px; line-height: 22px; color: var(--el-text-color-regular); }
.address { display: flex; align-items: flex-start; gap: 8px; margin-top: 5px; }
.address > .el-icon { flex: none; height: 22px; color: var(--el-text-color-secondary); }
.address .el-button { flex: none; height: 22px; }
.url { min-width: 0; overflow-wrap: anywhere; user-select: all; }
@container (max-width: 700px) {
  .fields { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
</style>
