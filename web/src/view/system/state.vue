<template>
  <div>
    <el-row :gutter="15" class="py-1">
      <el-col :xs="24" :sm="12">
        <el-card v-if="state.os" class="state-card" shadow="never">
          <template #header>
            <div>Runtime</div>
          </template>
          <div>
            <el-row :gutter="10">
              <el-col :span="12">os:</el-col>
              <el-col :span="12">{{ state.os.goos }}</el-col>
            </el-row>
            <el-row :gutter="10">
              <el-col :span="12">cpu nums:</el-col>
              <el-col :span="12">{{ state.os.numCpu }}</el-col>
            </el-row>
            <el-row :gutter="10">
              <el-col :span="12">compiler:</el-col>
              <el-col :span="12">{{ state.os.compiler }}</el-col>
            </el-row>
            <el-row :gutter="10">
              <el-col :span="12">go version:</el-col>
              <el-col :span="12">{{ state.os.goVersion }}</el-col>
            </el-row>
            <el-row :gutter="10">
              <el-col :span="12">goroutine nums:</el-col>
              <el-col :span="12">{{ state.os.numGoroutine }}</el-col>
            </el-row>
          </div>
        </el-card>
      </el-col>
      <el-col :xs="24" :sm="12">
        <el-card
          v-if="state.disk"
          class="state-card"
          shadow="never"
          :body-style="{ height: '180px', 'overflow-y': 'scroll' }"
        >
          <template #header>
            <div>Disk</div>
          </template>
          <div>
            <el-row
              v-for="(item, index) in state.disk"
              :key="index"
              :gutter="10"
              style="margin-bottom: 2rem"
            >
              <el-col :span="12">
                <el-row :gutter="10">
                  <el-col :span="12">MountPoint</el-col>
                  <el-col :span="12">{{ item.mountPoint }}</el-col>
                </el-row>
                <el-row :gutter="10">
                  <el-col :span="12">total (MB)</el-col>
                  <el-col :span="12">{{ item.totalMb }}</el-col>
                </el-row>
                <el-row :gutter="10">
                  <el-col :span="12">used (MB)</el-col>
                  <el-col :span="12">{{ item.usedMb }}</el-col>
                </el-row>
                <el-row :gutter="10">
                  <el-col :span="12">total (GB)</el-col>
                  <el-col :span="12">{{ item.totalGb }}</el-col>
                </el-row>
                <el-row :gutter="10">
                  <el-col :span="12">used (GB)</el-col>
                  <el-col :span="12">{{ item.usedGb }}</el-col>
                </el-row>
              </el-col>
              <el-col :span="12">
                <el-progress
                  type="dashboard"
                  :percentage="item.usedPercent"
                  :color="colors"
                />
              </el-col>
            </el-row>
          </div>
        </el-card>
      </el-col>
    </el-row>
    <el-row :gutter="15" class="py-1">
      <el-col :xs="24" :sm="12">
        <el-card
          v-if="state.cpu"
          class="state-card"
          shadow="never"
          :body-style="{ height: '180px', 'overflow-y': 'scroll' }"
        >
          <template #header>
            <div>CPU</div>
          </template>
          <div>
            <el-row :gutter="10">
              <el-col :span="12">physical number of cores:</el-col>
              <el-col :span="12">{{ state.cpu.cores }}</el-col>
            </el-row>
            <el-row
              v-for="(item, index) in state.cpu.cpus"
              :key="index"
              :gutter="10"
            >
              <el-col :span="12">core {{ index }}:</el-col>
              <el-col :span="12">
                <el-progress
                  type="line"
                  :percentage="+item.toFixed(0)"
                  :color="colors"
                />
              </el-col>
            </el-row>
          </div>
        </el-card>
      </el-col>
      <el-col :xs="24" :sm="12">
        <el-card v-if="state.ram" class="state-card" shadow="never">
          <template #header>
            <div>Ram</div>
          </template>
          <div>
            <el-row :gutter="10">
              <el-col :span="12">
                <el-row :gutter="10">
                  <el-col :span="12">total (MB)</el-col>
                  <el-col :span="12">{{ state.ram.totalMb }}</el-col>
                </el-row>
                <el-row :gutter="10">
                  <el-col :span="12">used (MB)</el-col>
                  <el-col :span="12">{{ state.ram.usedMb }}</el-col>
                </el-row>
                <el-row :gutter="10">
                  <el-col :span="12">total (GB)</el-col>
                  <el-col :span="12">{{ state.ram.totalMb / 1024 }}</el-col>
                </el-row>
                <el-row :gutter="10">
                  <el-col :span="12">used (GB)</el-col>
                  <el-col :span="12">{{
                    (state.ram.usedMb / 1024).toFixed(2)
                  }}</el-col>
                </el-row>
              </el-col>
              <el-col :span="12">
                <el-progress
                  type="dashboard"
                  :percentage="state.ram.usedPercent"
                  :color="colors"
                />
              </el-col>
            </el-row>
          </div>
        </el-card>
      </el-col>
    </el-row>
  </div>
</template>
<script setup>
  import { getSystemState } from '@/api/system'
  import { onUnmounted, ref } from 'vue'

  defineOptions({
    name: 'State'
  })

  const timer = ref(null)
  const state = ref({})
  const colors = [
    { color: 'var(--gva-success)', percentage: 20 },
    { color: 'var(--gva-warning)', percentage: 40 },
    { color: 'var(--gva-danger)', percentage: 80 }
  ]

  const reload = async () => {
    const { data } = await getSystemState()
    state.value = data.server
  }

  reload()
  timer.value = setInterval(() => {
    reload()
  }, 1000 * 10)

  onUnmounted(() => {
    clearInterval(timer.value)
    timer.value = null
  })
</script>

<style scoped>
  .state-card {
    min-height: 250px;
    margin-bottom: var(--gva-content-gap);
    color: var(--gva-text);
    font-variant-numeric: tabular-nums;
  }

  .state-card :deep(.el-card__header) {
    font-size: 16px;
    font-weight: 600;
  }
</style>
