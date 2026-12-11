<template>
  <section class="identity-welcome">
    <h1>欢迎，{{ userStore.userInfo.nickName || userStore.userInfo.userName }}</h1>
    <el-alert type="info" :closable="false" title="账号已开通，业务功能将在管理员授权后开放。" />
    <div class="identity-welcome-profile">
      <h2>个人信息</h2>
      <el-descriptions :column="1" border>
        <el-descriptions-item label="账号">{{ userStore.userInfo.userName }}</el-descriptions-item>
        <el-descriptions-item label="姓名">{{ userStore.userInfo.nickName }}</el-descriptions-item>
        <el-descriptions-item label="邮箱">{{ userStore.userInfo.email || '未设置' }}</el-descriptions-item>
        <el-descriptions-item label="当前角色">{{ userStore.userInfo.authority?.authorityName }}</el-descriptions-item>
      </el-descriptions>
      <el-link type="primary" :href="userStore.identityAccountURL" target="_blank" rel="noopener noreferrer">前往账号设置</el-link>
    </div>
  </section>
</template>

<script setup>
import { useUserStore } from '@/pinia/modules/user'
defineOptions({ name: 'IdentityWelcome' })
const userStore = useUserStore()
</script>

<style scoped>
  .identity-welcome {
    display: grid;
    gap: var(--gva-content-gap, 16px);
    max-width: 720px;
    color: var(--gva-text, var(--el-text-color-primary));
  }

  .identity-welcome h1,
  .identity-welcome h2 {
    margin: 0;
    font-weight: 600;
    line-height: 1.45;
  }

  .identity-welcome h1 {
    font-size: 18px;
    overflow-wrap: anywhere;
  }

  .identity-welcome h2 {
    font-size: 16px;
  }

  .identity-welcome-profile {
    display: grid;
    justify-items: start;
    gap: 12px;
    padding: var(--gva-content-gap, 16px);
    border: 1px solid var(--gva-border, var(--el-border-color));
    border-radius: var(--gva-radius, 8px);
    background: var(--gva-surface, var(--el-bg-color));
  }

  .identity-welcome-profile .el-descriptions {
    width: 100%;
    overflow-wrap: anywhere;
  }
</style>
