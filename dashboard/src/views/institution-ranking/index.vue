<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  services,
  type rankingv1_InstitutionPoint,
  type seasonv1_Season,
} from '../../services'
import PageHeader from '../../components/PageHeader.vue'
import { formatTime } from '../../utils/format'

const seasons = ref<seasonv1_Season[]>([])
const seasonId = ref<string | undefined>()
const rows = ref<rankingv1_InstitutionPoint[]>([])
const loading = ref(false)

async function load() {
  if (!seasonId.value) {
    rows.value = []
    return
  }
  loading.value = true
  try {
    const res = await services.ranking.ListInstitutionPoints({ seasonId: seasonId.value })
    rows.value = res.institutions ?? []
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  const res = await services.season.ListSeasons({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'start_date desc' })
  seasons.value = res.seasons ?? []
  if (seasons.value.length) {
    seasonId.value = seasons.value.find((s) => s.status === 'active')?.id || seasons.value[0].id
    await load()
  }
})

const columns = [
  { title: '排名', dataIndex: 'rank', key: 'rank', width: 80 },
  { title: '机构名称', dataIndex: 'institutionName', key: 'institutionName' },
  { title: '年度总积分', dataIndex: 'totalPoints', key: 'totalPoints', width: 130 },
  { title: '上榜选手数', dataIndex: 'playerCount', key: 'playerCount', width: 130 },
  { title: '计算时间', dataIndex: 'computedAt', key: 'computedAt', width: 160 },
]
</script>

<template>
  <div>
    <PageHeader title="机构年度榜" subtitle="查看赛季机构积分排名快照。" />

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="seasonId" show-search option-filter-prop="label" placeholder="赛季" style="width: 220px" :options="seasons.map((s) => ({ label: s.name, value: s.id }))" @change="load" />
          <a-button type="primary" :loading="loading" @click="load">查询</a-button>
        </div>
        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'rank'">{{ record.rank ?? '-' }}</template>
            <template v-else-if="column.key === 'computedAt'">{{ formatTime(record.computedAt) }}</template>
          </template>
        </a-table>
      </a-card>
    </div>
  </div>
</template>
