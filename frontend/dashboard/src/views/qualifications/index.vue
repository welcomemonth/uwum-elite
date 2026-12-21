<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import {
  services,
  type playerv1_Player,
  type rankingv1_Board,
  type rankingv1_FinalQualification,
  type seasonv1_Season,
} from '../../services'
import { useAuthStore } from '../../stores/auth'
import PageHeader from '../../components/PageHeader.vue'
import { formatTime } from '../../utils/format'
import { loadAllPlayers, playerLabel } from '../../utils/lookups'
import {
  DANCE_TYPE_LABELS,
  QUALIFICATION_SOURCE_LABELS,
  QUALIFICATION_STATUS_LABELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const seasons = ref<seasonv1_Season[]>([])
const seasonId = ref<string | undefined>()
const boards = ref<rankingv1_Board[]>([])
const boardId = ref<string | undefined>()
const status = ref<string | undefined>()
const qualifications = ref<rankingv1_FinalQualification[]>([])
const loading = ref(false)

async function loadSeasons() {
  const res = await services.season.ListSeasons({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'start_date desc' })
  seasons.value = res.seasons ?? []
  if (seasons.value.length) seasonId.value = seasons.value.find((s) => s.status === 'active')?.id || seasons.value[0].id
}

async function loadBoards() {
  if (!seasonId.value) return
  const res = await services.ranking.ListBoards({ seasonId: seasonId.value, level: undefined, danceType: undefined, status: undefined })
  boards.value = res.boards ?? []
}

async function load() {
  if (!seasonId.value) {
    qualifications.value = []
    return
  }
  loading.value = true
  try {
    const res = await services.ranking.ListQualifications({
      seasonId: seasonId.value,
      boardId: boardId.value,
      status: status.value,
    })
    qualifications.value = res.qualifications ?? []
  } finally {
    loading.value = false
  }
}

async function onSeasonChange() {
  boardId.value = undefined
  await loadBoards()
  await load()
}

onMounted(async () => {
  await loadSeasons()
  await loadBoards()
  await load()
})

const boardName = (id?: string) => {
  const b = boards.value.find((x) => x.id === id)
  if (!b) return id || '-'
  return `${b.level} · ${labelOf(DANCE_TYPE_LABELS, b.danceType)}`
}

const columns = [
  { title: '榜单', dataIndex: 'boardId', key: 'boardId' },
  { title: '选手 ID', dataIndex: 'playerId', key: 'playerId' },
  { title: '来源', dataIndex: 'source', key: 'source', width: 110 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '原因', dataIndex: 'reason', key: 'reason' },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '操作', key: 'action', width: 100 },
]

const createOpen = ref(false)
const players = ref<playerv1_Player[]>([])
const playersLoading = ref(false)
const createForm = reactive({ boardId: undefined as string | undefined, playerId: undefined as string | undefined, reason: '' })

async function loadPlayers() {
  if (players.value.length || playersLoading.value) return
  playersLoading.value = true
  try {
    players.value = await loadAllPlayers()
  } finally {
    playersLoading.value = false
  }
}

function openCreate() {
  createForm.boardId = undefined
  createForm.playerId = undefined
  createForm.reason = ''
  createOpen.value = true
  void loadPlayers()
}

async function create() {
  if (!seasonId.value || !createForm.playerId) {
    message.warning('请选择赛季与选手')
    return
  }
  await services.ranking.CreateQualification({
    seasonId: seasonId.value,
    boardId: createForm.boardId,
    playerId: createForm.playerId,
    reason: createForm.reason.trim(),
  })
  message.success('已增补资格')
  createOpen.value = false
  await load()
}

function cancel(record: rankingv1_FinalQualification) {
  if (!record.id) return
  Modal.confirm({
    title: '取消资格',
    content: `确定取消选手 ${record.playerId} 的总决赛资格吗？`,
    okText: '取消资格',
    cancelText: '返回',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.ranking.CancelQualification({ id: record.id as string })
      message.success('已取消')
      await load()
    },
  })
}

const boardOptions = computed(() => boards.value.map((b) => ({ label: `${b.level} · ${labelOf(DANCE_TYPE_LABELS, b.danceType)}`, value: b.id })))
</script>

<template>
  <div>
    <PageHeader title="晋级管理" subtitle="查询总决赛资格名单，支持手动增补与取消资格。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" :disabled="!seasonId" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          增补资格
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="seasonId" show-search option-filter-prop="label" placeholder="赛季" style="width: 200px" :options="seasons.map((s) => ({ label: s.name, value: s.id }))" @change="onSeasonChange" />
          <a-select v-model:value="boardId" allow-clear placeholder="榜单" style="width: 170px" :options="boardOptions" @change="load" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 110px" :options="toOptions(QUALIFICATION_STATUS_LABELS)" @change="load" />
          <a-button type="primary" :loading="loading" @click="load">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="qualifications" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'boardId'">{{ boardName(record.boardId) }}</template>
            <template v-else-if="column.key === 'playerId'"><span class="mono">{{ record.playerId }}</span></template>
            <template v-else-if="column.key === 'source'">{{ labelOf(QUALIFICATION_SOURCE_LABELS, record.source) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="record.status === 'valid' ? 'success' : 'default'">{{ labelOf(QUALIFICATION_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-button v-if="auth.isAdmin && record.status === 'valid'" type="link" size="small" danger @click="cancel(record)">取消</a-button>
              <span v-else class="muted">-</span>
            </template>
          </template>
        </a-table>
      </a-card>
    </div>

    <a-modal v-model:open="createOpen" title="增补总决赛资格" @ok="create">
      <a-form layout="vertical">
        <a-form-item label="榜单">
          <a-select v-model:value="createForm.boardId" allow-clear placeholder="不选则不限榜单" :options="boardOptions" />
        </a-form-item>
        <a-form-item label="选手" required>
          <a-select
            v-model:value="createForm.playerId"
            show-search
            option-filter-prop="label"
            :loading="playersLoading"
            placeholder="搜索并选择选手"
            :options="players.map((p) => ({ label: playerLabel(p), value: p.id }))"
          />
        </a-form-item>
        <a-form-item label="原因"><a-textarea v-model:value="createForm.reason" :rows="2" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
