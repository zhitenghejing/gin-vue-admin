<template>
  <el-dialog
    v-model="dialogVisible"
    width="min(480px, calc(100vw - 24px))"
    class="overlay"
    :show-close="false"
  >
    <template #header>
      <input
        v-model="searchInput"
        class="quick-input"
        aria-label="搜索快捷操作"
        placeholder="请输入你需要快捷到达的功能"
      />
    </template>

    <div v-for="(option, index) in options" :key="index">
      <div v-if="option.children.length" class="quick-title">
        {{ option.label }}
      </div>
      <button
        v-for="(item, key) in option.children"
        :key="index + '-' + key"
        type="button"
        class="quick-item"
        @click="item.func"
      >
        {{ item.label }}
      </button>
    </div>

    <template #footer>
      <span class="dialog-footer">
        <el-button @click="close">关闭</el-button>
      </span>
    </template>
  </el-dialog>
</template>

<script setup>
  import { reactive, ref, watch } from 'vue'
  import { useRoute, useRouter } from 'vue-router'
  import { useRouterStore } from '@/pinia/modules/router'
  import { useAppStore, useUserStore } from '@/pinia'
  defineOptions({
    name: 'CommandMenu'
  })
  const appStore = useAppStore()
  const userStore = useUserStore()

  const router = useRouter()
  const route = useRoute()
  const routerStore = useRouterStore()
  const dialogVisible = ref(false)
  const searchInput = ref('')
  const options = reactive([])
  const deepMenus = (menus) => {
    const arr = []
    menus?.forEach((menu) => {
      if (menu.children && menu.children.length > 0) {
        arr.push(...deepMenus(menu.children))
      } else {
        if (
          menu.meta.title &&
          menu.meta.title.indexOf(searchInput.value) > -1
        ) {
          arr.push({
            label: menu.meta.title,
            func: () => changeRouter(menu)
          })
        }
      }
    })
    return arr
  }

  const addQuickMenu = () => {
    const option = {
      label: '跳转',
      children: []
    }
    const menus = deepMenus(routerStore.asyncRouters[0]?.children || [])
    option.children.push(...menus)
    options.push(option)
  }

  const addQuickOption = () => {
    const option = {
      label: '操作',
      children: []
    }
    const quickArr = [
      {
        label: '亮色主题',
        func: () => changeMode(false)
      },
      {
        label: '暗色主题',
        func: () => changeMode(true)
      },
      {
        label: '退出登录',
        func: () => userStore.LoginOut()
      }
    ]
    option.children.push(
      ...quickArr.filter((item) => item.label.indexOf(searchInput.value) > -1)
    )
    options.push(option)
  }

  addQuickMenu()
  addQuickOption()

  const open = () => {
    dialogVisible.value = true
  }

  const changeRouter = (e) => {
    const index = e.name
    const query = {}
    const params = {}
    routerStore.routeMap[index]?.parameters &&
      routerStore.routeMap[index]?.parameters.forEach((item) => {
        if (item.type === 'query') {
          query[item.key] = item.value
        } else {
          params[item.key] = item.value
        }
      })
    if (index === route.name) return
    if (e.name.indexOf('http://') > -1 || e.name.indexOf('https://') > -1) {
      window.open(e.name)
    } else {
      router.push({ name: index, query, params })
    }
    dialogVisible.value = false
  }

  const changeMode = (darkMode) => {
    appStore.toggleTheme(darkMode)
  }

  const close = () => {
    dialogVisible.value = false
  }

  defineExpose({ open })

  watch(searchInput, () => {
    options.length = 0
    addQuickMenu()
    addQuickOption()
  })
</script>

<style lang="scss">
  .gva-console-theme .overlay {
    border-radius: var(--gva-radius);
    .el-dialog__header {
      padding: 0 !important;
      margin-right: 0 !important;
    }
    .el-dialog__body {
      padding: 12px !important;
      height: 50vh;
      overflow: auto !important;
    }
    .quick-title {
      margin-top: 8px;
      font-size: 12px;
      font-weight: 600;
      color: var(--gva-text-muted);
    }
    .quick-input {
      background: var(--gva-surface-raised);
      color: var(--gva-text);
      border-radius: var(--gva-radius) var(--gva-radius) 0 0;
      border: none;
      padding: 12px 16px;
      box-sizing: border-box;
      width: 100%;
      font-size: 16px;
      border-bottom: 1px solid var(--gva-border);
    }
    .quick-item {
      font-size: 14px;
      padding: 8px;
      margin: 4px 0;
      display: block;
      width: 100%;
      border: 0;
      border-radius: var(--gva-radius);
      color: var(--gva-text);
      background: transparent;
      text-align: start;
      &:hover {
        background: var(--gva-active-bg);
        color: var(--gva-active-text);
        cursor: pointer;
      }
    }
  }
</style>
