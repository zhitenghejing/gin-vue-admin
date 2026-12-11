<template>
  <header class="gva-shell-header">
    <div class="gva-shell-header-start">
      <button
        v-if="isMobile"
        type="button"
        class="gva-shell-control"
        aria-label="打开控制台导航"
        :aria-expanded="navigationOpen"
        @click="$emit('open-navigation')"
      >
        <el-icon><Menu /></el-icon>
      </button>
      <button
        type="button"
        class="gva-shell-brand"
        :aria-label="`${CONSOLE_NAME}首页`"
        @click="router.push({ path: '/' })"
      >
        <Logo :size="1.625" />
        <span v-if="!isMobile">{{ CONSOLE_NAME }}</span>
      </button>

      <el-breadcrumb
        v-show="!isMobile"
        v-if="config.side_mode !== 'head' && config.side_mode !== 'combination'"
        class="gva-shell-breadcrumb"
      >
        <el-breadcrumb-item
          v-for="item in matched.slice(1, matched.length)"
          :key="item.path"
        >
          {{ fmtTitle(item.meta.title, route) }}
        </el-breadcrumb-item>
      </el-breadcrumb>
      <gva-aside
        v-if="config.side_mode === 'head' && !isMobile"
        class="gva-shell-header-menu"
      />
      <gva-aside
        v-if="config.side_mode === 'combination' && !isMobile"
        mode="head"
        class="gva-shell-header-menu"
      />
    </div>

    <div class="gva-shell-actions">
      <tools />
      <el-dropdown trigger="click">
        <button type="button" class="gva-shell-control gva-shell-user" aria-label="账户菜单">
          <CustomPic />
          <span v-if="!isMobile" class="gva-shell-user-name">{{ userStore.userInfo.nickName }}</span>
          <el-icon v-if="!isMobile"><ArrowDown /></el-icon>
        </button>
        <template #dropdown>
          <el-dropdown-menu>
            <el-dropdown-item>
              <span class="font-bold">
                当前角色：{{ userStore.userInfo.authority?.authorityName }}
              </span>
            </el-dropdown-item>
            <template v-if="userStore.userInfo.authorities">
              <el-dropdown-item
                v-for="item in userStore.userInfo.authorities.filter(
                  (i) => i.authorityId !== userStore.userInfo.authorityId
                )"
                :key="item.authorityId"
                @click="changeUserAuth(item.authorityId)"
              >
                <span> 切换为：{{ item.authorityName }} </span>
              </el-dropdown-item>
            </template>
            <el-dropdown-item icon="avatar" @click="toPerson">
              个人信息
            </el-dropdown-item>
            <el-dropdown-item icon="reading-lamp" @click="userStore.LoginOut">
              登 出
            </el-dropdown-item>
          </el-dropdown-menu>
        </template>
      </el-dropdown>
    </div>
  </header>
</template>

<script setup>
  import tools from './tools.vue'
  import CustomPic from '@/components/customPic/index.vue'
  import { useUserStore } from '@/pinia/modules/user'
  import { useRoute, useRouter } from 'vue-router'
  import { useAppStore } from '@/pinia'
  import { storeToRefs } from 'pinia'
  import { computed } from 'vue'
  import { setUserAuthority } from '@/api/user'
  import { fmtTitle } from '@/utils/fmtRouterTitle'
  import gvaAside from '@/view/layout/aside/index.vue'
  import Logo from '@/components/logo/index.vue'
  import { CONSOLE_NAME } from '@/core/console-brand'
  import { ArrowDown, Menu } from '@element-plus/icons-vue'

  defineProps({ navigationOpen: Boolean })
  defineEmits(['open-navigation'])
  const userStore = useUserStore()
  const router = useRouter()
  const route = useRoute()
  const appStore = useAppStore()
  const { device, config } = storeToRefs(appStore)
  const isMobile = computed(() => {
    return device.value === 'mobile'
  })
  const toPerson = () => {
    const name = router.hasRoute('person') ? 'person' : userStore.userInfo.authority?.defaultRouter
    if (name && router.hasRoute(name)) router.push({ name })
  }
  const matched = computed(() => route.meta.matched || [])

  const changeUserAuth = async (id) => {
    const res = await setUserAuthority({
      authorityId: id
    })
    if (res.code === 0) {
      window.sessionStorage.setItem('needCloseAll', 'true')
      window.sessionStorage.setItem('needToHome', 'true')
      window.location.reload()
    }
  }
</script>
