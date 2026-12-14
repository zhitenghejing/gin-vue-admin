<template>
  <el-drawer
    :model-value="true"
    :title="title"
    :size="size"
    :show-close="!saving"
    :close-on-click-modal="!saving"
    :close-on-press-escape="!saving"
    destroy-on-close
    @close="close"
  >
    <el-form :model="form" :disabled="saving" label-position="top" @submit.prevent="submit">
      <template v-if="employee">
        <el-form-item label="所属客户">{{ customerName }}</el-form-item>
        <el-form-item label="客户员工">{{ employee.name }}{{ employee.username ? `（${employee.username}）` : '' }}</el-form-item>
        <el-alert
          v-if="employee.passwordResetPending"
          class="mb-4"
          type="warning"
          :closable="false"
          title="上次重置尚未完成。请设置临时密码以恢复该员工的登录。"
        />
      </template>
      <template v-else>
        <el-form-item label="所属客户" required>
          <el-select v-model="form.tenantId" filterable :disabled="Boolean(openingRecord)" class="w-full">
            <el-option v-for="tenant in tenants" :key="tenant.id" :value="tenant.id" :label="tenant.name" />
          </el-select>
        </el-form-item>
        <el-form-item label="登录账号" :error="usernameError" required>
          <el-input
            v-model.trim="form.username"
            :disabled="Boolean(openingRecord)"
            maxlength="64"
            placeholder="与夜莺用户名一致，ZT_ 前缀保留给工程师"
            autocomplete="off"
            @input="usernameError = ''"
          />
        </el-form-item>
        <div class="grid grid-cols-2 gap-3">
          <el-form-item label="姓" required>
            <el-input v-model.trim="form.lastName" :disabled="Boolean(openingRecord)" maxlength="120" />
          </el-form-item>
          <el-form-item label="名" required>
            <el-input v-model.trim="form.firstName" :disabled="Boolean(openingRecord)" maxlength="120" />
          </el-form-item>
        </div>
        <el-form-item label="手机号（选填）">
          <el-input v-model.trim="form.phone" :disabled="Boolean(openingRecord)" type="tel" maxlength="40" />
        </el-form-item>
        <el-form-item label="邮箱（选填）">
          <el-input v-model.trim="form.email" :disabled="Boolean(openingRecord)" type="email" maxlength="254" />
        </el-form-item>
      </template>
      <el-form-item v-if="needsPassword" label="临时密码" required>
        <div class="site-control-inline-controls">
          <el-input v-model="password" type="password" show-password autocomplete="new-password" maxlength="256" />
          <el-button @click="generatePassword">生成</el-button>
          <el-button :disabled="!password" @click="copyPassword">复制</el-button>
        </div>
        <p class="site-control-note site-control-note--field">可在提交前复制。成功后请私下交付，员工下次登录时需修改临时密码。</p>
      </el-form-item>
      <p v-else class="site-control-note">继续开户将沿用该账号已设置的临时密码。</p>
    </el-form>
    <template #footer>
      <el-button :disabled="saving" @click="close">取消</el-button>
      <el-button type="primary" :loading="saving" @click="submit">
        {{ employee ? '确认重置' : openingRecord ? '继续开户' : '开户' }}
      </el-button>
    </template>
  </el-drawer>
</template>

<script setup>
import './site-control.scss'
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { openCustomerEmployee, resetCustomerEmployeePassword } from '../api/site-control.js'

const props = defineProps({
  tenants: { type: Array, required: true },
  openings: { type: Array, required: true },
  opening: { type: Object, default: null },
  employee: { type: Object, default: null },
  size: { type: [Number, String], required: true }
})
const emit = defineEmits(['close', 'changed'])

const form = ref({
  id: props.opening?.id ?? (props.employee ? '' : openingID()),
  tenantId: props.opening?.tenantId ?? props.employee?.tenantId ?? '',
  username: props.opening?.username ?? '',
  firstName: props.opening?.firstName ?? '',
  lastName: props.opening?.lastName ?? '',
  phone: props.opening?.phone ?? '',
  email: props.opening?.email ?? ''
})
const latestOpening = ref(props.opening)
const password = ref('')
const usernameError = ref('')
const saving = ref(false)
const openingRecord = computed(() => latestOpening.value ?? props.openings.find((row) => row.id === form.value.id))
const needsPassword = computed(() => Boolean(props.employee) || openingRecord.value?.needsPassword !== false)
const title = computed(() => props.employee ? '重置客户员工密码' : openingRecord.value ? '继续开户' : '新增客户员工')
const customerName = computed(() => props.tenants.find((tenant) => tenant.id === form.value.tenantId)?.name ?? form.value.tenantId)

function hex(bytes) {
  return Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('')
}

function openingID() {
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 15) | 64
  bytes[8] = (bytes[8] & 63) | 128
  return [bytes.slice(0, 4), bytes.slice(4, 6), bytes.slice(6, 8), bytes.slice(8, 10), bytes.slice(10)].map(hex).join('-')
}

function generatePassword() {
  password.value = `N7!a${hex(crypto.getRandomValues(new Uint8Array(16)))}`
}

async function copyPassword() {
  if (!password.value || saving.value) return
  try {
    await navigator.clipboard.writeText(password.value)
    ElMessage.success('已复制临时密码')
  } catch {
    ElMessage.info('无法访问剪贴板，可查看密码后手动复制')
  }
}

function clearPassword() {
  password.value = ''
}

function close() {
  clearPassword()
  emit('close')
}

async function submit() {
  if (saving.value || usernameError.value) return
  const { id, tenantId, username, firstName, lastName } = form.value
  if (!tenantId || (!props.employee && (!username || !firstName || !lastName))) {
    ElMessage.warning('请选择客户并填写登录账号和姓名')
    return
  }
  if (!props.employee && !openingRecord.value) {
    if (/^(root$|admin$|zt_)|\s/i.test(username) || Array.from(username).length > 64) {
      usernameError.value = '账号最多 64 个字符，不能含空白、使用 root、admin 或以 ZT_ 开头'
      return
    }
    const separator = /\p{Script=Han}/u.test(lastName) ? '' : ' '
    if (Array.from(lastName + separator + firstName).length > 64) {
      ElMessage.warning('夜莺显示名最多 64 个字符')
      return
    }
  }
  if (needsPassword.value && (Array.from(password.value).length < 8 || new TextEncoder().encode(password.value).length > 256)) {
    ElMessage.warning('临时密码须至少 8 个字符，且不超过 256 字节')
    return
  }
  saving.value = true
  try {
    const res = props.employee
      ? await resetCustomerEmployeePassword({ personId: props.employee.id, tenantId, password: password.value })
      : await openCustomerEmployee({ ...form.value, password: needsPassword.value ? password.value : '' })
    if (res.code === 0 && (props.employee || res.data?.state === 'ready')) {
      if (props.employee) ElMessage.success('密码已重置，员工下次登录时需修改临时密码')
      else if (res.data.recovered) ElMessage.info('已恢复开户，沿用首次提交的初始密码。如已丢失，请重置密码。')
      else ElMessage.success('开户成功。站点名册同步后，员工可从本站夜莺登录。')
      emit('changed', props.employee?.id ?? id)
      close()
      return
    }
    if (!props.employee && res.data?.usernameConflict === true) {
      // A new username belongs to a new request; the failed request is immutable.
      form.value.id = openingID()
      latestOpening.value = null
      usernameError.value = '该用户名已被使用'
    } else if (!props.employee && res.data?.id === id) {
      latestOpening.value = res.data
    }
    emit('changed', props.employee?.id)
  } catch {
    emit('changed', props.employee?.id)
  } finally {
    saving.value = false
  }
}

watch(() => props.openings, (openings) => {
  const refreshed = openings.find((opening) => opening.id === form.value.id)
  if (refreshed) latestOpening.value = refreshed
})
watch(needsPassword, (required) => { if (!required) clearPassword() })
onBeforeUnmount(clearPassword)
</script>
