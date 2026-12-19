<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined } from '@ant-design/icons-vue'
import { services, type eventv1_Event, type eventv1_EventGroup, type waitlistv1_Waitlist } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatTime } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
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
const createForm = reactive({
  eventId: undefined as string | undefined,
  groupId: undefined as string | undefined,
  name: '',
  institution: '',
  phone: '',
  playerId: '',
  userId: '',
})

async function onEventChange(id: string) {
  createForm.eventId = id
  createForm.groupId = undefined
  groups.value = []
  if (id) {
    const res = await services.eventGroup.ListEventGroups({ eventId: id })
    groups.value = res.groups ?? []
  }
}

function openCreate() {
  createForm.eventId = undefined
  createForm.groupId = undefined
  createForm.name = ''
  createForm.institution = ''
  createForm.phone = ''
  createForm.playerId = ''
  createForm.userId = ''
  groups.value = []
  createOpen.value = true
}

async function createWaitlist() {
  if (!createForm.eventId || !createForm.groupId || !createForm.name.trim() || !createForm.phone.trim()) {
    message.warning('请填写赛事、组别、姓名与联系电话')
    return
  }
  await services.waitlist.CreateWaitlist({
    eventId: createForm.eventId,
    groupId: createForm.groupId,
    userId: createForm.userId.trim() || undefined,
    playerId: createForm.playerId.trim() || undefined,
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
const convertForm = reactive({ id: '', registrationId: '' })

function openConvert(record: waitlistv1_Waitlist) {
  if (!record.id) return
  convertForm.id = record.id
  convertForm.registrationId = ''
  convertOpen.value = true
}

async function convert() {
  if (!convertForm.registrationId.trim()) {
    message.warning('请填写报名单 ID')
    return
  }
  await services.waitlist.ConvertWaitlist({
    id: convertForm.id,
    registrationId: convertForm.registrationId.trim(),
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
        <a-form-item label="选手 ID（选填）"><a-input v-model:value="createForm.playerId" /></a-form-item>
        <a-form-item label="用户 ID（选填）"><a-input v-model:value="createForm.userId" /></a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="convertOpen" title="转为正式报名" @ok="convert">
      <a-form layout="vertical">
        <a-form-item label="关联报名单 ID（registration_id）" required>
          <a-input v-model:value="convertForm.registrationId" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
