<template>
  <section class="gva-table-box">
    <h1>客户与站点</h1>
    <el-alert title="仅可管理自己建档的客户。派工与开户不会授予远程访问权限。" type="info" :closable="false" />
    <el-button :loading="loading" @click="load">刷新</el-button>
    <el-button v-if="data.actions.tenant" @click="editTenant({})">新增客户</el-button>
    <el-button v-if="data.actions.employee" :disabled="!data.tenants.length" @click="employeeOpen = true">新增客户员工</el-button>
    <el-table :data="data.tenants" empty-text="暂无自己建档的客户">
      <el-table-column prop="name" label="客户" />
      <el-table-column label="操作">
        <template #default="{ row }">
          <el-button v-if="data.actions.tenant" link @click="editTenant(row)">编辑客户</el-button>
          <el-button v-if="data.actions.assignment" link @click="editAssignment(row)">工程师派工</el-button>
        </template>
      </el-table-column>
    </el-table>
    <el-table v-if="data.actions.employee" :data="data.employees" empty-text="暂无已开户的客户员工">
      <el-table-column prop="username" label="员工账号" />
      <el-table-column label="所属客户">
        <template #default="{ row }">{{ data.tenants.find(t => t.id === row.tenantId)?.name }}</template>
      </el-table-column>
    </el-table>
    <el-dialog v-model="tenantOpen" title="客户建档" :close-on-click-modal="!saving" :show-close="!saving">
      <el-input v-model="tenant.name" maxlength="255" placeholder="客户名称" />
      <template #footer><el-button :loading="saving" @click="submitTenant">保存</el-button></template>
    </el-dialog>
    <el-dialog v-model="assignmentOpen" title="工程师派工" :close-on-click-modal="!saving" :show-close="!saving">
      <p>调整派工会结束被撤派工程师的客户访问，且不会自动新增远程授权。</p>
      <el-select v-model="assignment.adminUserIds" multiple filterable class="w-full">
        <el-option v-for="engineer in data.engineers" :key="engineer.adminUserId" :value="engineer.adminUserId" :label="engineer.name + '（' + engineer.username + '）'" />
      </el-select>
      <template #footer><el-button :loading="saving" @click="submitAssignment">保存派工</el-button></template>
    </el-dialog>
    <EmployeeCredentialDialog v-if="employeeOpen" :tenants="data.tenants" :size="appStore.drawerSize" @close="employeeOpen = false" @changed="load" />
  </section>
</template>

<script setup>
import { ref } from 'vue'
import { ElMessageBox } from 'element-plus'
import { useAppStore } from '@/pinia'
import { getSiteControl, saveTenant, saveAssignment } from '../api/site-control.js'
import EmployeeCredentialDialog from './employee-credential-dialog.vue'

const props = defineProps({ initial: { type: Object, required: true } })
const appStore = useAppStore()
const data = ref(props.initial)
const loading = ref(false)
const saving = ref(false)
const tenantOpen = ref(false)
const assignmentOpen = ref(false)
const employeeOpen = ref(false)
const tenant = ref({})
const assignment = ref({})
async function load() {
  loading.value = true
  try {
    const result = await getSiteControl()
    if (result.code === 0) data.value = result.data
    else data.value = { actions: {}, tenants: [], employees: [] }
  } finally { loading.value = false }
}
function editTenant(row) {
  tenant.value = { id: row.id, name: row.name ?? '' }
  tenantOpen.value = true
}
function editAssignment(row) {
  const ids = data.value.assignments.filter(a => a.tenantId === row.id && a.active).map(a => a.adminUserId)
  assignment.value = { tenantId: row.id, expectedSiteVersion: data.value.sites.find(s => s.tenantId === row.id)?.version ?? 0, expectedAdminUserIds: [...ids], adminUserIds: [...ids] }
  assignmentOpen.value = true
}
async function submitTenant() {
  if (saving.value || !tenant.value.name.trim()) return
  saving.value = true
  try {
    const result = await saveTenant(tenant.value)
    if (result.code === 0) { tenantOpen.value = false; await load() }
  } finally { saving.value = false }
}
async function submitAssignment() {
  if (saving.value) return
  saving.value = true
  try {
    try { await ElMessageBox.confirm('确认保存当前客户的工程师名单？撤派立即失效。', '确认派工') } catch { return }
    const result = await saveAssignment(assignment.value)
    if (result.code === 0) { assignmentOpen.value = false; await load() }
  } finally { saving.value = false }
}
</script>
