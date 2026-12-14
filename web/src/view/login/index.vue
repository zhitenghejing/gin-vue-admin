<template>
  <div
    v-if="loginMode !== 'local'"
    class="flex min-h-screen flex-col items-center justify-center gap-4"
    role="status"
  >
    <p>{{ loginMode === 'unavailable' ? '暂时无法打开登录页，请重试' : '正在打开登录页…' }}</p>
    <el-button v-if="loginMode === 'unavailable'" type="primary" @click="prepareLogin">重试</el-button>
  </div>
  <div v-else id="userLayout" class="login-scroll">
    <div class="gva-login">
      <SignInBrandPanel>
        <main class="gva-login-form">
          <h1>欢迎登录</h1>
          <p class="gva-login-subtitle">使用公司账号访问致慧中控台</p>
          <el-form
            ref="loginForm"
            :model="loginFormData"
            :rules="rules"
            :validate-on-rule-change="false"
            label-position="top"
            size="large"
            @submit.prevent="submitForm"
          >
            <el-form-item prop="username" label="用户名">
              <el-input
                v-model="loginFormData.username"
                :prefix-icon="User"
                autocomplete="username"
                placeholder="请输入用户名"
              />
            </el-form-item>
            <el-form-item prop="password" label="密码">
              <el-input
                v-model="loginFormData.password"
                :prefix-icon="Lock"
                type="password"
                show-password
                autocomplete="current-password"
                placeholder="请输入密码"
              />
            </el-form-item>
            <el-form-item
              v-if="loginFormData.openCaptcha"
              prop="captcha"
              label="验证码"
            >
              <el-input
                v-model="loginFormData.captcha"
                class="flex-1 mr-5"
                inputmode="numeric"
                placeholder="请输入验证码"
              />
              <button
                type="button"
                class="login-captcha"
                title="换一张验证码"
                @click="loginVerify"
              >
                <img v-if="picPath" :src="picPath" alt="换一张验证码" />
                <span v-else>刷新验证码</span>
              </button>
            </el-form-item>
            <el-button class="login-submit" native-type="submit" type="primary">
              登录
            </el-button>
            <el-button v-if="isDev" class="login-init" @click="checkInit">
              前往初始化
            </el-button>
          </el-form>
        </main>
      </SignInBrandPanel>
      <nav class="login-links items-center gap-2 hidden md:flex" aria-label="框架资源">
        <a href="https://www.gin-vue-admin.com/" target="_blank" rel="noopener noreferrer">
          <img src="@/assets/docs.png" class="w-8 h-8" alt="文档" />
        </a>
        <a href="https://support.qq.com/product/371961" target="_blank" rel="noopener noreferrer">
          <img src="@/assets/kefu.png" class="w-8 h-8" alt="客服" />
        </a>
        <a href="https://github.com/flipped-aurora/gin-vue-admin" target="_blank" rel="noopener noreferrer">
          <img src="@/assets/github.png" class="w-8 h-8" alt="GitHub" />
        </a>
        <a href="https://space.bilibili.com/322210472" target="_blank" rel="noopener noreferrer">
          <img src="@/assets/video.png" class="w-8 h-8" alt="视频站" />
        </a>
      </nav>
    </div>
  </div>
</template>

<script setup>
  import { identityLoginURL } from '@/api/identity'
  import { captcha } from '@/api/user'
  import { checkDB } from '@/api/initdb'
  import { onMounted, reactive, ref } from 'vue'
  import { ElMessage } from 'element-plus'
  import { useRouter } from 'vue-router'
  import { useUserStore } from '@/pinia/modules/user'
  import { Lock, User } from '@element-plus/icons-vue'
  import SignInBrandPanel from '@/components/logo/sign-in-panel.vue'
  import { isDev } from '@/utils/env.js'

  defineOptions({
    name: 'Login'
  })

  const router = useRouter()
  const captchaRequiredLength = ref(6)
  // 验证函数
  const checkUsername = (rule, value, callback) => {
    if (value.length < 5) {
      return callback(new Error('请输入正确的用户名'))
    } else {
      callback()
    }
  }
  const checkPassword = (rule, value, callback) => {
    if (value.length < 6) {
      return callback(new Error('请输入正确的密码'))
    } else {
      callback()
    }
  }
  const checkCaptcha = (rule, value, callback) => {
    if (!loginFormData.openCaptcha) {
      return callback()
    }
    const sanitizedValue = (value || '').replace(/\s+/g, '')
    if (!sanitizedValue) {
      return callback(new Error('请输入验证码'))
    }
    if (!/^\d+$/.test(sanitizedValue)) {
      return callback(new Error('验证码须为数字'))
    }
    if (sanitizedValue.length < captchaRequiredLength.value) {
      return callback(
        new Error(`请输入至少${captchaRequiredLength.value}位数字验证码`)
      )
    }
    if (sanitizedValue !== value) {
      loginFormData.captcha = sanitizedValue
    }
    callback()
  }

  // 获取验证码
  const loginVerify = async () => {
    const ele = await captcha()
    captchaRequiredLength.value = Number(ele.data?.captchaLength) || 0
    picPath.value = ele.data?.picPath
    loginFormData.captchaId = ele.data?.captchaId
    loginFormData.openCaptcha = ele.data?.openCaptcha
  }

  // 登录相关操作
  const loginForm = ref(null)
  const picPath = ref('')
  const loginFormData = reactive({
    username: 'admin',
    password: '',
    captcha: '',
    captchaId: '',
    openCaptcha: false
  })
  const rules = reactive({
    username: [{ validator: checkUsername, trigger: 'blur' }],
    password: [{ validator: checkPassword, trigger: 'blur' }],
    captcha: [{ validator: checkCaptcha, trigger: 'blur' }]
  })

  const userStore = useUserStore()
  const loginMode = ref('loading')

  const prepareLogin = async () => {
    loginMode.value = 'loading'
    try {
      await userStore.InitializeIdentity()
    } catch {
      loginMode.value = 'unavailable'
      return
    }

    if (!userStore.identityMode) {
      loginMode.value = 'local'
      loginVerify().catch(() => {})
      return
    }
    if (!userStore.token) {
      try {
        window.location.replace(identityLoginURL())
      } catch {
        loginMode.value = 'unavailable'
      }
      return
    }
    try {
      await userStore.CompleteIdentityLogin()
    } catch {
      await router.replace({ name: 'IdentityCallback', query: { failed: '1' } })
    }
  }

  onMounted(prepareLogin)

  const login = async () => {
    return await userStore.LoginIn(loginFormData)
  }
  const submitForm = () => {
    loginForm.value.validate(async (v) => {
      if (!v) {
        // 未通过前端静态验证
        ElMessage({
          type: 'error',
          message: '请正确填写登录信息',
          showClose: true
        })
        return false
      }

      // 通过验证，请求登陆
      const flag = await login()

      // 登陆失败，刷新验证码
      if (!flag) {
        await loginVerify()
        return false
      }

      // 登陆成功
      return true
    })
  }

  // 跳转初始化
  const checkInit = async () => {
    const res = await checkDB()
    if (res.code === 0) {
      if (res.data?.needInit) {
        userStore.NeedInit()
        await router.push({ name: 'Init' })
      } else {
        ElMessage({
          type: 'info',
          message: '已配置数据库信息，无法初始化'
        })
      }
    }
  }
</script>

<style scoped>
  .login-scroll {
    height: 100%;
    height: 100dvh;
    overflow: auto;
  }

  .gva-login {
    min-height: 100%;
  }

  .gva-login-form {
    --gva-on-accent: #fff;
    --el-color-primary: var(--login-primary);
    --el-color-danger: var(--login-error);
  }

  .gva-login-subtitle {
    margin-bottom: var(--login-title-gap);
  }

  .gva-login-form .el-form-item {
    margin-bottom: var(--login-gap);
  }

  .gva-login-form .el-form-item:last-of-type {
    margin-bottom: var(--login-action-gap);
  }

  .gva-login-form .el-form-item.is-error:not(:last-of-type) {
    margin-bottom: max(24px, var(--login-gap));
  }

  .gva-login-form :deep(.el-form-item__label) {
    height: auto;
    margin-bottom: 10px;
    color: var(--login-label);
    font-size: 14px;
    line-height: 22px;
    font-weight: 500;
  }

  .gva-login-form :deep(.el-input) {
    --el-input-bg-color: var(--login-input);
    --el-input-border-color: var(--login-edge);
    --el-input-text-color: var(--login-ink);
    --el-input-placeholder-color: var(--login-hint);
    --el-input-icon-color: var(--login-icon);
    --el-input-border-radius: 7px;
    height: 48px;
  }

  .gva-login-form :deep(.el-input__icon) {
    font-size: 18px;
  }

  .login-captcha {
    height: 48px;
    width: 33%;
    border-radius: 7px;
    overflow: hidden;
    background: var(--login-track);
    color: var(--login-link);
    cursor: pointer;
  }

  .login-captcha img {
    width: 100%;
    height: 100%;
  }

  .login-submit.el-button {
    --el-button-bg-color: var(--login-primary);
    --el-button-border-color: var(--login-primary);
    --el-button-hover-bg-color: var(--login-hover);
    --el-button-hover-border-color: var(--login-hover);
    --el-button-active-bg-color: var(--login-hover);
    --el-button-active-border-color: var(--login-hover);
    width: 100%;
    height: 48px;
    border-radius: 7px;
    font-size: 16px;
    font-weight: 600 !important;
    letter-spacing: 3px;
  }

  .login-init.el-button {
    width: 100%;
    margin: 12px 0 0;
  }

  .login-links {
    position: absolute;
    bottom: 12px;
    align-self: center;
    padding: 8px 12px;
    border-radius: 8px;
    background: color-mix(in srgb, var(--login-bg) 90%, transparent);
  }

  .dark .login-links img {
    filter: brightness(0) invert(85%);
  }

  @media (max-width: 750px) and (max-height: 600px) {
    .gva-login-content { padding-bottom: 12px; }
    .gva-login::before { height: max(120px, 22svh); }
  }
</style>
