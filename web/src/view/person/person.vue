<template>
  <div class="profile-container">
    <el-alert v-if="userStore.identityMode" type="info" :closable="false">
      身份资料和密码由统一身份中心管理。
      <el-link :href="userStore.identityAccountURL" target="_blank" rel="noopener noreferrer" type="primary">前往身份中心</el-link>
    </el-alert>

    <section class="profile-card profile-summary">
      <SelectImage v-model="userStore.userInfo.headerImg" file-type="image" rounded />
      <div class="profile-identity">
        <div v-if="!editFlag" class="flex items-center gap-2">
          <h1>{{ userStore.userInfo.nickName }}</h1>
          <el-button
            v-if="!userStore.identityMode"
            text
            icon="edit"
            aria-label="编辑昵称"
            @click="openEdit"
          />
        </div>
        <div v-else class="profile-edit">
          <el-input v-model="nickName" aria-label="昵称" />
          <div class="flex gap-2">
            <el-button type="primary" class="!ml-0" @click="enterEdit">确认</el-button>
            <el-button class="!ml-0" @click="closeEdit">取消</el-button>
          </div>
        </div>

      </div>

      <div class="profile-actions">
        <el-button type="primary" plain icon="message" class="!ml-0">发送消息</el-button>
        <el-button icon="share" class="!ml-0">分享主页</el-button>
      </div>
    </section>

    <div class="profile-grid">
      <div class="profile-sidebar">
        <section class="profile-card">
          <h2><el-icon><info-filled /></el-icon>基本信息</h2>
          <dl class="profile-details">
            <div>
              <dt><el-icon><phone /></el-icon>手机号码</dt>
              <dd>
                <span>{{ userStore.userInfo.phone || '未设置' }}</span>
                <el-button link type="primary" aria-label="修改手机号码" @click="changePhoneFlag = true">
                  修改
                </el-button>
              </dd>
            </div>
            <div>
              <dt><el-icon><message /></el-icon>邮箱地址</dt>
              <dd>
                <span>{{ userStore.userInfo.email || '未设置' }}</span>
                <el-button
                  v-if="!userStore.identityMode"
                  link
                  type="primary"
                  aria-label="修改邮箱地址"
                  @click="changeEmailFlag = true"
                >
                  修改
                </el-button>
              </dd>
            </div>
            <div>
              <dt><el-icon><lock /></el-icon>账号密码</dt>
              <dd>
                <span>已设置</span>
                <el-button
                  v-if="!userStore.identityMode"
                  link
                  type="primary"
                  aria-label="修改账号密码"
                  @click="showPassword = true"
                >
                  修改
                </el-button>
              </dd>
            </div>
          </dl>
        </section>

        <section class="profile-card">
          <h2><el-icon><medal /></el-icon>技能特长</h2>
          <div class="flex flex-wrap items-center gap-2">
            <el-tag effect="plain" type="success">GoLang</el-tag>
            <el-tag effect="plain" type="warning">JavaScript</el-tag>
            <el-tag effect="plain" type="danger">Vue</el-tag>
            <el-tag effect="plain" type="info">Gorm</el-tag>
            <el-button link type="primary" class="!ml-0">
              <el-icon><plus /></el-icon>
              添加技能
            </el-button>
          </div>
        </section>
      </div>

      <section class="profile-card">
        <el-tabs>
          <el-tab-pane>
            <template #label>
              <div class="flex items-center gap-2">
                <el-icon><data-line /></el-icon>
                数据统计
              </div>
            </template>
            <div class="profile-stats">
              <div class="stat-card">
                <strong>138</strong>
                <span>项目参与</span>
              </div>
              <div class="stat-card">
                <strong>2.3k</strong>
                <span>代码提交</span>
              </div>
              <div class="stat-card">
                <strong>95%</strong>
                <span>任务完成</span>
              </div>
              <div class="stat-card">
                <strong>12</strong>
                <span>获得勋章</span>
              </div>
            </div>
          </el-tab-pane>

          <el-tab-pane>
            <template #label>
              <div class="flex items-center gap-2">
                <el-icon><calendar /></el-icon>
                近期动态
              </div>
            </template>
            <el-timeline class="profile-timeline">
              <el-timeline-item
                v-for="(activity, index) in activities"
                :key="index"
                :type="activity.type"
                :timestamp="activity.timestamp"
                :hollow="true"
              >
                <h3>{{ activity.title }}</h3>
                <p>{{ activity.content }}</p>
              </el-timeline-item>
            </el-timeline>
          </el-tab-pane>
        </el-tabs>
      </section>
    </div>

    <!-- 弹窗 -->
    <el-dialog
      v-model="showPassword"
      title="修改密码"
      width="min(400px, calc(100vw - 24px))"
      @close="clearPassword"
    >
      <el-form
        ref="modifyPwdForm"
        :model="pwdModify"
        :rules="rules"
        label-position="top"
      >
        <el-form-item :minlength="6" label="原密码" prop="password">
          <el-input v-model="pwdModify.password" show-password />
        </el-form-item>
        <el-form-item :minlength="6" label="新密码" prop="newPassword">
          <el-input v-model="pwdModify.newPassword" show-password />
        </el-form-item>
        <el-form-item :minlength="6" label="确认密码" prop="confirmPassword">
          <el-input v-model="pwdModify.confirmPassword" show-password />
        </el-form-item>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="showPassword = false">取 消</el-button>
          <el-button type="primary" @click="savePassword">确 定</el-button>
        </div>
      </template>
    </el-dialog>

    <el-dialog
      v-model="changePhoneFlag"
      title="修改手机号"
      width="min(400px, calc(100vw - 24px))"
    >
      <el-form :model="phoneForm" label-position="top">
        <el-form-item label="手机号">
          <el-input v-model="phoneForm.phone" placeholder="请输入新的手机号码">
            <template #prefix>
              <el-icon><phone /></el-icon>
            </template>
          </el-input>
        </el-form-item>
        <el-form-item label="验证码">
          <div class="profile-verification">
            <el-input
              v-model="phoneForm.code"
              placeholder="请输入验证码[模拟]"
            >
              <template #prefix>
                <el-icon><key /></el-icon>
              </template>
            </el-input>
            <el-button
              type="primary"
              :disabled="time > 0"
              @click="getCode"
            >
              {{ time > 0 ? `${time}s` : '获取验证码' }}
            </el-button>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="closeChangePhone">取 消</el-button>
          <el-button type="primary" @click="changePhone">确 定</el-button>
        </div>
      </template>
    </el-dialog>

    <el-dialog
      v-model="changeEmailFlag"
      title="修改邮箱"
      width="min(400px, calc(100vw - 24px))"
    >
      <el-form :model="emailForm" label-position="top">
        <el-form-item label="邮箱">
          <el-input v-model="emailForm.email" placeholder="请输入新的邮箱地址">
            <template #prefix>
              <el-icon><message /></el-icon>
            </template>
          </el-input>
        </el-form-item>
        <el-form-item label="验证码">
          <div class="profile-verification">
            <el-input
              v-model="emailForm.code"
              placeholder="请输入验证码[模拟]"
            >
              <template #prefix>
                <el-icon><key /></el-icon>
              </template>
            </el-input>
            <el-button
              type="primary"
              :disabled="emailTime > 0"
              @click="getEmailCode"
            >
              {{ emailTime > 0 ? `${emailTime}s` : '获取验证码' }}
            </el-button>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <div class="dialog-footer">
          <el-button @click="closeChangeEmail">取 消</el-button>
          <el-button type="primary" @click="changeEmail">确 定</el-button>
        </div>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
  import { setSelfInfo, changePassword } from '@/api/user.js'
  import { reactive, ref, watch } from 'vue'
  import { ElMessage } from 'element-plus'
  import { useUserStore } from '@/pinia/modules/user'
  import SelectImage from '@/components/selectImage/selectImage.vue'
  defineOptions({
    name: 'Person'
  })

  const userStore = useUserStore()
  const modifyPwdForm = ref(null)
  const showPassword = ref(false)
  const pwdModify = ref({})
  const nickName = ref('')
  const editFlag = ref(false)

  const rules = reactive({
    password: [
      { required: true, message: '请输入密码', trigger: 'blur' },
      { min: 6, message: '最少6个字符', trigger: 'blur' }
    ],
    newPassword: [
      { required: true, message: '请输入新密码', trigger: 'blur' },
      { min: 6, message: '最少6个字符', trigger: 'blur' }
    ],
    confirmPassword: [
      { required: true, message: '请输入确认密码', trigger: 'blur' },
      { min: 6, message: '最少6个字符', trigger: 'blur' },
      {
        validator: (rule, value, callback) => {
          if (value !== pwdModify.value.newPassword) {
            callback(new Error('两次密码不一致'))
          } else {
            callback()
          }
        },
        trigger: 'blur'
      }
    ]
  })

  const savePassword = async () => {
    modifyPwdForm.value.validate((valid) => {
      if (valid) {
        changePassword({
          password: pwdModify.value.password,
          newPassword: pwdModify.value.newPassword
        }).then((res) => {
          if (res.code === 0) {
            ElMessage.success('修改密码成功！')
          }
          showPassword.value = false
        })
      }
    })
  }

  const clearPassword = () => {
    pwdModify.value = {
      password: '',
      newPassword: '',
      confirmPassword: ''
    }
    modifyPwdForm.value?.clearValidate()
  }

  const openEdit = () => {
    nickName.value = userStore.userInfo.nickName
    editFlag.value = true
  }

  const closeEdit = () => {
    nickName.value = ''
    editFlag.value = false
  }

  const enterEdit = async () => {
    const res = await setSelfInfo({
      nickName: nickName.value
    })
    if (res.code === 0) {
      userStore.ResetUserInfo({ nickName: nickName.value })
      ElMessage.success('修改成功')
    }
    nickName.value = ''
    editFlag.value = false
  }

  const changePhoneFlag = ref(false)
  const time = ref(0)
  const phoneForm = reactive({
    phone: '',
    code: ''
  })

  const getCode = async () => {
    time.value = 60
    let timer = setInterval(() => {
      time.value--
      if (time.value <= 0) {
        clearInterval(timer)
        timer = null
      }
    }, 1000)
  }

  const closeChangePhone = () => {
    changePhoneFlag.value = false
    phoneForm.phone = ''
    phoneForm.code = ''
  }

  const changePhone = async () => {
    const res = await setSelfInfo({ phone: phoneForm.phone })
    if (res.code === 0) {
      ElMessage.success('修改成功')
      userStore.ResetUserInfo({ phone: phoneForm.phone })
      closeChangePhone()
    }
  }

  const changeEmailFlag = ref(false)
  const emailTime = ref(0)
  const emailForm = reactive({
    email: '',
    code: ''
  })

  const getEmailCode = async () => {
    emailTime.value = 60
    let timer = setInterval(() => {
      emailTime.value--
      if (emailTime.value <= 0) {
        clearInterval(timer)
        timer = null
      }
    }, 1000)
  }

  const closeChangeEmail = () => {
    changeEmailFlag.value = false
    emailForm.email = ''
    emailForm.code = ''
  }

  const changeEmail = async () => {
    const res = await setSelfInfo({ email: emailForm.email })
    if (res.code === 0) {
      ElMessage.success('修改成功')
      userStore.ResetUserInfo({ email: emailForm.email })
      closeChangeEmail()
    }
  }

  watch(() => userStore.userInfo.headerImg, async(val) => {
    const res = await setSelfInfo({ headerImg: val })
    if (res.code === 0) {
      userStore.ResetUserInfo({ headerImg: val })
      ElMessage({
        type: 'success',
        message: '设置成功',
      })
    }
  })

  // 添加活动数据
  const activities = [
    {
      timestamp: '2024-01-10',
      title: '完成项目里程碑',
      content: '成功完成第三季度主要项目开发任务，获得团队一致好评',
      type: 'primary'
    },
    {
      timestamp: '2024-01-11',
      title: '代码审核完成',
      content: '完成核心模块代码审核，提出多项改进建议并获采纳',
      type: 'success'
    },
    {
      timestamp: '2024-01-12',
      title: '技术分享会',
      content: '主持团队技术分享会，分享前端性能优化经验',
      type: 'warning'
    },
    {
      timestamp: '2024-01-13',
      title: '新功能上线',
      content: '成功上线用户反馈的新特性，显著提升用户体验',
      type: 'danger'
    }
  ]
</script>

<style scoped>
.profile-container {
  display: grid;
  gap: var(--gva-content-gap);
  color: var(--gva-text);
}

.profile-card {
  min-width: 0;
  padding: var(--gva-content-gap);
  border: 1px solid var(--gva-border);
  border-radius: var(--gva-radius);
  background: var(--gva-surface);
}

.profile-summary {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--gva-content-gap);
}

.profile-identity {
  flex: 1 1 300px;
  min-width: 0;
}

.profile-identity h1 {
  overflow-wrap: anywhere;
  margin: 0;
  font-size: 18px;
  font-weight: 600;
}

.profile-card h2 {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 0 12px;
  font-size: 16px;
  font-weight: 600;
}

.profile-card h2 .el-icon {
  color: var(--gva-text-secondary);
}

.profile-edit,
.profile-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.profile-edit > .el-input {
  width: min(100%, 220px);
}

.profile-details dt {
  display: flex;
  align-items: center;
  gap: 6px;
}

.profile-grid {
  display: grid;
  grid-template-columns: minmax(260px, 1fr) minmax(0, 2fr);
  align-items: start;
  gap: var(--gva-content-gap);
}

.profile-sidebar {
  display: grid;
  gap: var(--gva-content-gap);
}

.profile-details {
  margin: 0;
}

.profile-details > div {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: center;
  gap: 10px;
  min-height: 38px;
  padding-block: 4px;
}

.profile-details > div + div {
  border-top: 1px solid var(--gva-border);
}

.profile-details dt,
.profile-timeline p {
  color: var(--gva-text-secondary);
}

.profile-details dd {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin: 0;
  overflow-wrap: anywhere;
}

.profile-stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 8px;
}

.stat-card {
  display: grid;
  gap: 4px;
  padding: 12px;
  border: 1px solid var(--gva-border);
  border-radius: var(--gva-radius);
  background: var(--gva-canvas);
  color: var(--gva-text-secondary);
}

.stat-card strong {
  color: var(--gva-text);
  font-size: 22px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.profile-timeline {
  padding-inline-start: 4px;
}

.profile-timeline h3 {
  margin: 0 0 4px;
  font-size: 14px;
  font-weight: 600;
}

.profile-timeline p {
  margin: 0;
}

.profile-verification {
  display: flex;
  align-items: center;
  width: 100%;
  gap: 8px;
}

.profile-verification .el-input {
  min-width: 0;
  flex: 1;
}

@media (max-width: 992px) {
  .profile-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 520px) {
  .profile-stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .profile-summary .profile-identity {
    flex-basis: 100%;
  }
}
</style>
