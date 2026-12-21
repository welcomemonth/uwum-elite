<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import {
  services,
  type eventv1_Event,
  type institutionv1_Institution,
  type institutionv1_EventStudentInstitution,
  type playerv1_Player,
} from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import { loadAllPlayers, playerLabel } from '../../utils/lookups'
import {
  ATTRIBUTION_SOURCE_LABELS,
  ATTRIBUTION_STATUS_LABELS,
  labelOf,
  toOptions,
} from '../../utils/labels'

const events = ref<eventv1_Event[]>([])
const institutions = ref<institutionv1_Institution[]>([])
const players = ref<playerv1_Player[]>([])
const eventId = ref<string | undefined>()
const institutionId = ref<string | undefined>()
const status = ref<string | undefined>()
const playerId = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<institutionv1_EventStudentInstitution>(
  async (pageToken) => {
    const res = await services.institutionAttribution.ListEventStudentInstitutions({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celEq('event_id', eventId.value),
        celEq('institution_id', institutionId.value),
        celEq('status', status.value),
        celEq('player_id', playerId.value),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.attributions ?? [], nextPageToken: res.nextPageToken }
  },
)

async function loadRefs() {
  const [eventRes, instRes, playerList] = await Promise.all([
    services.event.ListEvents({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'created_at desc' }),
    services.institution.ListInstitutions({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'name' }),
    loadAllPlayers(),
  ])
  events.value = eventRes.events ?? []
  institutions.value = instRes.institutions ?? []
  players.value = playerList
}

onMounted(async () => {
  await Promise.all([loadRefs(), load()])
})

const eventName = (id?: string) => events.value.find((e) => e.id === id)?.name || id || '-'
const institutionName = (id?: string) => institutions.value.find((i) => i.id === id)?.name || id || '-'
const playerName = (id?: string) => {
  const p = players.value.find((x) => x.id === id)
  return p ? playerLabel(p) : id || '-'
}

const columns = [
  { title: '赛事', dataIndex: 'eventId', key: 'eventId' },
  { title: '选手 ID', dataIndex: 'playerId', key: 'playerId' },
  { title: '机构', dataIndex: 'institutionId', key: 'institutionId' },
  { title: '来源', dataIndex: 'source', key: 'source', width: 110 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
  { title: '撤销时间', dataIndex: 'revokedAt', key: 'revokedAt', width: 150 },
  { title: '撤销原因', dataIndex: 'revokeReason', key: 'revokeReason' },
  { title: '操作', key: 'action', width: 150 },
]

const assignOpen = ref(false)
const assignForm = reactive({
  eventId: undefined as string | undefined,
  playerId: undefined as string | undefined,
  institutionId: undefined as string | undefined,
})

function openAssign() {
  assignForm.eventId = undefined
  assignForm.playerId = undefined
  assignForm.institutionId = undefined
  assignOpen.value = true
}

async function assign() {
  if (!assignForm.eventId || !assignForm.playerId || !assignForm.institutionId) {
    message.warning('请选择赛事、选手与机构')
    return
  }
  await services.institutionAttribution.AssignEventStudentInstitution({
    eventId: assignForm.eventId,
    playerId: assignForm.playerId,
    institutionId: assignForm.institutionId,
  })
  message.success('已指定归属')
  assignOpen.value = false
  await load()
}

const revokeOpen = ref(false)
const revokeForm = reactive({ id: '', reason: '' })

function openRevoke(record: institutionv1_EventStudentInstitution) {
  if (!record.id) return
  revokeForm.id = record.id
  revokeForm.reason = ''
  revokeOpen.value = true
}

async function revoke() {
  await services.institutionAttribution.RevokeEventStudentInstitution({
    id: revokeForm.id,
    reason: revokeForm.reason.trim(),
  })
  message.success('已撤销归属')
  revokeOpen.value = false
  await load()
}

const changeOpen = ref(false)
const changeForm = reactive({
  eventId: '',
  playerId: '',
  institutionId: undefined as string | undefined,
  reason: '',
})

function openChange(record: institutionv1_EventStudentInstitution) {
  changeForm.eventId = record.eventId || ''
  changeForm.playerId = record.playerId || ''
  changeForm.institutionId = undefined
  changeForm.reason = ''
  changeOpen.value = true
}

async function change() {
  if (!changeForm.institutionId) {
    message.warning('请选择新机构')
    return
  }
  await services.institutionAttribution.ChangeEventStudentInstitution({
    eventId: changeForm.eventId,
    playerId: changeForm.playerId,
    institutionId: changeForm.institutionId,
    reason: changeForm.reason.trim(),
  })
  message.success('已更换机构')
  changeOpen.value = false
  await load()
}

function confirmRevoke(record: institutionv1_EventStudentInstitution) {
  Modal.confirm({
    title: '撤销机构归属',
    content: `确定撤销选手 ${playerName(record.playerId)} 的当前机构归属吗？`,
    okText: '下一步',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: () => openRevoke(record),
  })
}
</script>

<template>
  <div>
    <PageHeader title="机构归属" subtitle="维护赛事 × 选手的机构归属（同一赛事同一选手仅一条生效归属）。">
      <template #extra>
        <a-button type="primary" @click="openAssign">
          <template #icon><PlusOutlined /></template>
          指定归属
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="eventId" allow-clear show-search option-filter-prop="label" placeholder="赛事" style="width: 200px" :options="events.map((e) => ({ label: e.name, value: e.id }))" />
          <a-select v-model:value="institutionId" allow-clear show-search option-filter-prop="label" placeholder="机构" style="width: 200px" :options="institutions.map((i) => ({ label: i.name, value: i.id }))" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 110px" :options="toOptions(ATTRIBUTION_STATUS_LABELS)" />
          <a-select
            v-model:value="playerId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="选手"
            style="width: 240px"
            :options="players.map((p) => ({ label: playerLabel(p), value: p.id }))"
          />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'eventId'">{{ eventName(record.eventId) }}</template>
            <template v-else-if="column.key === 'institutionId'">{{ institutionName(record.institutionId) }}</template>
            <template v-else-if="column.key === 'playerId'">{{ playerName(record.playerId) }}</template>
            <template v-else-if="column.key === 'source'">{{ labelOf(ATTRIBUTION_SOURCE_LABELS, record.source) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="record.status === 'active' ? 'success' : 'default'">{{ labelOf(ATTRIBUTION_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'revokedAt'">{{ formatTime(record.revokedAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space v-if="record.status === 'active'" :size="4">
                <a-button type="link" size="small" @click="openChange(record)">换机构</a-button>
                <a-button type="link" size="small" danger @click="confirmRevoke(record)">撤销</a-button>
              </a-space>
              <span v-else class="muted">-</span>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="assignOpen" title="指定机构归属" @ok="assign">
      <a-form layout="vertical">
        <a-form-item label="赛事" required>
          <a-select v-model:value="assignForm.eventId" show-search option-filter-prop="label" :options="events.map((e) => ({ label: e.name, value: e.id }))" />
        </a-form-item>
        <a-form-item label="选手" required>
          <a-select
            v-model:value="assignForm.playerId"
            show-search
            option-filter-prop="label"
            placeholder="搜索并选择选手"
            :options="players.map((p) => ({ label: playerLabel(p), value: p.id }))"
          />
        </a-form-item>
        <a-form-item label="机构" required>
          <a-select v-model:value="assignForm.institutionId" show-search option-filter-prop="label" :options="institutions.map((i) => ({ label: i.name, value: i.id }))" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="revokeOpen" title="撤销归属" :ok-button-props="{ danger: true }" ok-text="撤销" @ok="revoke">
      <a-form layout="vertical">
        <a-form-item label="撤销原因">
          <a-textarea v-model:value="revokeForm.reason" :rows="3" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="changeOpen" title="更换机构" @ok="change">
      <a-form layout="vertical">
        <a-form-item label="赛事"><a-input :value="eventName(changeForm.eventId)" disabled /></a-form-item>
        <a-form-item label="选手"><a-input :value="playerName(changeForm.playerId)" disabled /></a-form-item>
        <a-form-item label="新机构" required>
          <a-select v-model:value="changeForm.institutionId" show-search option-filter-prop="label" :options="institutions.map((i) => ({ label: i.name, value: i.id }))" />
        </a-form-item>
        <a-form-item label="变更原因"><a-textarea v-model:value="changeForm.reason" :rows="2" /></a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
