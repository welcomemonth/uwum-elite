<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import {
  services,
  type rankingv1_Board,
  type rankingv1_PlayerPointView,
  type seasonv1_Season,
} from '../../services'
import { useAuthStore } from '../../stores/auth'
import PageHeader from '../../components/PageHeader.vue'
import { formatTime } from '../../utils/format'
import {
  DANCE_TYPE_LABELS,
  GROUP_LEVELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const seasons = ref<seasonv1_Season[]>([])
const seasonId = ref<string | undefined>()
const level = ref<string | undefined>()
const danceType = ref<string | undefined>()
const boards = ref<rankingv1_Board[]>([])
const loading = ref(false)

async function loadBoards() {
  loading.value = true
  try {
    const res = await services.ranking.ListBoards({
      seasonId: seasonId.value,
      level: level.value,
      danceType: danceType.value,
      status: undefined,
    })
    boards.value = res.boards ?? []
  } finally {
    loading.value = false
  }
}

async function loadSeasons() {
  const res = await services.season.ListSeasons({
    pageSize: 100,
    pageToken: undefined,
    filter: undefined,
    orderBy: 'start_date desc',
  })
  seasons.value = res.seasons ?? []
  if (!seasonId.value && seasons.value.length) {
    seasonId.value = seasons.value.find((s) => s.status === 'active')?.id || seasons.value[0].id
  }
}

onMounted(async () => {
  await loadSeasons()
  await loadBoards()
})

const seasonName = (id?: string) => seasons.value.find((s) => s.id === id)?.name || id || '-'

const columns = [
  { title: '赛季', dataIndex: 'seasonId', key: 'seasonId' },
  { title: '组别', dataIndex: 'level', key: 'level', width: 90 },
  { title: '舞种', dataIndex: 'danceType', key: 'danceType', width: 130 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '发布时间', dataIndex: 'publishedAt', key: 'publishedAt', width: 150 },
  { title: '操作', key: 'action', width: 220 },
]

const createOpen = ref(false)
const createForm = reactive({
  seasonId: undefined as string | undefined,
  level: 'U11',
  danceType: 'classical',
})

function openCreate() {
  createForm.seasonId = seasonId.value
  createForm.level = 'U11'
  createForm.danceType = 'classical'
  createOpen.value = true
}

async function createBoard() {
  if (!createForm.seasonId) {
    message.warning('请选择赛季')
    return
  }
  await services.ranking.CreateBoard({
    seasonId: createForm.seasonId,
    level: createForm.level,
    danceType: createForm.danceType,
  })
  message.success('榜单已创建')
  createOpen.value = false
  await loadBoards()
}

function publish(record: rankingv1_Board) {
  if (!record.id) return
  Modal.confirm({
    title: '发布榜单',
    content: `发布 ${labelOf(DANCE_TYPE_LABELS, record.danceType)} ${record.level} 榜单后小程序端即时更新，是否继续？`,
    okText: '发布',
    cancelText: '取消',
    onOk: async () => {
      await services.ranking.PublishBoard({ id: record.id as string })
      message.success('已发布')
      await loadBoards()
    },
  })
}

// 榜单积分
const pointsOpen = ref(false)
const pointsBoard = ref<rankingv1_Board | undefined>()
const points = ref<rankingv1_PlayerPointView[]>([])
const pointsLoading = ref(false)
const includeHidden = ref(false)

async function openPoints(record: rankingv1_Board) {
  pointsBoard.value = record
  pointsOpen.value = true
  await loadPoints()
}

async function loadPoints() {
  if (!pointsBoard.value?.id) return
  pointsLoading.value = true
  try {
    const res = await services.ranking.ListBoardPoints({
      boardId: pointsBoard.value.id,
      includeHidden: includeHidden.value,
    })
    points.value = res.points ?? []
  } finally {
    pointsLoading.value = false
  }
}

const pointColumns = [
  { title: '排名', key: 'rank', width: 70 },
  { title: '选手', dataIndex: 'playerName', key: 'playerName' },
  { title: '编号', dataIndex: 'playerNo', key: 'playerNo', width: 100 },
  { title: '展示名', dataIndex: 'displayName', key: 'displayName', width: 120 },
  { title: '总积分', dataIndex: 'totalPoints', key: 'totalPoints', width: 90 },
  { title: '状态', dataIndex: 'hidden', key: 'hidden', width: 80 },
  { title: '计算时间', dataIndex: 'computedAt', key: 'computedAt', width: 150 },
  { title: '操作', key: 'action', width: 110 },
]

const visibilityOpen = ref(false)
const visibilityForm = reactive({ id: '', displayName: '', hidden: false })

function openVisibility(record: rankingv1_PlayerPointView) {
  if (!record.id) return
  visibilityForm.id = record.id
  visibilityForm.displayName = record.displayName || ''
  visibilityForm.hidden = Boolean(record.hidden)
  visibilityOpen.value = true
}

async function saveVisibility() {
  await services.ranking.UpdatePointVisibility({
    id: visibilityForm.id,
    displayName: visibilityForm.displayName.trim(),
    hidden: visibilityForm.hidden,
  })
  message.success('已更新')
  visibilityOpen.value = false
  await loadPoints()
}
</script>

<template>
  <div>
    <PageHeader title="积分与榜单" subtitle="创建并发布赛季榜单，查看积分排名与展示设置。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建榜单
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="seasonId" show-search option-filter-prop="label" placeholder="赛季" style="width: 200px" :options="seasons.map((s) => ({ label: s.name, value: s.id }))" />
          <a-select v-model:value="level" allow-clear placeholder="组别" style="width: 110px" :options="GROUP_LEVELS.map((v) => ({ label: v, value: v }))" />
          <a-select v-model:value="danceType" allow-clear placeholder="舞种" style="width: 130px" :options="toOptions(DANCE_TYPE_LABELS)" />
          <a-button type="primary" :loading="loading" @click="loadBoards">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="boards" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'seasonId'">{{ seasonName(record.seasonId) }}</template>
            <template v-else-if="column.key === 'danceType'">{{ labelOf(DANCE_TYPE_LABELS, record.danceType) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="record.status === 'active' ? 'success' : 'default'">{{ record.status === 'active' ? '已发布' : record.status || '-' }}</a-tag>
            </template>
            <template v-else-if="column.key === 'publishedAt'">{{ formatTime(record.publishedAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4">
                <a-button type="link" size="small" @click="openPoints(record)">查看积分</a-button>
                <a-button v-if="auth.isAdmin" type="link" size="small" @click="publish(record)">发布</a-button>
              </a-space>
            </template>
          </template>
        </a-table>
      </a-card>
    </div>

    <a-modal v-model:open="createOpen" title="新建榜单" @ok="createBoard">
      <a-form layout="vertical">
        <a-form-item label="赛季" required>
          <a-select v-model:value="createForm.seasonId" :options="seasons.map((s) => ({ label: s.name, value: s.id }))" />
        </a-form-item>
        <a-form-item label="组别" required>
          <a-select v-model:value="createForm.level" :options="GROUP_LEVELS.map((v) => ({ label: v, value: v }))" />
        </a-form-item>
        <a-form-item label="舞种" required>
          <a-select v-model:value="createForm.danceType" :options="toOptions(DANCE_TYPE_LABELS)" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-drawer v-model:open="pointsOpen" :title="`榜单积分 · ${pointsBoard?.level || ''} ${labelOf(DANCE_TYPE_LABELS, pointsBoard?.danceType)}`" width="820">
      <div class="filter-bar">
        <a-checkbox v-model:checked="includeHidden" @change="loadPoints">显示已隐藏选手</a-checkbox>
        <a-button size="small" :loading="pointsLoading" @click="loadPoints">刷新</a-button>
      </div>
      <a-table :columns="pointColumns" :data-source="points" :loading="pointsLoading" :pagination="false" row-key="id" size="small">
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'rank'">{{ record.rank ?? '-' }}</template>
          <template v-else-if="column.key === 'hidden'">
            <a-tag :color="record.hidden ? 'default' : 'success'">{{ record.hidden ? '已隐藏' : '展示中' }}</a-tag>
          </template>
          <template v-else-if="column.key === 'computedAt'">{{ formatTime(record.computedAt) }}</template>
          <template v-else-if="column.key === 'action'">
            <a-button v-if="auth.isAdmin" type="link" size="small" @click="openVisibility(record)">设置</a-button>
            <span v-else class="muted">-</span>
          </template>
        </template>
      </a-table>
    </a-drawer>

    <a-modal v-model:open="visibilityOpen" title="榜单展示设置" @ok="saveVisibility">
      <a-form layout="vertical">
        <a-form-item label="展示名（留空显示选手姓名）">
          <a-input v-model:value="visibilityForm.displayName" />
        </a-form-item>
        <a-form-item label="隐藏上榜">
          <a-switch v-model:checked="visibilityForm.hidden" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
