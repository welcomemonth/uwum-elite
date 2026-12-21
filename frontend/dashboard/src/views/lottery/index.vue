<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import dayjs, { type Dayjs } from 'dayjs'
import {
  services,
  type eventv1_Event,
  type lotteryv1_LotteryEntry,
  type lotteryv1_LotterySession,
} from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { downloadFile, uploadMultipart } from '../../services/request'
import { copyText, h5Url } from '../../utils/clipboard'
import { formatTime } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import {
  DANCE_TYPE_LABELS,
  GROUP_LEVELS,
  LOTTERY_SOURCE_LABELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

type LotteryImportRow = {
  rowNo: number
  name: string
  idCardMasked: string
  genre: string
  genreLabel: string
  ageGroup: string
  institution: string
  program: string
  phoneMasked: string
  matchStatus: string
  playerId: string
  playerNo: string
  error: string
  warnings: string[]
}

type LotteryImportPreview = {
  totalRows: number
  matched: number
  created: number
  skipped: number
  errorCount: number
  canImport: boolean
  rows: LotteryImportRow[]
  warnings: string[]
  errors: string[]
  groups: Array<{ genre: string; genreLabel: string; ageGroup: string; letter: string; size: number }>
  importBatch: string
}

type GroupRow = {
  key: number
  genre: string
  ageGroup: string
  letter: string
  size: number
}

const auth = useAuthStore()
const events = ref<eventv1_Event[]>([])
const eventId = ref<string | undefined>()
const source = ref<string | undefined>()
const nameKeyword = ref('')

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<lotteryv1_LotterySession>(
  async (pageToken) => {
    const res = await services.lottery.ListLotterySessions({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celEq('event_id', eventId.value),
        celEq('source', source.value),
        celEq('event_name', nameKeyword.value.trim()),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.lotterySessions ?? [], nextPageToken: res.nextPageToken }
  },
)

async function loadEvents() {
  const res = await services.event.ListEvents({
    pageSize: 100,
    pageToken: undefined,
    filter: undefined,
    orderBy: 'created_at desc',
  })
  events.value = res.events ?? []
}

onMounted(async () => {
  await Promise.all([loadEvents(), load()])
})

const eventName = (id?: string) => events.value.find((e) => e.id === id)?.name || id || '-'

function drawnCount(session: lotteryv1_LotterySession) {
  return (session.entries ?? []).filter((e) => (e.slotNo ?? 0) > 0).length
}
function totalCount(session: lotteryv1_LotterySession) {
  return (session.entries ?? []).length
}

const columns = [
  { title: '赛事 / 抽签名称', key: 'name', width: 260 },
  { title: '来源', dataIndex: 'source', key: 'source', width: 100 },
  { title: '抽签进度', key: 'progress', width: 140 },
  { title: '抽签时间窗口', key: 'window', width: 240 },
  { title: '抽签链接', key: 'link', width: 200 },
  { title: '更新时间', dataIndex: 'updatedAt', key: 'updatedAt', width: 160 },
  { title: '操作', key: 'action', width: 300 },
]

async function copyLink(record: lotteryv1_LotterySession) {
  const url = h5Url('lottery', record.linkToken)
  if (!url) return
  const ok = await copyText(url)
  if (ok) message.success('抽签链接已复制')
  else message.warning('复制失败，请手动复制')
}

// 生成抽签
const createOpen = ref(false)
const createMode = ref<'event' | 'excel'>('event')
const creating = ref(false)
const previewing = ref(false)
const confirming = ref(false)
const excelFile = ref<File | null>(null)
const preview = ref<LotteryImportPreview | undefined>()
const groupRows = ref<GroupRow[]>([])
let groupKeySeq = 1

const createForm = reactive({
  eventId: undefined as string | undefined,
  title: '',
  startAt: undefined as Dayjs | undefined,
  endAt: undefined as Dayjs | undefined,
  remindBeforeMinutes: 120,
  smsRemindTemplate: '',
  smsResultTemplate: '',
  competitionTime: '',
  competitionVenue: '',
  replace: false,
})

function defaultGroupRow(): GroupRow {
  return { key: groupKeySeq++, genre: 'classical', ageGroup: 'U11', letter: 'A', size: 20 }
}

function openCreate() {
  createMode.value = 'event'
  createForm.eventId = undefined
  createForm.title = ''
  createForm.startAt = undefined
  createForm.endAt = undefined
  createForm.remindBeforeMinutes = 120
  createForm.smsRemindTemplate = ''
  createForm.smsResultTemplate = ''
  createForm.competitionTime = ''
  createForm.competitionVenue = ''
  createForm.replace = false
  groupRows.value = [defaultGroupRow()]
  excelFile.value = null
  preview.value = undefined
  createOpen.value = true
}

function addGroupRow() {
  groupRows.value.push({ key: groupKeySeq++, genre: 'classical', ageGroup: 'U11', letter: '', size: 20 })
}
function removeGroupRow(index: number) {
  groupRows.value.splice(index, 1)
}

async function onEventChange(id?: string) {
  createForm.eventId = id
  if (!id) return
  if (createMode.value === 'event') {
    try {
      const res = await services.eventGroup.ListEventGroups({ eventId: id })
      const list = res.groups ?? []
      if (list.length) {
        groupRows.value = list.map((g) => ({
          key: groupKeySeq++,
          genre: g.danceType || 'classical',
          ageGroup: g.level || 'U11',
          letter: 'A',
          size: Math.max(g.quota ?? 1, 1),
        }))
      }
    } catch {
      // 忽略预填失败，保留当前分组
    }
  }
  preview.value = undefined
}

function iso(v?: Dayjs) {
  return v ? v.format('YYYY-MM-DDTHH:mm:ssZ') : undefined
}

function validateCommon() {
  if (createForm.startAt && createForm.endAt && createForm.endAt.isBefore(createForm.startAt)) {
    message.warning('结束时间不能早于开始时间')
    return false
  }
  if (createForm.remindBeforeMinutes < 0) {
    message.warning('提醒分钟数不能为负数')
    return false
  }
  return true
}

async function submitEventSession() {
  if (!createForm.eventId) {
    message.warning('请选择赛事')
    return
  }
  if (!validateCommon()) return
  if (!groupRows.value.length) {
    message.warning('至少需要配置一个抽签分组')
    return
  }
  for (const row of groupRows.value) {
    if (!row.letter.trim() || row.size <= 0) {
      message.warning('请填写分组字母与正整数容量')
      return
    }
  }
  creating.value = true
  try {
    await services.lottery.CreateLotterySession({
      source: 'event',
      eventId: createForm.eventId,
      eventName: undefined,
      startAt: iso(createForm.startAt),
      endAt: iso(createForm.endAt),
      remindBeforeMinutes: createForm.remindBeforeMinutes,
      smsRemindTemplate: createForm.smsRemindTemplate.trim(),
      smsResultTemplate: createForm.smsResultTemplate.trim(),
      competitionTime: createForm.competitionTime.trim(),
      competitionVenue: createForm.competitionVenue.trim(),
      groups: groupRows.value.map((r) => ({
        genre: r.genre,
        ageGroup: r.ageGroup,
        letter: r.letter.trim().toUpperCase(),
        size: r.size,
      })),
      entries: undefined,
    })
    message.success('抽签已生成，可复制链接发给选手')
    createOpen.value = false
    await reload()
  } finally {
    creating.value = false
  }
}

function buildImportForm(importBatch?: string) {
  const form = new FormData()
  if (excelFile.value) form.append('file', excelFile.value)
  if (createForm.eventId) form.append('event_id', createForm.eventId)
  if (createForm.title.trim()) form.append('title', createForm.title.trim())
  const start = iso(createForm.startAt)
  const end = iso(createForm.endAt)
  if (start) form.append('start_at', start)
  if (end) form.append('end_at', end)
  form.append('remind_before_minutes', String(createForm.remindBeforeMinutes))
  form.append('replace', createForm.replace ? 'true' : 'false')
  if (createForm.smsRemindTemplate.trim()) form.append('sms_remind_template', createForm.smsRemindTemplate.trim())
  if (createForm.smsResultTemplate.trim()) form.append('sms_result_template', createForm.smsResultTemplate.trim())
  if (createForm.competitionTime.trim()) form.append('competition_time', createForm.competitionTime.trim())
  if (createForm.competitionVenue.trim()) form.append('competition_venue', createForm.competitionVenue.trim())
  if (importBatch) form.append('import_batch', importBatch)
  return form
}

function onExcelFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  excelFile.value = input.files?.[0] ?? null
  preview.value = undefined
}

async function previewImport() {
  if (!validateCommon()) return
  if (!excelFile.value) {
    message.warning('请选择 Excel 文件')
    return
  }
  if (!createForm.eventId && !createForm.title.trim()) {
    message.warning('未关联赛事时请填写抽签名称')
    return
  }
  previewing.value = true
  try {
    const raw = await uploadMultipart<LotteryImportPreview>(
      'v1/lottery-sessions/import/preview',
      buildImportForm(),
    )
    preview.value = {
      ...raw,
      rows: (raw.rows ?? []).map((r) => ({ ...r, warnings: r.warnings ?? [] })),
      warnings: raw.warnings ?? [],
      errors: raw.errors ?? [],
      groups: raw.groups ?? [],
    }
  } finally {
    previewing.value = false
  }
}

async function confirmImport() {
  if (!preview.value) return
  if (!preview.value.canImport) {
    message.warning('预览存在错误行，无法生成抽签')
    return
  }
  confirming.value = true
  try {
    const result = await uploadMultipart<{ replaced?: boolean; matched?: number; created?: number; skipped?: number }>(
      'v1/lottery-sessions/import',
      buildImportForm(preview.value.importBatch),
    )
    message.success(
      `抽签已生成：匹配 ${result.matched ?? 0}，新建 ${result.created ?? 0}，跳过 ${result.skipped ?? 0}${result.replaced ? '（已覆盖原抽签）' : ''}`,
    )
    createOpen.value = false
    preview.value = undefined
    excelFile.value = null
    await reload()
  } finally {
    confirming.value = false
  }
}

const groupEditColumns = [
  { title: '舞种', key: 'genre', width: 140 },
  { title: '年龄组', key: 'ageGroup', width: 120 },
  { title: '分组字母', key: 'letter', width: 120 },
  { title: '容量', key: 'size', width: 120 },
  { title: '操作', key: 'action', width: 80 },
]

const previewColumns = [
  { title: '行号', dataIndex: 'rowNo', key: 'rowNo', width: 60 },
  { title: '姓名', dataIndex: 'name', key: 'name', width: 90 },
  { title: '证件号', dataIndex: 'idCardMasked', key: 'idCardMasked', width: 130 },
  { title: '舞种', dataIndex: 'genreLabel', key: 'genreLabel', width: 90 },
  { title: '年龄组', dataIndex: 'ageGroup', key: 'ageGroup', width: 70 },
  { title: '匹配', dataIndex: 'matchStatus', key: 'matchStatus', width: 90 },
  { title: '错误', key: 'error' },
]

// 设置弹窗
const settingsOpen = ref(false)
const settingsId = ref('')
const settingsForm = reactive({
  startAt: undefined as Dayjs | undefined,
  endAt: undefined as Dayjs | undefined,
  remindBeforeMinutes: 120,
  smsRemindTemplate: '',
  smsResultTemplate: '',
  competitionTime: '',
  competitionVenue: '',
})

function openSettings(record: lotteryv1_LotterySession) {
  if (!record.id) return
  settingsId.value = record.id
  settingsForm.startAt = record.startAt ? dayjs(record.startAt) : undefined
  settingsForm.endAt = record.endAt ? dayjs(record.endAt) : undefined
  settingsForm.remindBeforeMinutes = record.remindBeforeMinutes ?? 120
  settingsForm.smsRemindTemplate = record.smsRemindTemplate || ''
  settingsForm.smsResultTemplate = record.smsResultTemplate || ''
  settingsForm.competitionTime = record.competitionTime || ''
  settingsForm.competitionVenue = record.competitionVenue || ''
  settingsOpen.value = true
}

async function saveSettings() {
  if (settingsForm.startAt && settingsForm.endAt && settingsForm.endAt.isBefore(settingsForm.startAt)) {
    message.warning('结束时间不能早于开始时间')
    return
  }
  await services.lottery.UpdateLotterySessionSettings({
    id: settingsId.value,
    startAt: iso(settingsForm.startAt),
    endAt: iso(settingsForm.endAt),
    remindBeforeMinutes: settingsForm.remindBeforeMinutes,
    smsRemindTemplate: settingsForm.smsRemindTemplate.trim(),
    smsResultTemplate: settingsForm.smsResultTemplate.trim(),
    competitionTime: settingsForm.competitionTime.trim(),
    competitionVenue: settingsForm.competitionVenue.trim(),
  })
  message.success('设置已保存')
  settingsOpen.value = false
  await reload()
  if (detailOpen.value && detail.value?.id === settingsId.value) await reloadDetail()
}

// 抽签记录详情
const detailOpen = ref(false)
const detail = ref<lotteryv1_LotterySession | undefined>()
const detailLoading = ref(false)

async function reloadDetail() {
  if (!detail.value?.id) return
  detailLoading.value = true
  try {
    detail.value = await services.lottery.GetLotterySession({ id: detail.value.id })
  } finally {
    detailLoading.value = false
  }
}

async function openDetail(record: lotteryv1_LotterySession) {
  if (!record.id) return
  detail.value = record
  detailOpen.value = true
  await reloadDetail()
}

const groupColumns = [
  { title: '舞种', dataIndex: 'genre', key: 'genre', width: 110 },
  { title: '年龄组', dataIndex: 'ageGroup', key: 'ageGroup', width: 90 },
  { title: '分组字母', dataIndex: 'letter', key: 'letter', width: 90 },
  { title: '容量', dataIndex: 'size', key: 'size', width: 80 },
  { title: '已占用', key: 'filled', width: 80 },
]

const entryColumns = [
  { title: '姓名', dataIndex: 'nameSnapshot', key: 'nameSnapshot', width: 100 },
  { title: '舞种', dataIndex: 'genre', key: 'genre', width: 100 },
  { title: '年龄组', dataIndex: 'ageGroup', key: 'ageGroup', width: 80 },
  { title: '机构', dataIndex: 'institutionSnapshot', key: 'institutionSnapshot' },
  { title: '节目', dataIndex: 'programSnapshot', key: 'programSnapshot' },
  { title: '分组', dataIndex: 'groupLetter', key: 'groupLetter', width: 70 },
  { title: '组内序号', dataIndex: 'slotNo', key: 'slotNo', width: 90 },
  { title: '抽签方式', key: 'method', width: 90 },
  { title: '抽签时间', dataIndex: 'drawnAt', key: 'drawnAt', width: 150 },
  { title: '操作', key: 'action', width: 100 },
]

function isDrawn(entry: lotteryv1_LotteryEntry) {
  return (entry.slotNo ?? 0) > 0
}

function groupFilled(group: { genre?: string; ageGroup?: string; letter?: string }) {
  return (detail.value?.entries ?? []).filter(
    (e) =>
      e.genre === group.genre &&
      e.ageGroup === group.ageGroup &&
      e.groupLetter === group.letter &&
      isDrawn(e),
  ).length
}

// 手动抽签
const drawOpen = ref(false)
const drawEntry = ref<lotteryv1_LotteryEntry | undefined>()
const drawGroupLetter = ref('')

function openDraw(entry: lotteryv1_LotteryEntry) {
  drawEntry.value = entry
  drawGroupLetter.value = ''
  drawOpen.value = true
}

function drawGroupOptions() {
  const entry = drawEntry.value
  const groups = (detail.value?.groups ?? []).filter(
    (g) => !entry || (g.genre === entry.genre && g.ageGroup === entry.ageGroup),
  )
  return [
    { label: '自动选择有容量的分组', value: '' },
    ...groups.map((g) => ({ label: `${g.letter}（容量 ${g.size}）`, value: g.letter || '' })),
  ]
}

async function submitDraw() {
  if (!detail.value?.id || !drawEntry.value?.id) return
  await services.lottery.DrawLotteryEntry({
    id: detail.value.id,
    entryId: drawEntry.value.id,
    groupLetter: drawGroupLetter.value || undefined,
    drawnByUserId: undefined,
    drawnByIdentityId: undefined,
  })
  message.success('抽签成功')
  drawOpen.value = false
  await reloadDetail()
  await reload()
}

function autoDraw(session: lotteryv1_LotterySession) {
  if (!session.id) return
  Modal.confirm({
    title: '自动分配',
    content: '将为所有未抽签选手按分组容量自动分配槽位，容量不足会整体失败，是否继续？',
    okText: '开始分配',
    cancelText: '取消',
    onOk: async () => {
      await services.lottery.AutoDrawLotterySession({ id: session.id as string })
      message.success('自动分配完成')
      await reload()
      if (detailOpen.value && detail.value?.id === session.id) await reloadDetail()
    },
  })
}

async function exportSession(session: lotteryv1_LotterySession) {
  if (!session.id) return
  await downloadFile(`v1/lottery-sessions/${session.id}/export`, 'lottery_results.xlsx')
  message.success('导出已开始')
}

function removeSession(session: lotteryv1_LotterySession) {
  if (!session.id) return
  Modal.confirm({
    title: '删除抽签',
    content: `确定删除「${session.eventName || session.id}」的抽签吗？分组、条目与抽签链接将一并删除，不可恢复。`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.lottery.DeleteLotterySession({ id: session.id as string })
      message.success('已删除')
      if (detail.value?.id === session.id) detailOpen.value = false
      await reload()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="赛事抽签" subtitle="管理抽签会话、分组、抽签记录与结果导出；选手抽签展示页不在后台上展示。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          生成抽签
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select
            v-model:value="eventId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="关联赛事"
            style="width: 220px"
            :options="events.map((e) => ({ label: e.name, value: e.id }))"
          />
          <a-select v-model:value="source" allow-clear placeholder="来源" style="width: 130px" :options="toOptions(LOTTERY_SOURCE_LABELS)" />
          <a-input v-model:value="nameKeyword" allow-clear placeholder="赛事/抽签名称（精确）" style="width: 200px" @press-enter="reload" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table
          :columns="columns"
          :data-source="rows"
          :loading="loading"
          :pagination="false"
          :scroll="{ x: 1400 }"
          row-key="id"
          class="lottery-table"
        >
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'name'">
              <!-- 名称过长时省略，悬停通过 title 展示完整内容 -->
              <div class="cell-ellipsis name-primary" :title="record.eventName || '-'">{{ record.eventName || '-' }}</div>
              <div
                v-if="record.eventId"
                class="muted mono cell-ellipsis"
                :title="`${eventName(record.eventId)} / ${record.eventId}`"
              >
                {{ eventName(record.eventId) }} / {{ record.eventId }}
              </div>
              <div v-else class="muted cell-ellipsis">独立抽签</div>
            </template>
            <template v-else-if="column.key === 'source'">
              <a-tag :color="record.source === 'event' ? 'blue' : 'purple'">{{ labelOf(LOTTERY_SOURCE_LABELS, record.source) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'progress'">
              <div class="cell-nowrap">
                <span>{{ drawnCount(record) }}/{{ totalCount(record) }}</span>
                <a-tag v-if="totalCount(record) - drawnCount(record) > 0" color="warning" style="margin-left: 6px">
                  未抽 {{ totalCount(record) - drawnCount(record) }}
                </a-tag>
              </div>
            </template>
            <template v-else-if="column.key === 'window'">
              <span
                class="muted cell-nowrap"
                :title="`${formatTime(record.startAt)} ~ ${formatTime(record.endAt)}`"
              >{{ formatTime(record.startAt) }} ~ {{ formatTime(record.endAt) }}</span>
            </template>
            <template v-else-if="column.key === 'link'">
              <div class="mono cell-ellipsis" :title="h5Url('lottery', record.linkToken)">{{ record.linkToken || '-' }}</div>
              <a-button type="link" size="small" style="padding: 0" @click="copyLink(record)">复制链接</a-button>
            </template>
            <template v-else-if="column.key === 'updatedAt'">
              <span class="cell-nowrap">{{ formatTime(record.updatedAt) }}</span>
            </template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4" wrap>
                <a-button type="link" size="small" style="padding: 0 4px" @click="openDetail(record)">抽签记录</a-button>
                <template v-if="auth.isAdmin">
                  <a-button type="link" size="small" style="padding: 0 4px" @click="openSettings(record)">设置</a-button>
                  <a-button
                    v-if="totalCount(record) - drawnCount(record) > 0"
                    type="link"
                    size="small"
                    style="padding: 0 4px"
                    @click="autoDraw(record)"
                  >自动分配</a-button>
                  <a-button type="link" size="small" style="padding: 0 4px" @click="exportSession(record)">导出</a-button>
                  <a-button type="link" size="small" style="padding: 0 4px" danger @click="removeSession(record)">删除</a-button>
                </template>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <!-- 生成抽签 -->
    <a-modal v-model:open="createOpen" title="生成抽签" width="800" :footer="null">
      <a-radio-group v-model:value="createMode" button-style="solid" style="margin-bottom: 16px" @change="preview = undefined">
        <a-radio-button value="event">使用赛事报名结果</a-radio-button>
        <a-radio-button value="excel">上传 Excel 名单</a-radio-button>
      </a-radio-group>

      <a-form layout="vertical">
        <a-row :gutter="12">
          <a-col :xs="24" :md="12">
            <a-form-item :label="createMode === 'event' ? '关联赛事（必填）' : '关联赛事（选填）'">
              <a-select
                :value="createForm.eventId"
                allow-clear
                show-search
                option-filter-prop="label"
                placeholder="选择赛事"
                :options="events.map((e) => ({ label: e.name, value: e.id }))"
                @change="onEventChange"
              />
            </a-form-item>
          </a-col>
          <a-col v-if="createMode === 'excel'" :xs="24" :md="12">
            <a-form-item label="抽签名称（未关联赛事时必填）">
              <a-input v-model:value="createForm.title" placeholder="如 2027 自由抽签" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="12">
            <a-form-item label="抽签开始时间（选填）">
              <a-date-picker v-model:value="createForm.startAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="12">
            <a-form-item label="抽签截止时间（选填）">
              <a-date-picker v-model:value="createForm.endAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="8">
            <a-form-item label="截止前提醒分钟数">
              <a-input-number v-model:value="createForm.remindBeforeMinutes" :min="0" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="8">
            <a-form-item label="比赛时间"><a-input v-model:value="createForm.competitionTime" placeholder="如 2027-03-15 09:00" /></a-form-item>
          </a-col>
          <a-col :xs="24" :md="8">
            <a-form-item label="比赛地点"><a-input v-model:value="createForm.competitionVenue" /></a-form-item>
          </a-col>
          <a-col :xs="24" :md="12">
            <a-form-item label="提醒短信模板 CODE">
              <a-input v-model:value="createForm.smsRemindTemplate" />
            </a-form-item>
          </a-col>
          <a-col :xs="24" :md="12">
            <a-form-item label="结果短信模板 CODE">
              <a-input v-model:value="createForm.smsResultTemplate" />
            </a-form-item>
          </a-col>
        </a-row>

        <template v-if="createMode === 'event'">
          <div class="section-title">抽签分组配置</div>
          <a-table :columns="groupEditColumns" :data-source="groupRows" :pagination="false" row-key="key" size="small">
            <template #bodyCell="{ column, record, index }">
              <template v-if="column.key === 'genre'">
                <a-select v-model:value="record.genre" :options="toOptions(DANCE_TYPE_LABELS)" />
              </template>
              <template v-else-if="column.key === 'ageGroup'">
                <a-select v-model:value="record.ageGroup" :options="GROUP_LEVELS.map((v) => ({ label: v, value: v }))" />
              </template>
              <template v-else-if="column.key === 'letter'">
                <a-input v-model:value="record.letter" placeholder="如 A" />
              </template>
              <template v-else-if="column.key === 'size'">
                <a-input-number v-model:value="record.size" :min="1" style="width: 100%" />
              </template>
              <template v-else-if="column.key === 'action'">
                <a-button type="link" size="small" danger @click="removeGroupRow(index)">移除</a-button>
              </template>
            </template>
          </a-table>
          <a-button type="dashed" block style="margin-top: 8px" @click="addGroupRow">新增分组</a-button>
          <div style="margin-top: 16px; text-align: right">
            <a-button type="primary" :loading="creating" @click="submitEventSession">生成抽签</a-button>
          </div>
        </template>

        <template v-else>
          <a-form-item label="抽签名单 Excel（.xlsx，≤30MB）" required>
            <input type="file" accept=".xlsx" @change="onExcelFileChange" />
            <div v-if="excelFile" class="muted" style="margin-top: 4px">{{ excelFile.name }}</div>
            <div class="muted" style="margin-top: 4px">表头需包含：姓名 / 身份证号（或护照号）/ 舞种 / 组别（如 U11、U13、U15），无需其他列。</div>
          </a-form-item>
          <a-form-item v-if="createForm.eventId">
            <a-checkbox v-model:checked="createForm.replace" @change="preview = undefined">
              覆盖该赛事已有抽签（清空原抽签结果与短信记录，沿用原链接）
            </a-checkbox>
          </a-form-item>
          <div class="filter-bar">
            <a-button type="primary" :loading="previewing" @click="previewImport">上传并预览</a-button>
          </div>

          <template v-if="preview">
            <a-alert
              :type="preview.errorCount > 0 ? 'error' : preview.canImport ? 'success' : 'warning'"
              show-icon
              style="margin-bottom: 12px"
            >
              <template #message>
                共 {{ preview.totalRows }} 行，匹配 {{ preview.matched }}，新建 {{ preview.created }}，跳过 {{ preview.skipped }}，错误 {{ preview.errorCount }}
              </template>
              <template v-if="preview.errors?.length" #description>
                <div v-for="(err, idx) in preview.errors" :key="idx">{{ err }}</div>
              </template>
            </a-alert>
            <div v-if="preview.groups.length" style="margin-bottom: 8px">
              <a-tag v-for="(g, idx) in preview.groups" :key="idx" color="blue">
                {{ labelOf(DANCE_TYPE_LABELS, g.genre) }} {{ g.ageGroup }} · {{ g.letter }} 组（{{ g.size }} 人）
              </a-tag>
            </div>
            <a-table
              :columns="previewColumns"
              :data-source="preview.rows"
              :pagination="false"
              row-key="rowNo"
              size="small"
              :scroll="{ y: 260 }"
            >
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'genreLabel'">{{ record.genreLabel || labelOf(DANCE_TYPE_LABELS, record.genre) }}</template>
                <template v-else-if="column.key === 'error'">
                  <span v-if="record.error" style="color: #cf1322">{{ record.error }}</span>
                  <span v-else-if="record.warnings?.length">{{ record.warnings.join('；') }}</span>
                  <span v-else>-</span>
                </template>
              </template>
            </a-table>
            <div style="margin-top: 12px; text-align: right">
              <a-button type="primary" :disabled="!preview.canImport" :loading="confirming" @click="confirmImport">确认生成抽签</a-button>
            </div>
          </template>
        </template>
      </a-form>
    </a-modal>

    <!-- 设置 -->
    <a-modal v-model:open="settingsOpen" title="抽签设置" @ok="saveSettings">
      <a-form layout="vertical">
        <a-row :gutter="12">
          <a-col :span="12">
            <a-form-item label="开始时间">
              <a-date-picker v-model:value="settingsForm.startAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="截止时间">
              <a-date-picker v-model:value="settingsForm.endAt" show-time style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="提醒分钟数">
              <a-input-number v-model:value="settingsForm.remindBeforeMinutes" :min="0" style="width: 100%" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="比赛时间">
              <a-input v-model:value="settingsForm.competitionTime" />
            </a-form-item>
          </a-col>
          <a-col :span="24">
            <a-form-item label="比赛地点">
              <a-input v-model:value="settingsForm.competitionVenue" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="提醒短信模板 CODE">
              <a-input v-model:value="settingsForm.smsRemindTemplate" />
            </a-form-item>
          </a-col>
          <a-col :span="12">
            <a-form-item label="结果短信模板 CODE">
              <a-input v-model:value="settingsForm.smsResultTemplate" />
            </a-form-item>
          </a-col>
        </a-row>
      </a-form>
    </a-modal>

    <!-- 抽签记录 -->
    <a-drawer v-model:open="detailOpen" :title="`抽签记录 · ${detail?.eventName || ''}`" width="980">
      <a-spin :spinning="detailLoading">
        <template v-if="detail">
          <div class="filter-bar" style="justify-content: space-between">
            <a-space wrap>
              <a-tag :color="detail.source === 'event' ? 'blue' : 'purple'">{{ labelOf(LOTTERY_SOURCE_LABELS, detail.source) }}</a-tag>
              <span class="muted">已抽 {{ drawnCount(detail) }}/{{ totalCount(detail) }}</span>
            </a-space>
            <a-space>
              <a-button size="small" @click="copyLink(detail)">复制抽签链接</a-button>
              <template v-if="auth.isAdmin">
                <a-button size="small" @click="openSettings(detail)">设置</a-button>
                <a-button v-if="totalCount(detail) - drawnCount(detail) > 0" size="small" @click="autoDraw(detail)">自动分配</a-button>
                <a-button size="small" @click="exportSession(detail)">导出结果</a-button>
              </template>
              <a-button size="small" @click="reloadDetail">刷新</a-button>
            </a-space>
          </div>

          <div class="detail-grid">
            <div class="detail-item"><span class="label">赛事 / 抽签名称</span><span class="value">{{ detail.eventName || '-' }}</span></div>
            <div class="detail-item"><span class="label">关联赛事 ID</span><span class="value mono">{{ detail.eventId || '-' }}</span></div>
            <div class="detail-item"><span class="label">抽签链接</span><span class="value mono">{{ h5Url('lottery', detail.linkToken) || '-' }}</span></div>
            <div class="detail-item"><span class="label">抽签时间窗口</span><span class="value">{{ formatTime(detail.startAt) }} ~ {{ formatTime(detail.endAt) }}</span></div>
            <div class="detail-item"><span class="label">截止前提醒</span><span class="value">{{ detail.remindBeforeMinutes ?? 0 }} 分钟</span></div>
            <div class="detail-item"><span class="label">比赛时间 / 地点</span><span class="value">{{ detail.competitionTime || '-' }} / {{ detail.competitionVenue || '-' }}</span></div>
            <div class="detail-item"><span class="label">提醒短信模板</span><span class="value mono">{{ detail.smsRemindTemplate || '-' }}</span></div>
            <div class="detail-item"><span class="label">结果短信模板</span><span class="value mono">{{ detail.smsResultTemplate || '-' }}</span></div>
            <div class="detail-item"><span class="label">创建时间</span><span class="value">{{ formatTime(detail.createdAt) }}</span></div>
            <div class="detail-item"><span class="label">更新时间</span><span class="value">{{ formatTime(detail.updatedAt) }}</span></div>
          </div>

          <div class="section-title">分组配置</div>
          <a-table :columns="groupColumns" :data-source="detail.groups ?? []" :pagination="false" row-key="id" size="small">
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'genre'">{{ labelOf(DANCE_TYPE_LABELS, record.genre) }}</template>
              <template v-else-if="column.key === 'filled'">{{ groupFilled(record) }}</template>
            </template>
          </a-table>

          <div class="section-title">抽签条目</div>
          <a-table :columns="entryColumns" :data-source="detail.entries ?? []" :pagination="false" row-key="id" size="small" :scroll="{ y: 420 }">
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'genre'">{{ labelOf(DANCE_TYPE_LABELS, record.genre) }}</template>
              <template v-else-if="column.key === 'slotNo'">{{ isDrawn(record) ? record.slotNo : '-' }}</template>
              <template v-else-if="column.key === 'groupLetter'">{{ record.groupLetter || '-' }}</template>
              <template v-else-if="column.key === 'method'">
                <template v-if="isDrawn(record)">
                  <a-tag :color="record.autoDrawn ? 'blue' : 'green'">{{ record.autoDrawn ? '自动' : '手动' }}</a-tag>
                </template>
                <a-tag v-else color="warning">未抽</a-tag>
              </template>
              <template v-else-if="column.key === 'drawnAt'">{{ formatTime(record.drawnAt) }}</template>
              <template v-else-if="column.key === 'action'">
                <a-button
                  v-if="auth.isAdmin && !isDrawn(record)"
                  type="link"
                  size="small"
                  @click="openDraw(record)"
                >手动抽签</a-button>
                <span v-else class="muted">-</span>
              </template>
            </template>
          </a-table>
        </template>
      </a-spin>
    </a-drawer>

    <a-modal v-model:open="drawOpen" :title="`手动抽签 · ${drawEntry?.nameSnapshot || ''}`" @ok="submitDraw">
      <a-form layout="vertical">
        <a-form-item label="选择分组">
          <a-select v-model:value="drawGroupLetter" :options="drawGroupOptions()" />
        </a-form-item>
        <div class="muted">不指定分组时，系统自动选择有容量的分组分配槽位。</div>
      </a-form>
    </a-modal>
  </div>
</template>

<style scoped>
/* 单行省略，避免长文本把列宽撑变形 */
.cell-ellipsis {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.cell-nowrap {
  display: inline-block;
  white-space: nowrap;
}
.name-primary {
  font-weight: 500;
  line-height: 1.5;
}
.lottery-table :deep(.ant-table-cell) {
  vertical-align: middle;
}
</style>
