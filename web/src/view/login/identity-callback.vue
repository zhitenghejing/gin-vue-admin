<template>
  <div class="flex flex-col items-center justify-center h-screen gap-4">
    <p>{{ statusMessage }}</p>
    <el-button v-if="idle" type="primary" @click="signInAgain">重新登录</el-button>
    <div v-else-if="failed" class="flex gap-2">
      <el-button v-if="route.query.reason !== 'logout'" @click="router.replace({ name: 'Login' })">返回登录</el-button>
      <el-button type="primary" @click="switchAccount">退出统一登录并切换账号</el-button>
    </div>
  </div>
</template>

<script setup>
import { computed, onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useUserStore } from '@/pinia/modules/user'
import { identityLoginURL, identitySwitchAccountURL } from '@/api/identity'

defineOptions({ name: 'IdentityCallback' })
const router = useRouter()
const route = useRoute()
const userStore = useUserStore()
const failed = ref(route.query.failed === '1')
const idle = computed(() => failed.value && route.query.reason === 'idle')
const signInAgain = () => window.location.replace(identityLoginURL() + '?reauth=1')
const statusMessage = computed(() => {
  if (idle.value) return '登录已超时，请重新登录'
  if (!failed.value) return '正在完成统一登录…'
  if (route.query.reason === 'logout') return '统一退出未完成，请重试退出或切换账号'
  return route.query.reason === 'unavailable'
    ? '统一身份服务暂不可用，请稍后重试'
    : '统一登录未完成，请返回登录页重试'
})
const switchAccount = () => window.location.assign(identitySwitchAccountURL())
onMounted(async () => {
  if (failed.value) return
  try {
    await userStore.CompleteIdentityLogin()
  } catch {
    failed.value = true
  }
})
</script>
