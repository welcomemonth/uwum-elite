<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import { services, type eventv1_Event, type eventv1_EventGroup, type playerv1_Player, type registrationv1_Registration, type userv1_User, type waitlistv1_Waitlist } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import { loadAllPlayers, loadAllRegistrations, loadAllUsers, playerLabel, registrationLabel, userLabel } from '../../utils/lookups'
import {
  DANCE_TYPE_LABELS,
  WAITLIST_STATUS_COLORS,
  WAITLIST_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const events = ref<eventv1_Event[]>([])
const eventId = ref<string | undefined>()
const status = ref<string | undefined>()
const danceType = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<waitlistv1_Waitlist>(
  async (pageToken) => {
    const res = await services.waitlist.ListWaitlists({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        celEq('event_id', eventId.value),
        celEq('status', status.value),
        celEq('dance_type', danceType.value),
      ]),
      orderBy: 'position_no',
    })
    return { rows: res.waitlists ?? [], nextPageToken: res.nextPageToken }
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

const columns = [
  { title: '序号', dataIndex: 'positionNo', key: 'positionNo', width: 70 },
  { title: '赛事', dataIndex: 'eventId', key: 'eventId' },
  { title: '舞种', dataIndex: 'danceType', key: 'danceType', width: 110 },
  { title: '姓名', dataIndex: 'name', key: 'name', width: 100 },
  { title: '机构', dataIndex: 'institution', key: 'institution' },
  { title: '联系电话', dataIndex: 'phone', key: 'phone', width: 130 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 140 },
  { title: '操作', key: 'action', width: 260 },
]

// 新建候补
const createOpen = ref(false)
const groups = ref<eventv1_EventGroup[]>([])
const players = ref<playerv1_Player[]>([])
const users = ref<userv1_User[]>([])
const optionsLoading = ref(false)
const playerMap = ref<Record<string, string>>({})
const createForm = reactive({
  eventId: undefined as string | undefined,
  groupId: undefined as string | undefined,
  name: '',
  institution: '',
  phone: '',
  playerId: undefined as string | undefined,
  userId: undefined as string | undefined,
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
  if (optionsLoading.value) return
  optionsLoading.value = true
  try {
    const [playerList, userList] = await Promise.all([
      players.value.length ? Promise.resolve(players.value) : loadAllPlayers(),
      users.value.length ? Promise.resolve(users.value) : loadAllUsers(),
    ])
    players.value = playerList
    users.value = userList
  } finally {
    optionsLoading.value = false
  }
}

function openCreate() {
  createForm.eventId = undefined
  createForm.groupId = undefined
  createForm.name = ''
  createForm.institution = ''
  createForm.phone = ''
  createForm.playerId = undefined
  createForm.userId = undefined
  groups.value = []
  createOpen.value = true
  void loadCreateOptions()
}

async function createWaitlist() {
  if (!createForm.eventId || !createForm.groupId || !createForm.name.trim() || !createForm.phone.trim()) {
    message.warning('请填写赛事、组别、姓名与联系电话')
    return
  }
  await services.waitlist.CreateWaitlist({
    eventId: createForm.eventId,
    groupId: createForm.groupId,
    userId: createForm.userId || undefined,
    playerId: createForm.playerId || undefined,
    name: createForm.name.trim(),
    institution: createForm.institution.trim() || undefined,
    phone: createForm.phone.trim(),
  })
  message.success('候补已登记')
  createOpen.value = false
  await load()
}

async function act(record: waitlistv1_Waitlist, action: 'notify' | 'giveUp' | 'remove') {
  if (!record.id) return
  if (action === 'notify') {
    await services.waitlist.NotifyWaitlist({ id: record.id })
    message.success('已标记已通知')
    await load()
    return
  }
  const label = action === 'giveUp' ? '放弃候补' : '移出队列'
  Modal.confirm({
    title: label,
    content: `确定对候补「${record.name}」执行「${label}」吗？`,
    okText: '确认',
    cancelText: '取消',
    okButtonProps: { danger: true },
    onOk: async () => {
      if (action === 'giveUp') await services.waitlist.GiveUpWaitlist({ id: record.id as string })
      else await services.waitlist.RemoveWaitlist({ id: record.id as string })
      message.success('操作成功')
      await load()
    },
  })
}

const convertOpen = ref(false)
const convertForm = reactive({ id: '', registrationId: undefined as string | undefined, eventName: '' })
const convertRegistrations = ref<registrationv1_Registration[]>([])
const convertLoading = ref(false)

async function openConvert(record: waitlistv1_Waitlist) {
  if (!record.id) return
  convertForm.id = record.id
  convertForm.registrationId = undefined
  convertForm.eventName = eventName(record.eventId)
  convertOpen.value = true
  convertLoading.value = true
  try {
    const filter = record.eventId ? celEq('event_id', record.eventId) : undefined
    const [regs, playerList] = await Promise.all([
      loadAllRegistrations(filter),
      playerMap.value && Object.keys(playerMap.value).length ? Promise.resolve(players.value) : loadAllPlayers(),
    ])
    players.value = playerList
    playerMap.value = Object.fromEntries(playerList.map((p) => [p.id || '', p.name || p.playerNo || '']))
    convertRegistrations.value = regs
  } finally {
    convertLoading.value = false
  }
}

async function convert() {
  if (!convertForm.registrationId) {
    message.warning('请选择要关联的报名单')
    return
  }
  await services.waitlist.ConvertWaitlist({
    id: convertForm.id,
    registrationId: convertForm.registrationId,
  })
  message.success('已转为正式报名')
  convertOpen.value = false
  await load()
}
</script>

<template>
  <div>
    <PageHeader title="候补管理" subtitle="按队列顺序通知候补、转报名或移出队列。">
      <template #extra>
        <a-button v-if="auth.isAdmin" type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          登记候补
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
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 130px" :options="toOptions(WAITLIST_STATUS_LABELS)" />
          <a-select v-model:value="danceType" allow-clear placeholder="舞种" style="width: 130px" :options="toOptions(DANCE_TYPE_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'eventId'">{{ eventName(record.eventId) }}</template>
            <template v-else-if="column.key === 'danceType'">{{ labelOf(DANCE_TYPE_LABELS, record.danceType) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(WAITLIST_STATUS_COLORS, record.status)">{{ labelOf(WAITLIST_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space v-if="auth.isAdmin" :size="4" wrap>
                <a-button v-if="record.status === 'waiting'" type="link" size="small" @click="act(record, 'notify')">标记已通知</a-button>
                <a-button v-if="['waiting', 'notified'].includes(record.status || '')" type="link" size="small" @click="openConvert(record)">转报名</a-button>
                <a-button v-if="['waiting', 'notified'].includes(record.status || '')" type="link" size="small" @click="act(record, 'giveUp')">放弃</a-button>
                <a-button v-if="['waiting', 'notified'].includes(record.status || '')" type="link" size="small" danger @click="act(record, 'remove')">移出</a-button>
              </a-space>
              <span v-else class="muted">只读</span>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="createOpen" title="登记候补" @ok="createWaitlist">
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
            :options="groups.map((g) => ({ label: `${g.level} · ${labelOf(DANCE_TYPE_LABELS, g.danceType)}`, value: g.id }))"
          />
        </a-form-item>
        <a-form-item label="姓名" required><a-input v-model:value="createForm.name" /></a-form-item>
        <a-form-item label="联系电话" required><a-input v-model:value="createForm.phone" /></a-form-item>
        <a-form-item label="机构"><a-input v-model:value="createForm.institution" /></a-form-item>
        <a-form-item label="选手（选填）">
          <a-select
            v-model:value="createForm.playerId"
            allow-clear
            show-search
            option-filter-prop="label"
            :loading="optionsLoading"
            placeholder="搜索并选择选手，选定后自动带出姓名"
            :options="players.map((p) => ({ label: playerLabel(p), value: p.id }))"
            @change="(id: string) => { const p = players.find((x) => x.id === id); if (p?.name) createForm.name = p.name }"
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
      </a-form>
    </a-modal>

    <a-modal v-model:open="convertOpen" title="转为正式报名" width="600" @ok="convert">
      <a-form layout="vertical">
        <a-form-item label="赛事">
          <a-input :value="convertForm.eventName" disabled />
        </a-form-item>
        <a-form-item label="关联报名单" required>
          <a-select
            v-model:value="convertForm.registrationId"
            show-search
            option-filter-prop="label"
            :loading="convertLoading"
            placeholder="搜索并选择该赛事下的报名单"
            :options="convertRegistrations.map((r) => ({ label: registrationLabel(r, playerMap[r.playerId || '']), value: r.id }))"
          />
        </a-form-item>
        <div class="muted">如该选手尚未创建报名单，请先到「报名管理」新建人工报名后再转为正式报名。</div>
      </a-form>
    </a-modal>
  </div>
</template>
