<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import dayjs from 'dayjs'
import { services, type Admin } from '../../services'

const loading = ref(false)
const admins = ref<Admin[]>([])
const capped = ref(false)

async function load() {
  loading.value = true
  try {
    const result = await services.admin.ListAdmins({
      pageSize: 100,
      pageToken: undefined,
      filter: undefined,
      orderBy: 'created_at desc',
    })
    admins.value = result.admins ?? []
    capped.value = Boolean(result.nextPageToken)
  } finally {
    loading.value = false
  }
}

onMounted(load)

const activeCount = computed(() => admins.value.filter((item) => item.status === 'ACTIVE').length)
const inactiveCount = computed(() => admins.value.filter((item) => item.status === 'INACTIVE').length)
const recentCount = computed(() => admins.value.filter((item) => item.createdAt && dayjs(item.createdAt).isAfter(dayjs().subtract(7, 'day'))).length)
const formatCount = (value: number) => (capped.value ? `${value}+` : `${value}`)

const columns = [
  { title: '姓名', dataIndex: 'name', key: 'name' },
  { title: '邮箱', dataIndex: 'email', key: 'email' },
  { title: '状态', dataIndex: 'status', key: 'status' },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt' },
]
</script>

<template>
  <div class="overview-page">
    <div class="page-header">
      <h2>概览</h2>
    </div>
    <a-row :gutter="[16, 16]">
      <a-col :xs="24" :sm="12" :xl="6">
        <a-card :loading="loading"><a-statistic title="管理员总数" :value="formatCount(admins.length)" /></a-card>
      </a-col>
      <a-col :xs="24" :sm="12" :xl="6">
        <a-card :loading="loading"><a-statistic title="启用" :value="formatCount(activeCount)" /></a-card>
      </a-col>
      <a-col :xs="24" :sm="12" :xl="6">
        <a-card :loading="loading"><a-statistic title="停用" :value="formatCount(inactiveCount)" /></a-card>
      </a-col>
      <a-col :xs="24" :sm="12" :xl="6">
        <a-card :loading="loading"><a-statistic title="最近 7 天" :value="formatCount(recentCount)" /></a-card>
      </a-col>
    </a-row>
    <p class="scope">
      {{ capped ? '当前统计基于最近 100 条数据，数字可能是下界。' : `当前统计覆盖全部 ${admins.length} 条数据。` }}
    </p>
    <a-card title="最近管理员" :loading="loading">
      <template #extra><RouterLink to="/admins">查看全部</RouterLink></template>
      <a-table :columns="columns" :data-source="admins.slice(0, 5)" row-key="id" :pagination="false" />
    </a-card>
  </div>
</template>

<style scoped>
.overview-page { min-height: 100%; }
.page-header { min-height: 64px; display: flex; align-items: center; }
.page-header h2 { margin: 0; font-size: 20px; font-weight: 600; }
.scope { color: #6f7273; font-size: 12px; margin: 12px 0 16px; }
:deep(.ant-card) { border: 1px solid #eaeaea; border-radius: 8px; }
</style>
