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
    <el-form-item label="回调接口 URL">
      <el-input
        v-model.trim="gateway.callback" aria-label="回调接口 URL" :prefix-icon="Link" maxlength="1024"
        :placeholder="callbackUrl || '请输入 HTTPS 回调地址'" clearable
      />
    </el-form-item>
  </div>
</template>
<script setup>
import { Link } from '@element-plus/icons-vue'
const gateway = defineModel({ type: Object, required: true })
const password = defineModel('password', { type: String, default: '' })
defineProps({ keepSecret: Boolean, callbackUrl: { type: String, required: true } })
</script>
<style scoped>
.gateway { container-type: inline-size; }
.fields { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 0 14px; }
.gateway :deep(.el-form-item) { min-width: 0; margin: 12px 0 0; }
.gateway :deep(.el-form-item__label) { margin-bottom: 5px; font-size: 13px; line-height: 20px; }
@container (max-width: 700px) {
  .fields { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
</style>
