<template>
  <div class="flex flex-col items-center justify-center h-screen gap-4">
    <p>{{ failed ? '统一登录未完成，请返回登录页重试' : '正在完成统一登录…' }}</p>
    <el-button v-if="failed" type="primary" @click="router.replace({ name: 'Login' })">返回登录</el-button>
  </div>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useUserStore } from '@/pinia/modules/user'

defineOptions({ name: 'IdentityCallback' })
const router = useRouter()
const route = useRoute()
const userStore = useUserStore()
const failed = ref(route.query.failed === '1')
onMounted(async () => {
  if (failed.value) return
  try {
    await userStore.CompleteIdentityLogin()
  } catch {
    failed.value = true
  }
})
</script>
