<template>
  <div>
  <el-button :icon="Collection" @click="open">号段管理</el-button>
  <el-dialog v-model="visible" append-to-body title="号段管理" width="min(456px, 94vw)" destroy-on-close>
    <section class="library">
      <div class="version">
        <div>
          <strong>离线号段库 · {{ version }}</strong>
          <p>{{ info?.updatedAt ? '更新于 ' + formatDate(info.updatedAt) : '系统内置' }} · 全部客户共用</p>
        </div>
        <el-button :icon="Refresh" :loading="updating" :disabled="saving" @click="update">检查更新</el-button>
      </div>
      <label for="prefix-query">手机号段</label>
      <div class="line">
        <el-input
          id="prefix-query" v-model.trim="input" placeholder="输入前 7 位或完整手机号" clearable
          maxlength="16" inputmode="tel" :disabled="busy" @input="result = null" @keyup.enter="query"
        />
        <el-button type="primary" :icon="Search" :loading="querying" :disabled="busy || !input" @click="query">查询</el-button>
      </div>
      <div v-if="result" class="result">
        <div class="line">
          <strong>{{ result.prefix }}</strong>
          <span>{{ result.area || '未识别' }}</span>
          <el-tag v-if="result.corrected" size="small" type="info">已纠正</el-tag>
          <el-button v-if="!editing" class="right" type="primary" link :disabled="busy" @click="edit">纠正归属地</el-button>
        </div>
        <template v-if="editing">
          <div class="line">
            <el-segmented v-model="local" :options="['上海', '外地']" :disabled="busy" />
            <el-input v-if="local === '外地'" v-model.trim="area" :disabled="busy" maxlength="24" placeholder="省市名称，如河南信阳" />
          </div>
          <p>影响所有客户使用自动识别的该号段号码。</p>
          <div class="line">
            <el-button v-if="result.corrected" type="danger" link :disabled="busy" @click="save('')">恢复库值</el-button>
            <el-button class="right" :disabled="busy" @click="editing = false">取消</el-button>
            <el-button type="primary" :loading="saving" :disabled="busy || (local === '外地' && !area)" @click="save(local === '上海' ? '上海' : area)">保存纠正</el-button>
          </div>
        </template>
      </div>
    </section>
  </el-dialog>
  </div>
</template>
<script setup>
import { computed, inject, ref } from 'vue'
import { Collection, Refresh, Search } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { formatDate } from '@/utils/format'
import { lookupPhone, correctPhonePrefix, updatePhoneData } from '../api/site-control.js'
import { libraryRevision } from './dial-plan.js'

const revision = inject(libraryRevision)
const visible = ref(false)
const info = ref(null)
const input = ref('')
const result = ref(null)
const editing = ref(false)
const local = ref('上海')
const area = ref('')
const saving = ref(false)
const updating = ref(false)
const querying = ref(false)
const busy = computed(() => saving.value || updating.value || querying.value)
const version = computed(() => info.value?.version?.replace(/^(\d{4})(\d{2})$/, '$1.$2') || '—')
async function open() {
  visible.value = true
  input.value = ''
  result.value = null
  await refresh()
}
async function refresh(prefix = '') {
  const response = await lookupPhone(prefix)
  if (response.code !== 0) return
  info.value = response.data
  if (prefix) result.value = response.data
  editing.value = false
}
async function query() {
  if (busy.value) return
  const match = input.value.match(/^(?:\+?86|0)?(1[3-9]\d{5})(?:\d{4})?$/)
  if (!match) return ElMessage.warning('请输入 7 位号段或 11 位手机号')
  querying.value = true
  try { await refresh(match[1]) } finally { querying.value = false }
}
function edit() {
  local.value = result.value.area === '上海' ? '上海' : '外地'
  area.value = local.value === '上海' ? '' : result.value.area || ''
  editing.value = true
}
async function save(value) {
  if (value && (!/^[\u4e00-\u9fff]{2,24}$/.test(value) || (local.value === '外地' && value.includes('上海')))) {
    return ElMessage.warning('请填写正确的归属地')
  }
  saving.value = true
  try {
    const prefix = result.value.prefix
    const response = await correctPhonePrefix(prefix, value)
    if (response.code !== 0) return
    revision.value++
    ElMessage.success(value ? '号段已纠正' : '已恢复号段库记录')
    await refresh(prefix)
  } finally { saving.value = false }
}
async function update() {
  updating.value = true
  try {
    const response = await updatePhoneData()
    if (response.code !== 0) return
    ElMessage.success(response.data ? '号段库已更新' : '已是当前来源的最新版本')
    if (response.data) {
      revision.value++
      await refresh(result.value?.prefix)
    }
  } finally { updating.value = false }
}
</script>
<style scoped>
.library { display: grid; gap: 12px; }
.version, .line { display: flex; gap: 10px; align-items: center; }
.version { justify-content: space-between; padding: 14px; border-radius: 9px; background: var(--el-fill-color-light); margin-bottom: 4px; flex-wrap: wrap; }
.library p { color: var(--el-text-color-secondary); font-size: 12px; margin: 5px 0 0; }
.library strong { font-weight: 600; font-variant-numeric: tabular-nums; }
.result { display: grid; gap: 12px; border-top: 1px solid var(--el-border-color-lighter); padding-top: 14px; }
.line :deep(.el-button) { margin: 0; }
.line :deep(.right) { margin-left: auto; }
.line :deep(.el-segmented) { flex-shrink: 0; }
</style>
