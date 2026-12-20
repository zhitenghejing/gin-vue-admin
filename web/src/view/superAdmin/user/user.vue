<template>
  <div>
    <warning-bar title="注：右上角头像下拉可切换角色" />
    <div class="gva-search-box">
      <el-form ref="searchForm" :inline="true" :model="searchInfo">
        <el-form-item label="用户名">
          <el-input v-model="searchInfo.username" placeholder="用户名" />
        </el-form-item>
        <el-form-item label="昵称">
          <el-input v-model="searchInfo.nickname" placeholder="昵称" />
        </el-form-item>
        <el-form-item label="手机号">
          <el-input v-model="searchInfo.phone" placeholder="手机号" />
        </el-form-item>
        <el-form-item label="邮箱">
          <el-input v-model="searchInfo.email" placeholder="邮箱" />
        </el-form-item>
        <el-form-item>
          <el-button type="primary" icon="search" @click="onSubmit">
            查询
          </el-button>
          <el-button icon="refresh" @click="onReset"> 重置 </el-button>
        </el-form-item>
      </el-form>
    </div>
    <div class="gva-table-box">
      <el-alert
        v-if="noAssignableRoles"
        title="当前没有可分配的下级角色。如需开户或分配角色，请联系管理员。"
        type="info"
        :closable="false"
      />
      <div class="gva-btn-list">
        <el-button v-if="canCreateUser" type="primary" icon="plus" @click="addUser"
          >新增用户</el-button
        >
      </div>
      <el-table :data="tableData" row-key="ID" :default-sort="{ prop: 'ID', order: 'descending' }" @sort-change="sortChange">
        <el-table-column align="left" label="头像" min-width="75">
          <template #default="scope">
            <CustomPic style="margin-top: 8px" :pic-src="scope.row.headerImg" />
          </template>
        </el-table-column>
        <el-table-column align="left" label="ID" min-width="50" prop="ID" sortable="custom" />
        <el-table-column
          align="left"
          label="用户名"
          min-width="150"
          prop="userName"
        />
        <el-table-column
          align="left"
          label="昵称"
          min-width="150"
          prop="nickName"
        />
        <el-table-column v-if="canManageWechatBindings" label="微信绑定" width="245">
          <template #default="{ row }">
            <span v-if="querying">查询中</span>
            <el-button v-else-if="bindingFailed" type="primary" link @click="refreshBindings">查询失败，重试</el-button>
            <div v-else class="flex items-center gap-2">
              <el-tag disable-transitions :type="mobileLinks.has(row.ID) ? 'success' : 'info'">{{ mobileLinks.has(row.ID) ? '已绑定' : '未绑定' }}</el-tag>
              <div v-if="mobileLinks.has(row.ID)" class="flex flex-col items-start">
                <el-button
                  v-for="link in mobileLinks.get(row.ID)" :key="link.version" type="danger" link class="!ml-0"
                  :loading="unlinking === link.version" :disabled="Boolean(unlinking)"
                  @click="unlink(row, link)"
                >
                  解除绑定{{ mobileLinks.get(row.ID).length > 1 ? (link.method === 'local' ? '（本地账号）' : '（统一登录）') : '' }}
                </el-button>
              </div>
            </div>
          </template>
        </el-table-column>
        <el-table-column
          align="left"
          label="手机号"
          min-width="180"
          prop="phone"
        />
        <el-table-column
          align="left"
          label="邮箱"
          min-width="180"
          prop="email"
        />
        <el-table-column align="left" label="用户角色" min-width="200">
          <template #default="scope">
            <span v-if="!canUserAction(scope.row, 'assignRoles')">
              {{ scope.row.authorities?.map(role => role.authorityName).join('、') || '—' }}
            </span>
            <el-cascader
              v-else
              v-model="scope.row.authorityIds"
              :options="authOptions"
              :show-all-levels="false"
              collapse-tags
              :props="{
                multiple: true,
                checkStrictly: true,
                label: 'authorityName',
                value: 'authorityId',
                disabled: 'disabled',
                emitPath: false
              }"
              :clearable="false"
              @visible-change="
                (flag) => {
                  changeAuthority(scope.row, flag, 0)
                }
              "
              @remove-tag="
                (removeAuth) => {
                  changeAuthority(scope.row, false, removeAuth)
                }
              "
            />
          </template>
        </el-table-column>
        <el-table-column align="left" label="启用" min-width="150">
          <template #default="scope">
            <el-switch
              v-model="scope.row.enable"
              :disabled="!canUserAction(scope.row, 'edit')"
              inline-prompt
              :active-value="1"
              :inactive-value="2"
              @change="
                () => {
                  switchEnable(scope.row)
                }
              "
            />
          </template>
        </el-table-column>
        <el-table-column v-if="consoleAdmissionRequired" label="致慧登录准入" min-width="165">
          <template #default="{ row }">
            <el-tag :type="row.consoleAdmission ? 'success' : 'info'">
              {{ row.consoleAdmission ? '已开通' : row.identityBound ? '未开通' : '未绑定身份' }}
            </el-tag>
            <el-button
              v-if="canManageConsoleAdmission && row.identityBound && row.ID !== userStore.userInfo.ID"
              type="primary"
              link
              :loading="admissionSavingId === row.ID"
              :disabled="admissionSavingId !== null"
              @click="changeConsoleAdmission(row)"
            >
              {{ row.consoleAdmission ? '撤销' : '开通' }}
            </el-button>
          </template>
        </el-table-column>

        <el-table-column label="操作" :min-width="appStore.operateMinWith" fixed="right">
          <template #default="scope">
            <el-button
              type="primary"
              link
              icon="delete"
              v-if="canUserAction(scope.row, 'delete')"
              @click="deleteUserFunc(scope.row)"
              >删除</el-button
            >
            <el-button
              type="primary"
              link
              icon="edit"
              v-if="canUserAction(scope.row, 'edit')"
              @click="openEdit(scope.row)"
              >编辑</el-button
            >
            <el-button
              type="primary"
              link
              icon="magic-stick"
              v-if="!userStore.identityMode && canUserAction(scope.row, 'resetPassword')"
              @click="resetPasswordFunc(scope.row)"
              >重置密码</el-button
            >
            <el-button v-if="userStore.identityMode && canUserAction(scope.row, 'bindIdentity') && !scope.row.identityBound" type="primary" link @click="bindUserIdentity(scope.row)">绑定身份</el-button>
          </template>
        </el-table-column>
      </el-table>
      <div class="gva-pagination">
        <el-pagination
          :current-page="page"
          :page-size="pageSize"
          :page-sizes="[10, 30, 50, 100]"
          :total="total"
          layout="total, sizes, prev, pager, next, jumper"
          @current-change="handleCurrentChange"
          @size-change="handleSizeChange"
        />
      </div>
    </div>
    <!-- 重置密码对话框 -->
    <el-dialog
      v-model="resetPwdDialog"
      title="重置密码"
      width="500px"
      :close-on-click-modal="false"
      :close-on-press-escape="false"
    >
      <el-form :model="resetPwdInfo" ref="resetPwdForm" label-width="100px">
        <el-form-item label="用户账号">
          <el-input v-model="resetPwdInfo.userName" disabled />
        </el-form-item>
        <el-form-item label="用户昵称">
          <el-input v-model="resetPwdInfo.nickName" disabled />
        </el-form-item>
        <el-form-item label="新密码">
          <div class="flex w-full">
            <el-input class="flex-1" v-model="resetPwdInfo.password" placeholder="请输入新密码" show-password />
            <el-button type="primary" @click="generateRandomPassword" style="margin-left: 10px">
              生成随机密码
            </el-button>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="closeResetPwdDialog">取 消</el-button>
          <el-button type="primary" @click="confirmResetPassword">确 定</el-button>
        </div>
      </template>
    </el-dialog>

    <el-drawer
      v-model="addUserDialog"
      :size="appStore.drawerSize"
      :show-close="false"
      :close-on-click-modal="!savingUser"
      :close-on-press-escape="!savingUser"
    >
      <template #header>
        <div class="flex justify-between items-center">
          <span class="text-lg">用户</span>
          <div>
            <el-button :disabled="savingUser" @click="closeAddUserDialog">取 消</el-button>
            <el-button type="primary" :loading="savingUser" @click="enterAddUserDialog"
              >确 定</el-button
            >
          </div>
        </div>
      </template>

      <el-form
        ref="userForm"
        :rules="rules"
        :model="userInfo"
        :disabled="savingUser"
        label-width="80px"
      >
        <el-form-item
          v-if="dialogFlag === 'add'"
          label="用户名"
          prop="userName"
          :error="usernameError"
        >
          <el-input v-model="userInfo.userName" @input="usernameError = ''" />
        </el-form-item>
        <el-form-item v-if="dialogFlag === 'add'" :label="userStore.identityMode ? '临时密码' : '密码'" prop="password">
          <el-input v-model="userInfo.password" type="password" show-password autocomplete="new-password" />
        </el-form-item>
        <template v-if="dialogFlag === 'add' && userStore.identityMode">
          <el-form-item label="姓" prop="lastName">
            <el-input v-model.trim="userInfo.lastName" maxlength="120" />
          </el-form-item>
          <el-form-item label="名" prop="firstName">
            <el-input v-model.trim="userInfo.firstName" maxlength="120" />
          </el-form-item>
          <el-form-item v-if="canManageConsoleAdmission">
            <el-checkbox v-model="userInfo.consoleAdmission">允许登录致慧</el-checkbox>
          </el-form-item>
        </template>
        <el-form-item label="昵称" prop="nickName">
          <el-input v-model="userInfo.nickName" />
        </el-form-item>
        <el-form-item label="手机号" prop="phone">
          <el-input v-model="userInfo.phone" />
        </el-form-item>
        <el-form-item label="邮箱" prop="email">
          <el-input v-model="userInfo.email" />
        </el-form-item>
        <el-form-item v-if="dialogFlag === 'add' || canUserAction(userInfo, 'assignRoles')" label="用户角色" prop="authorityId">
          <el-cascader
            v-model="userInfo.authorityIds"
            style="width: 100%"
            :options="authOptions"
            :show-all-levels="false"
            :props="{
              multiple: true,
              checkStrictly: true,
              label: 'authorityName',
              value: 'authorityId',
              disabled: 'disabled',
              emitPath: false
            }"
            :clearable="false"
          />
        </el-form-item>
        <el-form-item label="启用" prop="disabled">
          <el-switch
            v-model="userInfo.enable"
            inline-prompt
            :active-value="1"
            :inactive-value="2"
          />
        </el-form-item>
        <el-form-item label="头像" label-width="80px">
          <SelectImage v-model="userInfo.headerImg" />
        </el-form-item>
      </el-form>
    </el-drawer>
  </div>
</template>

<script setup>
  import {
    getUserList,
    setUserAuthorities,
    setConsoleAdmission,
    register,
    deleteUser
  } from '@/api/user'

  import { getAuthorityList } from '@/api/authority'
  import CustomPic from '@/components/customPic/index.vue'
  import WarningBar from '@/components/warningBar/warningBar.vue'
  import { useUserStore } from '@/pinia/modules/user'
  import { useUserWechatBindings } from '@/plugin/site-control/view/wechat-bindings.js'
  import { bindIdentity } from '@/api/identity'
  import { setUserInfo, resetPassword } from '@/api/user.js'

  import { nextTick, ref, watch } from 'vue'
  import { ElMessage, ElMessageBox } from 'element-plus'
  import SelectImage from '@/components/selectImage/selectImage.vue'
  import { useAppStore } from "@/pinia";
  import { toSQLLine } from '@/utils/stringFun'

  defineOptions({
    name: 'User'
  })

  const appStore = useAppStore()
  const userStore = useUserStore()
  const canCreateUser = ref(false)
  const noAssignableRoles = ref(false)
  const userActions = ref({})
  const canUserAction = (row, action) => userActions.value[row.ID]?.[action] === true
  const consoleAdmissionRequired = ref(false)
  const canManageConsoleAdmission = ref(false)
  const admissionSavingId = ref(null)
  const bindUserIdentity = async (row) => {
    try {
      const { value } = await ElMessageBox.prompt(
        `为 ${row.userName} 绑定身份中心用户 ID。请确认用户身份，绑定后不能在此替换。`,
        '绑定统一身份',
        { inputPlaceholder: 'Keycloak 用户 ID（subject）', inputValidator: (value) => Boolean(value?.trim()) || '请输入用户 ID' }
      )
      const res = await bindIdentity({ userId: row.ID, subject: value.trim() })
      if (res.code === 0) {
        ElMessage.success('身份绑定成功')
        await getTableData()
      }
    } catch { /* Cancel and request errors are handled by the shared request client. */ }
  }

  const changeConsoleAdmission = async (row) => {
    if (admissionSavingId.value !== null) return
    const active = !row.consoleAdmission
    admissionSavingId.value = row.ID
    try {
      if (!active) {
        await ElMessageBox.confirm(
          `撤销 ${row.userName} 的 致慧登录准入将结束其当前 致慧会话，是否继续？`,
          '撤销登录准入',
          { type: 'warning', confirmButtonText: '撤销', cancelButtonText: '取消' }
        )
      }
      const res = await setConsoleAdmission({ ID: row.ID, active })
      if (res.code === 0) {
        row.consoleAdmission = active
        ElMessage.success(active ? '已开通 致慧登录准入' : '已撤销 致慧登录准入')
      }
    } catch { /* Cancel and request errors are handled by the shared request client. */ }
    finally {
      admissionSavingId.value = null
    }
  }

  const searchInfo = ref({
    username: '',
    nickname: '',
    phone: '',
    email: ''
  })

  const onSubmit = () => {
    page.value = 1
    getTableData()
  }

  const onReset = () => {
    searchInfo.value = {
      username: '',
      nickname: '',
      phone: '',
      email: ''
    }
    orderKey.value = 'id'
    desc.value = true
    getTableData()
  }
  // 初始化相关
  const setAuthorityOptions = (AuthorityData, optionsData) => {
    AuthorityData &&
      AuthorityData.forEach((item) => {
        if (item.children && item.children.length) {
          const option = {
            authorityId: item.authorityId,
            authorityName: item.authorityName,
            children: []
          }
          setAuthorityOptions(item.children, option.children)
          optionsData.push(option)
        } else {
          const option = {
            authorityId: item.authorityId,
            authorityName: item.authorityName
          }
          optionsData.push(option)
        }
      })
  }

  const page = ref(1)
  const total = ref(0)
  const pageSize = ref(10)
  const tableData = ref([])
  const canManageWechatBindings = ref(false)
  const { mobileLinks, querying, failed: bindingFailed, unlinking, refreshBindings, unlink } =
    useUserWechatBindings(() => canManageWechatBindings.value ? tableData.value : [])
  let latestListRequest = 0
  const orderKey = ref('id')
  const desc = ref(true)

  const sortChange = ({ prop, order }) => {
    if (prop) {
      orderKey.value = prop === 'ID' ? 'id' : toSQLLine(prop)
      desc.value = order === 'descending'
    }
    getTableData()
  }
  // 分页
  const handleSizeChange = (val) => {
    pageSize.value = val
    getTableData()
  }

  const handleCurrentChange = (val) => {
    page.value = val
    getTableData()
  }

  // 查询
  const getTableData = async () => {
    const request = ++latestListRequest
    canCreateUser.value = false
    noAssignableRoles.value = false
    userActions.value = {}
    const table = await getUserList({
      page: page.value,
      pageSize: pageSize.value,
      orderKey: orderKey.value,
      desc: desc.value,
      ...searchInfo.value
    })
    if (request === latestListRequest && table.code === 0) {
      canCreateUser.value = table.data.canCreateUser === true
      userActions.value = table.data.userActions || {}
      tableData.value = table.data.list
      canManageWechatBindings.value = Boolean(table.data.canManageWechatBindings)
      void refreshBindings()
      consoleAdmissionRequired.value = Boolean(table.data.consoleAdmissionRequired)
      canManageConsoleAdmission.value = Boolean(table.data.canManageConsoleAdmission)
      total.value = table.data.total
      page.value = table.data.page
      pageSize.value = table.data.pageSize
      if (table.data.delegatedRoles != null) {
        noAssignableRoles.value = Object.keys(table.data.delegatedRoles).length === 0
        authOptions.value = Object.entries(table.data.delegatedRoles).map(([id, authorityName]) => ({
          authorityId: Number(id), authorityName
        }))
      } else if (!authOptions.value.length) {
        const res = await getAuthorityList()
        if (request === latestListRequest && res.code === 0) setOptions(res.data)
      }
    }
  }

  watch(
    () => tableData.value,
    () => {
      setAuthorityIds()
    }
  )

  const authOptions = ref([])
  const setOptions = (authData) => {
    authOptions.value = []
    setAuthorityOptions(authData, authOptions.value)
  }

  void getTableData()

  // 重置密码对话框相关
  const resetPwdDialog = ref(false)
  const resetPwdForm = ref(null)
  const resetPwdInfo = ref({
    ID: '',
    userName: '',
    nickName: '',
    password: ''
  })

  // 生成随机密码
  const generateRandomPassword = () => {
    const chars = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789!@#$%^&*'
    let password = ''
    for (let i = 0; i < 12; i++) {
      password += chars.charAt(Math.floor(Math.random() * chars.length))
    }
    resetPwdInfo.value.password = password
    // 复制到剪贴板
    navigator.clipboard.writeText(password).then(() => {
      ElMessage({
        type: 'success',
        message: '密码已复制到剪贴板'
      })
    }).catch(() => {
      ElMessage({
        type: 'error',
        message: '复制失败，请手动复制'
      })
    })
  }

  // 打开重置密码对话框
  const resetPasswordFunc = (row) => {
    resetPwdInfo.value.ID = row.ID
    resetPwdInfo.value.userName = row.userName
    resetPwdInfo.value.nickName = row.nickName
    resetPwdInfo.value.password = ''
    resetPwdDialog.value = true
  }

  // 确认重置密码
  const confirmResetPassword = async () => {
    if (!resetPwdInfo.value.password) {
      ElMessage({
        type: 'warning',
        message: '请输入或生成密码'
      })
      return
    }

    const res = await resetPassword({
      ID: resetPwdInfo.value.ID,
      password: resetPwdInfo.value.password
    })

    if (res.code === 0) {
      ElMessage({
        type: 'success',
        message: res.msg || '密码重置成功'
      })
      resetPwdDialog.value = false
    } else {
      ElMessage({
        type: 'error',
        message: res.msg || '密码重置失败'
      })
    }
  }

  // 关闭重置密码对话框
  const closeResetPwdDialog = () => {
    resetPwdInfo.value.password = ''
    resetPwdDialog.value = false
  }
  const setAuthorityIds = () => {
    tableData.value &&
      tableData.value.forEach((user) => {
        user.authorityIds =
          user.authorities &&
          user.authorities.map((i) => {
            return i.authorityId
          })
      })
  }

  const deleteUserFunc = async (row) => {
    ElMessageBox.confirm(userStore.identityMode ? '删除后台用户将解除本中控的身份关联、撤销本地会话和站点授权。Keycloak 账号及其启用状态保持不变，是否继续？' : '确定要删除吗?', '提示', {
      confirmButtonText: '确定',
      cancelButtonText: '取消',
      type: 'warning'
    }).then(async () => {
      const res = await deleteUser({ id: row.ID })
      if (res.code === 0) {
        ElMessage.success('删除成功')
        await getTableData()
      }
    })
  }

  // 弹窗相关
  const emptyUser = () => ({
    userName: '',
    password: '',
    nickName: '',
    firstName: '',
    lastName: '',
    consoleAdmission: false,
    phone: '',
    email: '',
    headerImg: '',
    authorityId: '',
    authorityIds: [],
    enable: 1
  })
  const userInfo = ref(emptyUser())
  const usernameError = ref('')
  const savingUser = ref(false)

  const rules = ref({
    userName: [
      { required: true, message: '请输入用户名', trigger: 'blur' },
      { min: 5, message: '最低5位字符', trigger: 'blur', transform: (value) => userStore.identityMode ? value?.trim() : value }
    ],
    password: [
      { required: true, message: '请输入用户密码', trigger: 'blur' },
      { min: userStore.identityMode ? 8 : 6, message: userStore.identityMode ? '最低8位字符' : '最低6位字符', trigger: 'blur' }
    ],
    nickName: [{ required: true, message: '请输入用户昵称', trigger: 'blur' }],
    firstName: [{ required: true, message: '请输入名', trigger: 'blur' }],
    lastName: [{ required: true, message: '请输入姓', trigger: 'blur' }],
    phone: [
      {
        pattern: /^1([38][0-9]|4[014-9]|[59][0-35-9]|6[2567]|7[0-8])\d{8}$/,
        message: '请输入合法手机号',
        trigger: 'blur'
      }
    ],
    email: [
      {
        pattern: /^([0-9A-Za-z\-_.]+)@([0-9a-z]+\.[a-z]{2,3}(\.[a-z]{2})?)$/g,
        message: '请输入正确的邮箱',
        trigger: 'blur'
      }
    ],
    authorityId: [
      { required: true, message: '请选择用户角色', trigger: 'blur' }
    ]
  })
  const userForm = ref(null)
  const enterAddUserDialog = async () => {
    if (savingUser.value || usernameError.value) return
    savingUser.value = true
    try {
      userInfo.value.authorityId = userInfo.value.authorityIds[0]
      if (!await userForm.value.validate().catch(() => false)) return

      const creating = dialogFlag.value === 'add'
      if (creating ? !canCreateUser.value : !canUserAction(userInfo.value, 'edit')) return
      const { firstName, lastName, consoleAdmission, ...req } = userInfo.value
      delete req.identityBound
      if (!creating && !canUserAction(userInfo.value, 'assignRoles')) {
        delete req.authorityIds
        delete req.authorityId
      }
      if (creating && userStore.identityMode) {
        req.userName = req.userName.trim().toLowerCase()
        req.firstName = firstName
        req.lastName = lastName
        req.consoleAdmission = canManageConsoleAdmission.value && consoleAdmission
      }
      const res = creating ? await register(req) : await setUserInfo(req)
      if (creating && res.data?.usernameConflict === true) {
        usernameError.value = '该用户名已被使用'
      }
      if (res.code === 0) {
        ElMessage.success(creating ? '创建成功' : '编辑成功')
        closeAddUserDialog()
        await getTableData()
      }
    } catch { /* Request errors are handled by the shared request client. */ }
    finally {
      savingUser.value = false
    }
  }

  const addUserDialog = ref(false)
  const closeAddUserDialog = () => {
    userForm.value.clearValidate()
    userInfo.value = emptyUser()
    usernameError.value = ''
    addUserDialog.value = false
  }

  const dialogFlag = ref('add')

  const addUser = () => {
    dialogFlag.value = 'add'
    userInfo.value = emptyUser()
    usernameError.value = ''
    addUserDialog.value = true
  }

  const tempAuth = {}
  const changeAuthority = async (row, flag, removeAuth) => {
    if (flag) {
      if (!removeAuth) {
        tempAuth[row.ID] = [...row.authorityIds]
      }
      return
    }
    await nextTick()
    const res = await setUserAuthorities({
      ID: row.ID,
      authorityIds: row.authorityIds
    })
    if (res.code === 0) {
      ElMessage({ type: 'success', message: '角色设置成功' })
    } else {
      if (!removeAuth) {
        row.authorityIds = [...tempAuth[row.ID]]
        delete tempAuth[row.ID]
      } else {
        row.authorityIds = [removeAuth, ...row.authorityIds]
      }
    }
  }

  const openEdit = (row) => {
    dialogFlag.value = 'edit'
    usernameError.value = ''
    userInfo.value = JSON.parse(JSON.stringify(row))
    addUserDialog.value = true
  }

  watch(() => userStore.userInfo.authorityId, () => {
    latestListRequest++
    canCreateUser.value = false
    noAssignableRoles.value = false
    userActions.value = {}
    canManageWechatBindings.value = false
    canManageConsoleAdmission.value = false
    tableData.value = []
    addUserDialog.value = false
    resetPwdDialog.value = false
    authOptions.value = []
    void getTableData()
  })

  const switchEnable = async (row) => {
    userInfo.value = JSON.parse(JSON.stringify(row))
    await nextTick()
    const req = {
      ...userInfo.value
    }
    delete req.authorityIds
    delete req.authorityId
    const res = await setUserInfo(req)
    if (res.code === 0) {
      ElMessage({
        type: 'success',
        message: `${req.enable === 2 ? '禁用' : '启用'}成功`
      })
      await getTableData()
      userInfo.value.headerImg = ''
      userInfo.value.authorityIds = []
    }
  }
</script>

<style lang="scss">
  .header-img-box {
    @apply w-52 h-52 border border-solid border-gray-300 rounded-xl flex justify-center items-center cursor-pointer;
  }
</style>
