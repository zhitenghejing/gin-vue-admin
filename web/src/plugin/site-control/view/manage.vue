<template>
  <DelegatedManage v-if="data?.delegated" :initial="data" />
  <OperatorManage v-else-if="data" />
</template>

<script setup>
import { defineAsyncComponent, onMounted, ref } from 'vue'
import { getSiteControl } from '../api/site-control.js'

defineOptions({ name: 'SiteControlManage' })

const OperatorManage = defineAsyncComponent(() => import('./operator-manage.vue'))
const DelegatedManage = defineAsyncComponent(() => import('./delegated-manage.vue'))
const data = ref(null)
onMounted(async () => {
  const result = await getSiteControl()
  if (result.code === 0) data.value = result.data
})
</script>
