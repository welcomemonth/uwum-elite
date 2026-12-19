<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import {
  services,
  type eventv1_Event,
  type institutionv1_Institution,
  type institutionv1_InstitutionStudentClaim,
} from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { celEq, celKeyword, joinFilter } from '../../utils/filter'
import {
  CLAIM_STATUS_COLORS,
  CLAIM_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const events = ref<eventv1_Event[]>([])
const institutions = ref<institutionv1_Institution[]>([])
const status = ref<string | undefined>()
const eventId = ref<string | undefined>()
const institutionId = ref<string | undefined>()
const keyword = ref('')

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<institutionv1_InstitutionStudentClaim>(
  async (pageToken) => {
    const res = await services.institutionClaim.ListInstitutionStudentClaims({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celEq('status', status.value),
        celEq('event_id', eventId.value),
        celEq('institution_id', institutionId.value),
        celKeyword(['name_snapshot', 'player_id'], keyword.value),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.claims ?? [], nextPageToken: res.nextPageToken }
  },
)

async function loadRefs() {
  const [eventRes, instRes] = await Promise.all([
    services.event.ListEvents({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'created_at desc' }),
    services.institution.ListInstitutions({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'name' }),
  ])
  events.value = eventRes.events ?? []
  institutions.value = instRes.institutions ?? []
}

onMounted(async () => {
  await Promise.all([loadRefs(), load()])
})

const eventName = (id?: string) => events.value.find((e) => e.id === id)?.name || id || '-'
const institutionName = (id?: string) => institutions.value.find((i) => i.id === id)?.name || id || '-'

const columns = [
  { title: '机构', dataIndex: 'institutionId', key: 'institutionId' },
  { title: '赛事', dataIndex: 'eventId', key: 'eventId' },
  { title: '选手姓名', dataIndex: 'nameSnapshot', key: 'nameSnapshot', width: 120 },
  { title: '选手 ID', dataIndex: 'playerId', key: 'playerId' },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '审核时间', dataIndex: 'reviewedAt', key: 'reviewedAt', width: 150 },
  { title: '驳回原因', dataIndex: 'rejectReason', key: 'rejectReason' },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '操作', key: 'action', width: 140 },
]

async function approve(record: institutionv1_InstitutionStudentClaim) {
  if (!record.id) return
  Modal.confirm({
    title: '通过认领申请',
    content: `确定通过「${record.nameSnapshot}」的认领申请吗？通过后将写入机构归属。`,
    okText: '通过',
    cancelText: '取消',
    onOk: async () => {
      await services.institutionClaim.ApproveInstitutionStudentClaim({ id: record.id as string })
      message.success('已通过')
      await load()
    },
  })
}

const rejectOpen = ref(false)
const rejectForm = reactive({ id: '', reason: '' })

function openReject(record: institutionv1_InstitutionStudentClaim) {
  if (!record.id) return
  rejectForm.id = record.id
  rejectForm.reason = ''
  rejectOpen.value = true
}

async function reject() {
  if (!rejectForm.reason.trim()) {
    message.warning('请填写驳回原因')
    return
  }
  await services.institutionClaim.RejectInstitutionStudentClaim({
    id: rejectForm.id,
    rejectReason: rejectForm.reason.trim(),
  })
  message.success('已驳回')
  rejectOpen.value = false
  await load()
}
</script>

<template>
  <div>
    <PageHeader title="认领审核" subtitle="审核机构提交的学生认领申请。" />

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select
            v-model:value="institutionId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="机构"
            style="width: 200px"
            :options="institutions.map((i) => ({ label: i.name, value: i.id }))"
          />
          <a-select
            v-model:value="eventId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="赛事"
            style="width: 200px"
            :options="events.map((e) => ({ label: e.name, value: e.id }))"
          />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 130px" :options="toOptions(CLAIM_STATUS_LABELS)" />
          <a-input v-model:value="keyword" allow-clear placeholder="选手姓名 / ID" style="width: 180px" @press-enter="reload" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'institutionId'">{{ institutionName(record.institutionId) }}</template>
            <template v-else-if="column.key === 'eventId'">{{ eventName(record.eventId) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(CLAIM_STATUS_COLORS, record.status)">{{ labelOf(CLAIM_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'playerId'"><span class="mono">{{ record.playerId }}</span></template>
            <template v-else-if="column.key === 'reviewedAt'">{{ formatTime(record.reviewedAt) }}</template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space v-if="record.status === 'pending'" :size="4">
                <a-button type="link" size="small" @click="approve(record)">通过</a-button>
                <a-button type="link" size="small" danger @click="openReject(record)">驳回</a-button>
              </a-space>
              <span v-else class="muted">-</span>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="rejectOpen" title="驳回认领申请" :ok-button-props="{ danger: true }" ok-text="驳回" @ok="reject">
      <a-form layout="vertical">
        <a-form-item label="驳回原因" required>
          <a-textarea v-model:value="rejectForm.reason" :rows="3" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
