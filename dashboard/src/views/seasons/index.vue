<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import dayjs, { type Dayjs } from 'dayjs'
import { services, type seasonv1_Season } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatDate, formatTime } from '../../utils/format'
import {
  SEASON_STATUS_COLORS,
  SEASON_STATUS_LABELS,
  colorOf,
  labelOf,
} from '../../utils/labels'

const auth = useAuthStore()
const { rows, loading, pageIndex, hasPrev, hasNext, load, next, prev } = usePagedList<seasonv1_Season>(
  async (pageToken) => {
    const res = await services.season.ListSeasons({
      pageSize: 20,
      pageToken,
      filter: undefined,
      orderBy: 'start_date desc',
    })
    return { rows: res.seasons ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '赛季名称', dataIndex: 'name', key: 'name' },
  { title: '开始日期', dataIndex: 'startDate', key: 'startDate', width: 120 },
  { title: '结束日期', dataIndex: 'endDate', key: 'endDate', width: 120 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '归档时间', dataIndex: 'archivedAt', key: 'archivedAt', width: 150 },
  { title: '操作', key: 'action', width: 320 },
]

const modalOpen = ref(false)
const editing = ref<seasonv1_Season | undefined>()
const form = reactive({
  name: '',
  startDate: undefined as Dayjs | undefined,
  endDate: undefined as Dayjs | undefined,
})

function openCreate() {
  editing.value = undefined
  form.name = ''
  form.startDate = undefined
  form.endDate = undefined
  modalOpen.value = true
}

function openEdit(record: seasonv1_Season) {
  editing.value = record
  form.name = record.name || ''
  form.startDate = record.startDate ? dayjs(record.startDate) : undefined
  form.endDate = record.endDate ? dayjs(record.endDate) : undefined
  modalOpen.value = true
}

function iso(v?: Dayjs) {
  return v ? v.format('YYYY-MM-DDTHH:mm:ssZ') : undefined
}

async function submit() {
  if (!form.name.trim()) {
    message.warning('请输入赛季名称')
    return
  }
  if (editing.value?.id) {
    await services.season.UpdateSeason({
      id: editing.value.id,
      season: {
        ...editing.value,
        id: editing.value.id,
        name: form.name.trim(),
        startDate: iso(form.startDate),
        endDate: iso(form.endDate),
      },
      updateMask: undefined,
    })
    message.success('更新成功')
  } else {
    await services.season.CreateSeason({
      season: {
        id: undefined,
        name: form.name.trim(),
        startDate: iso(form.startDate),
        endDate: iso(form.endDate),
        status: undefined,
        groupRules: undefined,
        archivedAt: undefined,
        createdAt: undefined,
        updatedAt: undefined,
      },
    })
    message.success('创建成功')
  }
  modalOpen.value = false
  await load()
}

function activate(record: seasonv1_Season) {
  if (!record.id) return
  Modal.confirm({
    title: '启用赛季',
    content: `启用「${record.name}」后原进行中赛季将自动归档，是否继续？`,
    okText: '启用',
    cancelText: '取消',
    onOk: async () => {
      await services.season.ActivateSeason({ id: record.id as string })
      message.success('已启用')
      await load()
    },
  })
}

function archive(record: seasonv1_Season) {
  if (!record.id) return
  Modal.confirm({
    title: '归档赛季',
    content: `确定归档「${record.name}」吗？归档后榜单冻结为历史。`,
    okText: '归档',
    cancelText: '取消',
    onOk: async () => {
      await services.season.ArchiveSeason({ id: record.id as string })
      message.success('已归档')
      await load()
    },
  })
}

function remove(record: seasonv1_Season) {
  if (!record.id) return
  Modal.confirm({
    title: '删除赛季',
    content: `确定删除「${record.name}」吗？`,
    okText: '删除',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.season.DeleteSeason({ id: record.id as string })
      message.success('删除成功')
      await load()
    },
  })
}

// 赛季级规则配置
const rulesOpen = ref(false)
const rulesSeason = ref<seasonv1_Season | undefined>()
const rulesLoading = ref(false)
const rulesSaving = ref(false)
const scoreRules = ref('')
const prizeRules = ref('')
const scoreSource = ref('')
const prizeSource = ref('')

async function openRules(record: seasonv1_Season) {
  if (!record.id) return
  rulesSeason.value = record
  rulesOpen.value = true
  rulesLoading.value = true
  try {
    const [scoreRes, prizeRes] = await Promise.all([
      services.ranking.GetSeasonScoreRules({ id: record.id }),
      services.ranking.GetSeasonPrizeRules({ id: record.id }),
    ])
    scoreRules.value = scoreRes.scoreRules || ''
    prizeRules.value = prizeRes.prizeRules || ''
    scoreSource.value = scoreRes.source || ''
    prizeSource.value = prizeRes.source || ''
  } finally {
    rulesLoading.value = false
  }
}

function validateJson(text: string, label: string) {
  try {
    JSON.parse(text)
    return true
  } catch {
    message.warning(`${label} 不是合法 JSON`)
    return false
  }
}

async function saveScoreRules() {
  if (!rulesSeason.value?.id) return
  if (!validateJson(scoreRules.value, '积分规则')) return
  rulesSaving.value = true
  try {
    await services.ranking.UpdateSeasonScoreRules({ id: rulesSeason.value.id, scoreRules: scoreRules.value })
    message.success('积分规则已保存')
  } finally {
    rulesSaving.value = false
  }
}

async function savePrizeRules() {
  if (!rulesSeason.value?.id) return
  if (!validateJson(prizeRules.value, '奖金规则')) return
  rulesSaving.value = true
  try {
    await services.ranking.UpdateSeasonPrizeRules({ id: rulesSeason.value.id, prizeRules: prizeRules.value })
    message.success('奖金规则已保存')
  } finally {
    rulesSaving.value = false
  }
}
</script>

<template>
  <div>
    <PageHeader title="赛季管理" subtitle="维护赛季周期，支持启用/归档与赛季级积分、奖金规则配置。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建赛季
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'startDate'">{{ formatDate(record.startDate) }}</template>
            <template v-else-if="column.key === 'endDate'">{{ formatDate(record.endDate) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(SEASON_STATUS_COLORS, record.status)">{{ labelOf(SEASON_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'archivedAt'">{{ formatTime(record.archivedAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4" wrap>
                <a-button v-if="auth.isAdmin" type="link" size="small" @click="openRules(record)">规则配置</a-button>
                <template v-if="auth.isAdmin">
                  <a-button type="link" size="small" @click="openEdit(record)">编辑</a-button>
                  <a-button v-if="record.status !== 'active'" type="link" size="small" @click="activate(record)">启用</a-button>
                  <a-button v-if="record.status === 'active'" type="link" size="small" @click="archive(record)">归档</a-button>
                  <a-button type="link" size="small" danger @click="remove(record)">删除</a-button>
                </template>
                <span v-if="!auth.isAdmin" class="muted">只读</span>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="modalOpen" :title="editing ? '编辑赛季' : '新建赛季'" @ok="submit">
      <a-form layout="vertical">
        <a-form-item label="赛季名称" required><a-input v-model:value="form.name" placeholder="如 2026 赛季" /></a-form-item>
        <a-row :gutter="12">
          <a-col :span="12"><a-form-item label="开始日期"><a-date-picker v-model:value="form.startDate" style="width: 100%" /></a-form-item></a-col>
          <a-col :span="12"><a-form-item label="结束日期"><a-date-picker v-model:value="form.endDate" style="width: 100%" /></a-form-item></a-col>
        </a-row>
      </a-form>
    </a-modal>

    <a-drawer v-model:open="rulesOpen" :title="`规则配置 · ${rulesSeason?.name || ''}`" width="680">
      <a-spin :spinning="rulesLoading">
        <div class="section-title">积分规则（来源：{{ scoreSource || '-' }}）</div>
        <a-form-item>
          <a-textarea v-model:value="scoreRules" :rows="10" class="mono" />
        </a-form-item>
        <a-button type="primary" :loading="rulesSaving" style="margin-bottom: 20px" @click="saveScoreRules">保存积分规则</a-button>

        <div class="section-title">奖金规则（来源：{{ prizeSource || '-' }}，金额单位：分）</div>
        <a-form-item>
          <a-textarea v-model:value="prizeRules" :rows="10" class="mono" />
        </a-form-item>
        <a-button type="primary" :loading="rulesSaving" @click="savePrizeRules">保存奖金规则</a-button>
      </a-spin>
    </a-drawer>
  </div>
</template>
