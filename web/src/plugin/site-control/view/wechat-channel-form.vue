<template>
  <div class="channel-form">
    <div v-if="official && settings.apps.length" class="app-picker">
      <el-select :disabled="saving" :model-value="draft.originalAppId" placeholder="新增公众号" aria-label="选择公众号" @change="selectApp">
        <el-option v-for="app in settings.apps" :key="app.appId" :value="app.appId" :label="app.label + ' · ' + app.appId" />
      </el-select>
      <el-button :disabled="saving || settings.apps.length >= 32" @click="selectApp('')">新增公众号</el-button>
    </div>
    <div class="channel-heading">
      <strong>{{ official ? '公众号告警通知' : '小程序登录与绑定' }}</strong>
      <el-tag :type="!saved ? 'info' : saved.enabled ? 'success' : 'warning'" effect="light">
        {{ !saved ? '未配置' : saved.enabled ? '已启用' : '已停用' }}
      </el-tag>
    </div>
    <el-form label-position="top" :disabled="saving" @submit.prevent="save">
      <el-form-item v-if="official" label="公众号名称" required>
        <el-input v-model="draft.label" maxlength="40" placeholder="用于识别投递告警的公众号" />
      </el-form-item>
      <el-form-item label="AppID" required>
        <el-input v-model="draft.appId" autocomplete="off" maxlength="18" placeholder="wx 开头的 18 位应用 ID" />
      </el-form-item>
      <el-form-item label="AppSecret" :required="!retain">
        <el-input v-model="draft.secret" autocomplete="new-password" type="password" :placeholder="retain ? '已设置，留空保留原密钥' : '填写当前 AppID 对应的密钥'" />
        <div class="hint">保存后不再显示密钥。更换 AppID 时需重新填写。</div>
      </el-form-item>
      <template v-if="official">
        <el-form-item label="关联小程序 AppID" required>
          <el-input v-model="draft.miniAppId" maxlength="18" placeholder="告警通知点击后跳转的小程序" />
        </el-form-item>
        <div class="templates">
          <div class="channel-heading">
            <strong>告警模板</strong>
            <el-button link type="primary" :disabled="draft.templates.length >= 32" @click="draft.templates.push(newTemplate())">添加模板</el-button>
          </div>
          <div v-for="(item, index) in draft.templates" :key="index" class="template-row">
            <el-input v-model="item.id" placeholder="模板 ID" aria-label="模板 ID" maxlength="100" />
            <el-input v-model="item.summaryField" placeholder="摘要字段" aria-label="摘要字段" maxlength="10" />
            <el-checkbox v-model="item.includeRuleName">包含规则名</el-checkbox>
            <el-button link type="danger" :disabled="draft.templates.length === 1" @click="draft.templates.splice(index, 1)">移除</el-button>
          </div>
          <p class="hint">摘要字段需与微信模板一致，例如 thing1、keyword1 或 first。</p>
        </div>
      </template>
      <div class="channel-heading">
        <el-switch v-model="draft.enabled" :aria-label="'启用' + name" />
        <span>启用{{ name }}渠道</span>
      </div>
      <p class="hint">渠道启用后，在「客户与站点 → 客户 → 微信配置」为各站点单独开通。</p>
      <div class="buttons">
        <el-button type="primary" native-type="submit" :loading="saving">保存配置</el-button>
        <el-button @click="reset">重置</el-button>
      </div>
    </el-form>
  </div>
</template>

<script setup>
import { computed, onDeactivated, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { saveWechatSettings } from '../api/site-control.js'
import { channelDraft, channelPayload, newTemplate } from './wechat-settings.js'

const props = defineProps({
  channel: { type: String, required: true },
  settings: { type: Object, required: true },
  miniAppId: { type: String, default: '' }
})
const emit = defineEmits(['saved', 'saving'])
const official = computed(() => props.channel === 'official')
const name = computed(() => official.value ? '公众号' : '小程序')
const draft = ref(channelDraft())
const saving = ref(false)
const saved = computed(() => props.settings.apps.find(item => item.appId === draft.value.originalAppId))
const retain = computed(() => draft.value.hasSecret && draft.value.appId.trim() === draft.value.originalAppId)
function selectApp(id) {
  draft.value = channelDraft(props.settings.apps.find(item => item.appId === id), props.miniAppId)
}
function reset() {
  selectApp(saved.value?.appId ?? props.settings.apps[0]?.appId ?? '')
}
watch(() => props.settings, reset, { immediate: true })
watch(() => props.miniAppId, (id, old) => {
  if (official.value && !saved.value && draft.value.miniAppId === old) draft.value.miniAppId = id
})
onDeactivated(() => { draft.value.secret = '' })

async function save() {
  if (saving.value) return
  let payload
  try {
    payload = channelPayload(draft.value, props.settings.version, official.value)
  } catch (error) {
    ElMessage.warning(error.message)
    return
  }
  const changed = saved.value && payload.appId !== saved.value.appId
  if (changed || (saved.value?.enabled && !payload.enabled)) {
    const detail = changed
      ? '更换 AppID 后，原应用的微信绑定不会迁移。用户需要在新应用中重新绑定。'
      : '停用后，所有站点将暂停使用该渠道。已有绑定和站点授权将保留。'
    try { await ElMessageBox.confirm(detail, '确认更新' + name.value, { type: 'warning' }) } catch { return }
  }
  saving.value = true
  emit('saving', true)
  try {
    const res = await saveWechatSettings(props.channel, payload)
    if (res.code !== 0) return
    draft.value = channelDraft(res.data.apps.find(item => item.appId === payload.appId))
    emit('saved', res.data)
    ElMessage.success(name.value + '配置已保存')
  } finally {
    draft.value.secret = ''
    saving.value = false
    emit('saving', false)
  }
}
</script>

<style scoped>
.channel-form { max-width: 680px; padding: 22px 24px 28px; }
.channel-heading, .app-picker, .buttons { display: flex; align-items: center; gap: 12px; }
.channel-heading strong { font-size: 15px; }
.app-picker, .buttons, .channel-heading + .el-form { margin-block: 18px 0; }
.app-picker { margin-block: 0 20px; }
.hint { color: var(--el-text-color-secondary); font-size: 13px; margin: 5px 0 0; line-height: 1.6; }
.templates { padding: 14px; border: 1px solid var(--el-border-color-lighter); border-radius: 6px; margin-bottom: 16px; }
.templates .channel-heading { justify-content: space-between; }
.template-row { display: grid; grid-template-columns: minmax(140px,1fr) 110px auto auto; align-items: center; gap: 10px; margin: 10px 0; }
@media (max-width: 650px) {
  .channel-form { padding: 16px; }
  .template-row { grid-template-columns: minmax(0,1fr) 96px; }
}
</style>
