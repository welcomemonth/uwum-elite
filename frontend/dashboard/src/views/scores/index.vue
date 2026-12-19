<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { message } from 'ant-design-vue'
import {
  services,
  type eventv1_Event,
  type rankingv1_Result,
} from '../../services'
import { useAuthStore } from '../../stores/auth'
import { downloadFile, postJson, uploadMultipart } from '../../services/request'
import PageHeader from '../../components/PageHeader.vue'
import { formatMoney } from '../../utils/format'
import {
  AWARD_LABELS,
  DANCE_TYPE_LABELS,
  GROUP_LEVELS,
  RESULT_STATUS_LABELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

type ScoreImportRow = {
  rowNo: number
  name: string
  idCardNo: string
  idCardMasked: string
  idType: string
  award: string
  awardLabel: string
  advancedToFinal: boolean
  remark: string
  matchStatus: string
  playerId: string
  playerNo: string
  error: string
  warnings: string[]
}

type ScoreImportPreview = {
  totalRows: number
  matched: number
  created: number
  errorCount: number
  canImport: boolean
  errors: string[]
  warnings: string[]
  importBatch: string
  rows: ScoreImportRow[]
}

const auth = useAuthStore()
const events = ref<eventv1_Event[]>([])
const eventId = ref<string | undefined>()
const level = ref<string | undefined>()
const danceType = ref<string | undefined>()
const results = ref<rankingv1_Result[]>([])
const loading = ref(false)

async function loadEvents() {
  const res = await services.event.ListEvents({
    pageSize: 100,
    pageToken: undefined,
    filter: undefined,
    orderBy: 'created_at desc',
  })
  events.value = res.events ?? []
}

async function loadResults() {
  if (!eventId.value) {
    results.value = []
    return
  }
  loading.value = true
  try {
    const res = await services.ranking.ListResults({
      eventId: eventId.value,
      boardId: undefined,
      seasonId: undefined,
      level: level.value,
      danceType: danceType.value,
      status: undefined,
    })
    results.value = res.results ?? []
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  await loadEvents()
  if (events.value.length) {
    eventId.value = events.value[0].id
    await loadResults()
  }
})

const columns = [
  { title: '选手 ID', dataIndex: 'playerId', key: 'playerId', width: 130 },
  { title: '机构', dataIndex: 'institutionNameSnapshot', key: 'institutionNameSnapshot' },
  { title: '奖项', dataIndex: 'award', key: 'award', width: 100 },
  { title: '常规总分', dataIndex: 'regularTotal', key: 'regularTotal', width: 90 },
  { title: '决赛总分', dataIndex: 'finalTotal', key: 'finalTotal', width: 90 },
  { title: '积分', dataIndex: 'points', key: 'points', width: 70 },
  { title: '奖金', dataIndex: 'prizeAmount', key: 'prizeAmount', width: 100 },
  { title: '晋级', dataIndex: 'advancedToFinal', key: 'advancedToFinal', width: 70 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '备注', dataIndex: 'remark', key: 'remark' },
  { title: '操作', key: 'action', width: 90 },
]

// 成绩纠错
const correctOpen = ref(false)
const correctForm = reactive({
  id: '',
  award: 'champion',
  advancedToFinal: false,
  remark: '',
  regularTotal: undefined as number | undefined,
  finalTotal: undefined as number | undefined,
  scores: [] as Array<{ round: string | undefined; judgeNo: number | undefined; score: number | undefined }>,
})

function openCorrect(record: rankingv1_Result) {
  if (!record.id) return
  correctForm.id = record.id
  correctForm.award = record.award || 'champion'
  correctForm.advancedToFinal = Boolean(record.advancedToFinal)
  correctForm.remark = record.remark || ''
  correctForm.regularTotal = record.regularTotal
  correctForm.finalTotal = record.finalTotal
  correctForm.scores = (record.scores ?? []).map((s) => ({
    round: s.round,
    judgeNo: s.judgeNo,
    score: s.score,
  }))
  correctOpen.value = true
}

async function saveCorrect() {
  await services.ranking.CorrectResult({
    id: correctForm.id,
    award: correctForm.award,
    advancedToFinal: correctForm.advancedToFinal,
    remark: correctForm.remark,
    regularTotal: correctForm.regularTotal,
    finalTotal: correctForm.finalTotal,
    scores: correctForm.scores,
  })
  message.success('成绩已纠错')
  correctOpen.value = false
  await loadResults()
}

// 成绩导入
const importOpen = ref(false)
const importLevel = ref('U13')
const importDanceType = ref('classical')
const importFile = ref<File | null>(null)
const preview = ref<ScoreImportPreview | undefined>()
const previewing = ref(false)
const confirming = ref(false)

function openImport() {
  if (!eventId.value) {
    message.warning('请先选择赛事')
    return
  }
  importLevel.value = level.value || 'U13'
  importDanceType.value = danceType.value || 'classical'
  importFile.value = null
  preview.value = undefined
  importOpen.value = true
}

function onFileChange(event: Event) {
  const input = event.target as HTMLInputElement
  importFile.value = input.files?.[0] ?? null
  preview.value = undefined
}

async function downloadTemplate() {
  if (!eventId.value) return
  await downloadFile(`v1/events/${eventId.value}/scores/template`, 'score_import_template.xlsx')
  message.success('模板已下载')
}

async function doPreview() {
  if (!eventId.value || !importFile.value) {
    message.warning('请选择成绩 Excel 文件')
    return
  }
  previewing.value = true
  try {
    const form = new FormData()
    form.append('file', importFile.value)
    const qs = `level=${encodeURIComponent(importLevel.value)}&dance_type=${encodeURIComponent(importDanceType.value)}`
    preview.value = await uploadMultipart<ScoreImportPreview>(
      `v1/events/${eventId.value}/scores/import?${qs}`,
      form,
    )
  } finally {
    previewing.value = false
  }
}

async function doConfirm() {
  if (!eventId.value || !preview.value) return
  if (!preview.value.canImport) {
    message.warning('预览存在错误行，无法导入')
    return
  }
  confirming.value = true
  try {
    const qs = `level=${encodeURIComponent(importLevel.value)}&dance_type=${encodeURIComponent(importDanceType.value)}&import_batch=${encodeURIComponent(preview.value.importBatch)}`
    const body = {
      rows: preview.value.rows.map((r) => ({
        rowNo: r.rowNo,
        name: r.name,
        idCardNo: r.idCardNo,
        award: r.award,
        advancedToFinal: r.advancedToFinal,
        remark: r.remark,
      })),
    }
    await postJson(`v1/events/${eventId.value}/scores/import/confirm?${qs}`, body)
    message.success('成绩已发布')
    importOpen.value = false
    preview.value = undefined
    await loadResults()
  } finally {
    confirming.value = false
  }
}

const previewColumns = [
  { title: '行号', dataIndex: 'rowNo', key: 'rowNo', width: 60 },
  { title: '姓名', dataIndex: 'name', key: 'name', width: 90 },
  { title: '证件号', dataIndex: 'idCardMasked', key: 'idCardMasked', width: 140 },
  { title: '奖项', dataIndex: 'awardLabel', key: 'awardLabel', width: 90 },
  { title: '晋级', key: 'advancedToFinal', width: 60 },
  { title: '匹配', dataIndex: 'matchStatus', key: 'matchStatus', width: 90 },
  { title: '错误 / 备注', key: 'issue' },
]
</script>

<template>
  <div>
    <PageHeader title="成绩管理" subtitle="按赛事查看成绩、导入成绩 Excel 并对已发布成绩纠错。">
      <template #extra>
        <a-button v-if="auth.isAdmin" @click="openImport">导入成绩</a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="eventId" show-search option-filter-prop="label" placeholder="赛事" style="width: 260px" :options="events.map((e) => ({ label: e.name, value: e.id }))" @change="loadResults" />
          <a-select v-model:value="level" allow-clear placeholder="组别" style="width: 110px" :options="GROUP_LEVELS.map((v) => ({ label: v, value: v }))" @change="loadResults" />
          <a-select v-model:value="danceType" allow-clear placeholder="舞种" style="width: 130px" :options="toOptions(DANCE_TYPE_LABELS)" @change="loadResults" />
          <a-button type="primary" :loading="loading" @click="loadResults">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="results" :loading="loading" :pagination="false" row-key="id" size="middle">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'playerId'"><span class="mono">{{ record.playerId }}</span></template>
            <template v-else-if="column.key === 'award'">{{ labelOf(AWARD_LABELS, record.award) }}</template>
            <template v-else-if="column.key === 'regularTotal'">{{ record.regularTotal ?? '-' }}</template>
            <template v-else-if="column.key === 'finalTotal'">{{ record.finalTotal ?? '-' }}</template>
            <template v-else-if="column.key === 'prizeAmount'">{{ formatMoney(record.prizeAmount) }}</template>
            <template v-else-if="column.key === 'advancedToFinal'">{{ record.advancedToFinal ? '是' : '否' }}</template>
            <template v-else-if="column.key === 'status'">{{ labelOf(RESULT_STATUS_LABELS, record.status) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-button v-if="auth.isAdmin" type="link" size="small" @click="openCorrect(record)">纠错</a-button>
              <span v-else class="muted">-</span>
            </template>
          </template>
        </a-table>
      </a-card>
    </div>

    <a-modal v-model:open="correctOpen" title="成绩纠错" @ok="saveCorrect">
      <a-form layout="vertical">
        <a-form-item label="奖项">
          <a-select v-model:value="correctForm.award" :options="toOptions(AWARD_LABELS)" />
        </a-form-item>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="常规总分"><a-input-number v-model:value="correctForm.regularTotal" style="width: 100%" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="决赛总分"><a-input-number v-model:value="correctForm.finalTotal" style="width: 100%" /></a-form-item></a-col>
        </a-row>
        <a-form-item label="晋级决赛"><a-switch v-model:checked="correctForm.advancedToFinal" /></a-form-item>
        <a-form-item label="备注"><a-textarea v-model:value="correctForm.remark" :rows="2" /></a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="importOpen" title="成绩导入" width="860" :footer="null">
      <a-alert type="info" show-icon style="margin-bottom: 12px" message="先下载模板并填写成绩，上传后预览匹配结果，确认无误再发布。需先在「积分与榜单」创建对应赛季榜单。" />
      <div class="filter-bar">
        <a-select v-model:value="importLevel" style="width: 100px" :options="GROUP_LEVELS.map((v) => ({ label: v, value: v }))" />
        <a-select v-model:value="importDanceType" style="width: 130px" :options="toOptions(DANCE_TYPE_LABELS)" />
        <a-button @click="downloadTemplate">下载模板</a-button>
        <input type="file" accept=".xlsx" @change="onFileChange" />
        <a-button type="primary" :loading="previewing" @click="doPreview">上传预览</a-button>
      </div>

      <template v-if="preview">
        <a-alert
          :type="preview.errorCount > 0 ? 'error' : preview.canImport ? 'success' : 'warning'"
          show-icon
          style="margin-bottom: 12px"
        >
          <template #message>
            共 {{ preview.totalRows }} 行，匹配 {{ preview.matched }}，新建 {{ preview.created }}，错误 {{ preview.errorCount }}
          </template>
          <template v-if="preview.errors.length" #description>
            <div v-for="(err, idx) in preview.errors" :key="idx">{{ err }}</div>
          </template>
        </a-alert>
        <a-table :columns="previewColumns" :data-source="preview.rows" :pagination="false" row-key="rowNo" size="small" :scroll="{ y: 320 }">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'advancedToFinal'">{{ record.advancedToFinal ? '是' : '否' }}</template>
            <template v-else-if="column.key === 'issue'">
              <span v-if="record.error" style="color: #cf1322">{{ record.error }}</span>
              <span v-else-if="record.warnings?.length">{{ record.warnings.join('；') }}</span>
              <span v-else>-</span>
            </template>
          </template>
        </a-table>
        <div style="margin-top: 12px; text-align: right">
          <a-button type="primary" :disabled="!preview.canImport" :loading="confirming" @click="doConfirm">确认发布</a-button>
        </div>
      </template>
    </a-modal>
  </div>
</template>
