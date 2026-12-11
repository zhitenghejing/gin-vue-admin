<template>
  <div>
    <el-table v-loading="loading" :data="tableData" :empty-text="unavailable ? '暂时无法获取插件列表' : '暂无数据'" stripe style="width: 100%">
      <el-table-column prop="name" label="插件标题" show-overflow-tooltip width="200">
        <template #default="{ row }">
          <a
            class="dashboard-plugin-link"
            :href="`https://plugin.gin-vue-admin.com/details/${row.ID}`"
            target="_blank"
          >{{ row.name }}</a>
        </template>
      </el-table-column>
      <el-table-column prop="resume" label="简介" show-overflow-tooltip></el-table-column>
      <el-table-column prop="money" label="价格" width="100">
        <template #default="{ row }">
          <span v-if="row.money === 0">免费</span>
          <span v-else>￥{{ row.money }}</span>
        </template>
      </el-table-column>
    </el-table>
     <div class="gva-pagination">
      <el-pagination
        :current-page="page"
        :page-size="pageSize"
        :page-sizes="[5, 10, 20]"
        :total="total"
        layout="total, prev, pager, next"
        size="small"
        @current-change="handleCurrentChange"
        @size-change="handleSizeChange"
      />
    </div>
  </div>
</template>

<script setup>
  import { getShopPluginList } from '@/api/plugin/api'
  import { ref } from 'vue'

  const tableData = ref([])
  const loading = ref(false)
  const unavailable = ref(false)
  const page = ref(1)
  const pageSize = ref(5)
  const total = ref(0)

  const handleCurrentChange = (val) => {
    page.value = val
    getTableData()
  }
  const handleSizeChange = (val) => {
    pageSize.value = val
    getTableData()
  }

  const getTableData = async () => {
    loading.value = true
    unavailable.value = false
    try {
      const res = await getShopPluginList({ page: page.value, pageSize: pageSize.value, updatedAt: 1 })
      if (res.code !== 0) {
        unavailable.value = true
        return
      }
      tableData.value = res.data.list || []
      total.value = res.data.total || 0
    } catch {
      unavailable.value = true
    } finally {
      loading.value = false
    }
  }

  getTableData()
</script>

<style scoped>
.dashboard-plugin-link {
  color: var(--gva-link);
  text-decoration: underline;
  text-underline-offset: 2px;
}
</style>
