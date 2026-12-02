<template>
  <div class="gva-table-box">
    <h1 class="text-2xl mb-4">欢迎，{{ userStore.userInfo.nickName || userStore.userInfo.userName }}</h1>
    <el-alert type="info" :closable="false" class="mb-6" title="账号已开通，业务功能将在管理员授权后开放。" />
    <el-descriptions title="个人信息" :column="1" border>
      <el-descriptions-item label="账号">{{ userStore.userInfo.userName }}</el-descriptions-item>
      <el-descriptions-item label="姓名">{{ userStore.userInfo.nickName }}</el-descriptions-item>
      <el-descriptions-item label="邮箱">{{ userStore.userInfo.email || '未设置' }}</el-descriptions-item>
      <el-descriptions-item label="当前角色">{{ userStore.userInfo.authority?.authorityName }}</el-descriptions-item>
    </el-descriptions>
    <el-link class="mt-6" type="primary" :href="userStore.identityAccountURL" target="_blank" rel="noopener noreferrer">前往账号设置</el-link>
  </div>
</template>

<script setup>
import { useUserStore } from '@/pinia/modules/user'
defineOptions({ name: 'IdentityWelcome' })
const userStore = useUserStore()
</script>
