<template>
  <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
    <button
      v-for="item in shortcuts"
      :key="item.path"
      class="shortcut-link flex items-center gap-2"
      type="button"
      @click="toPath(item)"
    >
      <span class="shortcut-icon">
        <el-icon><component :is="item.icon" /></el-icon>
      </span>
      <span class="min-w-0">{{ item.title }}</span>
    </button>
    <el-empty v-if="shortcuts.length === 0" description="暂无可用快捷功能" />
  </div>
</template>

<script setup>
  import {
    Menu,
    Link,
    User,
    Service,
    Files,
    Memo
  } from '@element-plus/icons-vue'
  import { useRouter } from 'vue-router'
  import { computed } from 'vue'
  import { useRouterStore } from '@/pinia/modules/router'
  import { authorizedShortcuts } from '@/utils/authorized-shortcuts'

  const router = useRouter()
  const routerStore = useRouterStore()

  const toPath = (item) => {
    if (shortcuts.value.some((entry) => entry.path === item.path)) router.push({ name: item.path })
  }

  const candidates = [
    { icon: Menu, title: '菜单管理', path: 'menu' },
    { icon: Link, title: 'API管理', path: 'api' },
    { icon: Service, title: '角色管理', path: 'authority' },
    { icon: User, title: '用户管理', path: 'user' },
    { icon: Files, title: '自动化包', path: 'autoPkg' },
    { icon: Memo, title: '自动代码', path: 'autoCode' }
  ]
  const shortcuts = computed(() => authorizedShortcuts(candidates, routerStore.asyncRouters[0]?.children))
</script>

<style scoped>
.shortcut-link {
  min-height: 36px;
  padding: 5px 8px;
  border: 1px solid var(--gva-border);
  border-radius: var(--gva-radius);
  background: var(--gva-surface);
  color: var(--gva-text);
  text-align: left;
  cursor: pointer;
}

.shortcut-link:hover {
  background: var(--gva-fill-hover);
}

.shortcut-link:focus-visible {
  outline: 2px solid var(--gva-accent);
  outline-offset: 2px;
}

.shortcut-icon {
  display: grid;
  place-items: center;
  flex: 0 0 24px;
  min-height: 24px;
  border-radius: 6px;
  background: var(--gva-active-bg);
  color: var(--gva-active-text);
}

@media (pointer: coarse) {
  .shortcut-link {
    min-height: 44px;
  }
}
</style>
