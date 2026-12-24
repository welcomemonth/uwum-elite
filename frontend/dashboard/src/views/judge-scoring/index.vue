<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import {
  services,
  type eventv1_Event,
  type judgev1_JudgePerformerRow,
  type judgev1_JudgeScoreBoardResponse,
  type judgev1_JudgeScoringLink,
} from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { copyText, h5Url } from '../../utils/clipboard'
import { downloadFile } from '../../services/request'
import { formatDate, formatTime } from '../../utils/format'
import {
  DANCE_TYPE_LABELS,
  GROUP_LEVELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

const ROUND_LABELS: Record<string, string> = {
  regular: '初赛',
  final: '决赛',
}

const auth = useAuthStore()
const events = ref<eventv1_Event[]>([])
const selectedEventId = ref<string | undefined>()
const creating = ref(false)

const {
  rows,
  loading,
  pageIndex,
  hasPrev,
  hasNext,
  reload,
  load,
  next,
  prev,
} = usePagedList<judgev1_JudgeScoringLink>(async (pageToken) => {
  const res = await services.judge.ListJudgeScoringLinks({
    pageSize: 20,
    pageToken,
    eventId: selectedEventId.value,
  })
  return { rows: res.judgeScoringLinks ?? [], nextPageToken: res.nextPageToken }
})

async function loadEvents() {
  const res = await services.event.ListEvents({
    pageSize: 100,
    pageToken: undefined,
    filter: undefined,
    orderBy: 'event_date desc',
  })
  events.value = res.events ?? []
}

onMounted(async () => {
  await Promise.all([loadEvents(), load()])
})

const columns = [
  { title: '赛事', key: 'event', width: 260 },
  { title: '比赛日期', key: 'eventDate', width: 130 },
  { title: '状态', key: 'status', width: 90 },
  { title: '访问链接', key: 'url', width: 280 },
  { title: '在线设备', key: 'onlineDevices', width: 100 },
  { title: '创建时间', key: 'createdAt', width: 160 },
  { title: '操作', key: 'action', width: 330 },
]

function linkUrl(record: judgev1_JudgeScoringLink) {
  return h5Url('judge_score', record.token)
}

async function copyLink(record: judgev1_JudgeScoringLink) {
  const url = linkUrl(record)
  if (!url) {
    message.warning('评分链接尚未生成')
    return
  }
  const ok = await copyText(url)
  if (ok) message.success('评分链接已复制')
  else message.warning('复制失败，请手动复制')
}

async function createLink() {
  if (!selectedEventId.value) {
    message.warning('请先选择赛事')
    return
  }
  creating.value = true
  try {
    const link = await services.judge.CreateJudgeScoringLink({
      eventId: selectedEventId.value,
    })
    message.success('评分链接已就绪')
    if (link.token) {
      const url = h5Url('judge_score', link.token)
      const ok = await copyText(url)
      if (ok) message.success('评分链接已复制')
    }
    await reload()
  } finally {
    creating.value = false
  }
}

async function toggleStatus(record: judgev1_JudgeScoringLink) {
  if (!record.linkId) return
  const disabling = record.status === 'active'
  Modal.confirm({
    title: disabling ? '停用评分链接' : '启用评分链接',
    content: disabling
      ? '停用后评委平板将无法继续评分，确定停用？'
      : '启用后评委可按比赛日时间窗口重新进入评分页面，确定启用？',
    okText: disabling ? '停用' : '启用',
    cancelText: '取消',
    async onOk() {
      if (disabling) {
        await services.publicLink.DisablePublicLink({ id: record.linkId })
      } else {
        await services.publicLink.EnablePublicLink({ id: record.linkId })
      }
      message.success(disabling ? '评分链接已停用' : '评分链接已启用')
      await reload()
    },
  })
}

function regenerateToken(record: judgev1_JudgeScoringLink) {
  if (!record.linkId) return
  Modal.confirm({
    title: '重新生成链接 token',
    content: '重新生成后旧链接立即失效，需要重新把新链接发到评委平板，确定继续？',
    okText: '重新生成',
    okType: 'danger',
    cancelText: '取消',
    async onOk() {
      await services.publicLink.RegeneratePublicLinkToken({ id: record.linkId })
      message.success('评分链接 token 已重新生成')
      await reload()
    },
  })
}

// 评分矩阵查看
const boardOpen = ref(false)
const boardLoading = ref(false)
const boardLink = ref<judgev1_JudgeScoringLink | undefined>()
const boardFilters = reactive({
  level: 'U11',
  danceType: 'classical',
  round: 'regular',
})
const board = ref<judgev1_JudgeScoreBoardResponse | undefined>()

function openBoard(record: judgev1_JudgeScoringLink) {
  boardLink.value = record
  board.value = undefined
  boardOpen.value = true
  void loadBoard()
}

async function loadBoard() {
  if (!boardLink.value?.id) return
  boardLoading.value = true
  try {
    board.value = await services.judge.GetJudgeScoreBoard({
      id: boardLink.value.id,
      level: boardFilters.level,
      danceType: boardFilters.danceType,
      round: boardFilters.round,
    })
  } finally {
    boardLoading.value = false
  }
}

function judgeScore(row: judgev1_JudgePerformerRow, judgeNo: number) {
  return (row.scores ?? []).find((item) => Number(item.judgeNo) === judgeNo)?.score
}

function scoreText(value?: number) {
  return value === undefined || value === null ? '-' : Number(value).toFixed(1)
}

const boardColumns = computed(() => [
  { title: '出场号', key: 'orderNo', width: 90 },
  { title: '姓名', key: 'name', width: 120 },
  { title: '机构', key: 'institution' },
  { title: '剧目', key: 'program' },
  { title: '评委1', key: 'judge1', width: 90 },
  { title: '评委2', key: 'judge2', width: 90 },
  { title: '评委3', key: 'judge3', width: 90 },
  { title: '合计', key: 'total', width: 90 },
])

function deviceText(device: NonNullable<judgev1_JudgeScoreBoardResponse['devices']>[number]) {
  const scope = device.level
    ? `${labelOf(DANCE_TYPE_LABELS, device.danceType)} · ${device.level} · ${ROUND_LABELS[device.round || ''] || device.round || '-'}`
    : '未进入评分页'
  return `评委${device.judgeNo}：${scope}${device.pending ? '（等待同步）' : ''}`
}

async function exportBoard() {
  if (!boardLink.value?.id) return
  const qs = `level=${encodeURIComponent(boardFilters.level)}&dance_type=${encodeURIComponent(boardFilters.danceType)}&round=${encodeURIComponent(boardFilters.round)}`
  const fallback = `judge_scores_${boardFilters.level}_${boardFilters.danceType}_${boardFilters.round}.xlsx`
  await downloadFile(
    `v1/judge-scoring-links/${boardLink.value.id}/scores/export?${qs}`,
    fallback,
  )
}
</script>

<template>
  <div>
    <PageHeader
      title="评委评分"
      subtitle="按赛事生成唯一的评委评分链接，查看评委 1/2/3 评分矩阵并导出 Excel。"
    />

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select
            v-model:value="selectedEventId"
            show-search
            allow-clear
            option-filter-prop="label"
            placeholder="全部赛事 / 选择赛事生成链接"
            style="width: 320px"
            :options="events.map((e) => ({ label: e.name, value: e.id }))"
            @change="load"
          />
          <a-button @click="load">查询</a-button>
          <a-button
            v-if="auth.isAdmin"
            type="primary"
            :loading="creating"
            :disabled="!selectedEventId"
            @click="createLink"
          >
            <template #icon><PlusOutlined /></template>
            生成评分链接
          </a-button>
        </div>
        <a-alert
          type="info"
          show-icon
          style="margin-bottom: 12px"
          message="每场赛事仅有一个评分链接；比赛日当天 00:00 至次日 00:00 可进入，最多 3 台设备同时在线。"
        />

        <a-table
          :columns="columns"
          :data-source="rows"
          :loading="loading"
          :pagination="false"
          row-key="id"
          size="middle"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'event'">
              <div class="event-cell">
                <strong>{{ record.eventName || '-' }}</strong>
                <span class="muted mono">{{ record.eventId }}</span>
              </div>
            </template>
            <template v-else-if="column.key === 'eventDate'">
              {{ formatDate(record.eventDate) }}
            </template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="record.status === 'active' ? 'green' : 'default'">
                {{ record.status === 'active' ? '启用中' : '已停用' }}
              </a-tag>
            </template>
            <template v-else-if="column.key === 'url'">
              <div class="mono cell-ellipsis" :title="linkUrl(record)">
                {{ linkUrl(record) || '-' }}
              </div>
            </template>
            <template v-else-if="column.key === 'onlineDevices'">
              <a-tag :color="(record.onlineDevices ?? 0) > 0 ? 'blue' : 'default'">
                {{ record.onlineDevices ?? 0 }} / 3
              </a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">
              {{ formatTime(record.createdAt) }}
            </template>
            <template v-else-if="column.key === 'action'">
              <a-space wrap>
                <a-button type="link" size="small" @click="copyLink(record)">
                  复制链接
                </a-button>
                <a-button type="link" size="small" @click="openBoard(record)">
                  查看评分
                </a-button>
                <a-button
                  v-if="auth.isAdmin"
                  type="link"
                  size="small"
                  @click="toggleStatus(record)"
                >
                  {{ record.status === 'active' ? '停用' : '启用' }}
                </a-button>
                <a-button
                  v-if="auth.isAdmin"
                  type="link"
                  size="small"
                  danger
                  @click="regenerateToken(record)"
                >
                  重置 token
                </a-button>
              </a-space>
            </template>
          </template>
        </a-table>

        <SimplePager
          :page-index="pageIndex"
          :has-prev="hasPrev"
          :has-next="hasNext"
          @prev="prev"
          @next="next"
        />
      </a-card>
    </div>

    <a-modal
      v-model:open="boardOpen"
      :title="`评分矩阵 · ${boardLink?.eventName || ''}`"
      width="1080px"
      :footer="null"
      destroy-on-close
    >
      <div class="filter-bar">
        <a-select
          v-model:value="boardFilters.danceType"
          style="width: 150px"
          :options="toOptions(DANCE_TYPE_LABELS)"
          @change="loadBoard"
        />
        <a-select
          v-model:value="boardFilters.level"
          style="width: 110px"
          :options="GROUP_LEVELS.map((v) => ({ label: v, value: v }))"
          @change="loadBoard"
        />
        <a-select
          v-model:value="boardFilters.round"
          style="width: 110px"
          :options="toOptions(ROUND_LABELS)"
          @change="loadBoard"
        />
        <a-button type="primary" :loading="boardLoading" @click="loadBoard">
          查询
        </a-button>
        <a-button @click="exportBoard">导出 Excel</a-button>
        <a-tooltip title="后续版本开放">
          <a-button disabled>合并到榜单</a-button>
        </a-tooltip>
      </div>

      <div class="device-strip">
        <span class="muted">在线设备：</span>
        <template v-if="board?.devices?.length">
          <a-tag v-for="device in board.devices" :key="device.judgeNo" color="blue">
            {{ deviceText(device) }}
          </a-tag>
        </template>
        <span v-else class="muted">暂无在线设备</span>
      </div>

      <a-alert
        v-if="board && !board.lotteryReady"
        type="warning"
        show-icon
        style="margin-bottom: 12px"
        :message="board.message || '抽签尚未完成'"
      />

      <a-table
        :columns="boardColumns"
        :data-source="board?.rows ?? []"
        :loading="boardLoading"
        :pagination="false"
        row-key="playerId"
        size="middle"
      >
        <template #bodyCell="{ column, record }">
          <template v-if="column.key === 'orderNo'">
            <span class="order-badge">{{ record.groupLetter }}-{{ record.slotNo }}</span>
          </template>
          <template v-else-if="column.key === 'name'">
            {{ record.name || '-' }}
          </template>
          <template v-else-if="column.key === 'institution'">
            {{ record.institution || '-' }}
          </template>
          <template v-else-if="column.key === 'program'">
            {{ record.program || '-' }}
          </template>
          <template v-else-if="column.key === 'judge1'">
            {{ scoreText(judgeScore(record, 1)) }}
          </template>
          <template v-else-if="column.key === 'judge2'">
            {{ scoreText(judgeScore(record, 2)) }}
          </template>
          <template v-else-if="column.key === 'judge3'">
            {{ scoreText(judgeScore(record, 3)) }}
          </template>
          <template v-else-if="column.key === 'total'">
            <strong>{{ scoreText(record.totalScore) }}</strong>
          </template>
        </template>
      </a-table>
    </a-modal>
  </div>
</template>

<style scoped>
.filter-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  margin-bottom: 12px;
}

.event-cell {
  display: grid;
  gap: 2px;
}

.mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
  font-size: 12px;
}

.cell-ellipsis {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.muted {
  color: #8c8c8c;
}

.device-strip {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-bottom: 12px;
}

.order-badge {
  display: inline-block;
  min-width: 48px;
  padding: 2px 8px;
  border: 1px solid #d9d9d9;
  background: #fafafa;
  font-weight: 700;
  text-align: center;
  font-variant-numeric: tabular-nums;
}
</style>
