<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import { services, type eventv1_Event, type eventv1_EventGroup, type playerv1_Player, type registrationv1_Registration, type userv1_User } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import { loadAllPlayers, loadAllUsers, playerLabel, userLabel } from '../../utils/lookups'
import {
  DANCE_TYPE_LABELS,
  GROUP_LEVELS,
  REGISTRATION_STATUS_COLORS,
  REGISTRATION_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const events = ref<eventv1_Event[]>([])
const eventId = ref<string | undefined>()
const status = ref<string | undefined>()
const source = ref<string | undefined>()
const level = ref<string | undefined>()
const danceType = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<registrationv1_Registration>(
  async (pageToken) => {
    const res = await services.registration.ListRegistrations({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celEq('event_id', eventId.value),
        celEq('status', status.value),
        celEq('source', source.value),
        celEq('level', level.value),
        celEq('dance_type', danceType.value),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.registrations ?? [], nextPageToken: res.nextPageToken }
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

const columns = [
  { title: '赛事', dataIndex: 'eventId', key: 'eventId' },
  { title: '组别', key: 'group', width: 130 },
  { title: '选手 ID', dataIndex: 'playerId', key: 'playerId', width: 140 },
  { title: '联系电话', dataIndex: 'contactPhone', key: 'contactPhone', width: 130 },
  { title: '来源', dataIndex: 'source', key: 'source', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 140 },
  { title: '操作', key: 'action', width: 230 },
]

const eventName = (id?: string) => events.value.find((e) => e.id === id)?.name || id || '-'

const createOpen = ref(false)
const groups = ref<eventv1_EventGroup[]>([])
const players = ref<playerv1_Player[]>([])
const users = ref<userv1_User[]>([])
const optionsLoading = ref(false)
const createForm = reactive({
  eventId: undefined as string | undefined,
  groupId: undefined as string | undefined,
  playerId: undefined as string | undefined,
  userId: undefined as string | undefined,
  contactPhone: '',
  source: 'manual',
})

async function onEventChange(id: string) {
  createForm.eventId = id
  createForm.groupId = undefined
  groups.value = []
  if (id) {
    groups.value = await services.eventGroup.ListEventGroups({ eventId: id }).then((res) => res.groups ?? [])
  }
}

async function loadCreateOptions() {
  if (players.value.length || optionsLoading.value) return
  optionsLoading.value = true
  try {
    const [playerList, userList] = await Promise.all([loadAllPlayers(), loadAllUsers()])
    players.value = playerList
    users.value = userList
  } finally {
    optionsLoading.value = false
  }
}

async function createRegistration() {
  if (!createForm.eventId || !createForm.groupId || !createForm.playerId) {
    message.warning('请选择赛事、组别与选手')
    return
  }
  await services.registration.CreateRegistration({
    eventId: createForm.eventId,
    groupId: createForm.groupId,
    playerId: createForm.playerId,
    userId: createForm.userId || undefined,
    contactPhone: createForm.contactPhone.trim() || undefined,
    source: createForm.source,
  })
  message.success('报名已创建')
  createOpen.value = false
  await load()
}

function openCreate() {
  createForm.eventId = undefined
  createForm.groupId = undefined
  createForm.playerId = undefined
  createForm.userId = undefined
  createForm.contactPhone = ''
  createForm.source = 'manual'
  groups.value = []
  createOpen.value = true
  void loadCreateOptions()
}

function confirmAction(record: registrationv1_Registration, action: 'confirm' | 'cancel' | 'withdraw') {
  if (!record.id) return
  const labels = { confirm: '确认报名', cancel: '取消报名', withdraw: '退赛' }
  Modal.confirm({
    title: labels[action],
    content: `确定对该报名执行「${labels[action]}」操作吗？`,
    okText: '确认',
    cancelText: '取消',
    okButtonProps: { danger: action !== 'confirm' },
    onOk: async () => {
      if (action === 'confirm') await services.registration.ConfirmRegistration({ id: record.id as string })
      if (action === 'cancel') await services.registration.CancelRegistration({ id: record.id as string })
      if (action === 'withdraw') await services.registration.WithdrawRegistration({ id: record.id as string })
      message.success('操作成功')
      await load()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="报名管理" subtitle="查看全部报名，支持人工创建、确认、取消与退赛。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          新建人工报名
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
            placeholder="赛事"
            style="width: 220px"
            :options="events.map((e) => ({ label: e.name, value: e.id }))"
          />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 130px" :options="toOptions(REGISTRATION_STATUS_LABELS)" />
          <a-select v-model:value="source" allow-clear placeholder="来源" style="width: 120px" :options="toOptions({ miniapp: '小程序', manual: '后台人工' })" />
          <a-select v-model:value="level" allow-clear placeholder="组别" style="width: 100px" :options="GROUP_LEVELS.map((v) => ({ label: v, value: v }))" />
          <a-select v-model:value="danceType" allow-clear placeholder="舞种" style="width: 120px" :options="toOptions(DANCE_TYPE_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'eventId'">{{ eventName(record.eventId) }}</template>
            <template v-else-if="column.key === 'group'">{{ record.level }} · {{ labelOf(DANCE_TYPE_LABELS, record.danceType) }}</template>
            <template v-else-if="column.key === 'source'">{{ labelOf({ miniapp: '小程序', manual: '后台人工' }, record.source) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(REGISTRATION_STATUS_COLORS, record.status)">{{ labelOf(REGISTRATION_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4">
                <a-button v-if="auth.isAdmin && record.status === 'pending_payment'" type="link" size="small" @click="confirmAction(record, 'confirm')">确认</a-button>
                <a-button v-if="auth.isAdmin && ['pending_payment', 'active'].includes(record.status || '')" type="link" size="small" danger @click="confirmAction(record, 'cancel')">取消</a-button>
                <a-button v-if="auth.isAdmin && record.status === 'active'" type="link" size="small" danger @click="confirmAction(record, 'withdraw')">退赛</a-button>
                <span v-if="!auth.isAdmin" class="muted">只读</span>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="createOpen" title="新建人工报名" @ok="createRegistration">
      <a-form layout="vertical">
        <a-form-item label="赛事" required>
          <a-select
            :value="createForm.eventId"
            show-search
            option-filter-prop="label"
            :options="events.map((e) => ({ label: e.name, value: e.id }))"
            @change="onEventChange"
          />
        </a-form-item>
        <a-form-item label="组别" required>
          <a-select
            v-model:value="createForm.groupId"
            :options="groups.map((g) => ({ label: `${g.level} · ${labelOf(DANCE_TYPE_LABELS, g.danceType)}（剩余 ${g.remaining}）`, value: g.id, disabled: !g.enabled }))"
          />
        </a-form-item>
        <a-form-item label="选手" required>
          <a-select
            v-model:value="createForm.playerId"
            show-search
            option-filter-prop="label"
            :loading="optionsLoading"
            placeholder="搜索并选择选手（可先在「选手管理」中创建档案）"
            :options="players.map((p) => ({ label: playerLabel(p), value: p.id }))"
          />
        </a-form-item>
        <a-form-item label="提交人用户（选填）">
          <a-select
            v-model:value="createForm.userId"
            allow-clear
            show-search
            option-filter-prop="label"
            :loading="optionsLoading"
            placeholder="搜索并选择用户"
            :options="users.map((u) => ({ label: userLabel(u), value: u.id }))"
          />
        </a-form-item>
        <a-form-item label="联系电话">
          <a-input v-model:value="createForm.contactPhone" />
        </a-form-item>
        <a-form-item label="来源">
          <a-select v-model:value="createForm.source" :options="toOptions({ manual: '后台人工', miniapp: '小程序' })" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
