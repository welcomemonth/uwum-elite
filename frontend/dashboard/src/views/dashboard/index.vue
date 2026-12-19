<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { services } from '../../services'
import type {
  eventv1_Event,
  refundv1_RefundTicket,
  systemv1_CSTicket,
} from '../../services'
import { useAuthStore } from '../../stores/auth'
import { formatDate, formatMoney } from '../../utils/format'
import {
  CS_TICKET_STATUS_COLORS,
  CS_TICKET_STATUS_LABELS,
  EVENT_LEVEL_LABELS,
  EVENT_STATUS_COLORS,
  EVENT_STATUS_LABELS,
  REFUND_STATUS_COLORS,
  REFUND_STATUS_LABELS,
  colorOf,
  labelOf,
} from '../../utils/labels'

const router = useRouter()
const auth = useAuthStore()
const loading = ref(false)

const counts = reactive({
  events: '0',
  registrations: '0',
  orders: '0',
  pendingRefunds: '0',
  waitingWaitlists: '0',
  missingMaterials: '0',
  pendingTickets: '0',
  institutions: '0',
})

const events = ref<eventv1_Event[]>([])
const pendingRefunds = ref<refundv1_RefundTicket[]>([])
const pendingTickets = ref<systemv1_CSTicket[]>([])

function countText(rows: unknown[] | undefined, nextToken?: string) {
  const size = rows?.length ?? 0
  return nextToken ? `${size}+` : `${size}`
}

async function load() {
  loading.value = true
  try {
    const tasks: Promise<void>[] = []

    tasks.push(
      services.event
        .ListEvents({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'created_at desc' })
        .then((res) => {
          events.value = res.events ?? []
          counts.events = countText(res.events, res.nextPageToken)
        }),
    )
    tasks.push(
      services.registration
        .ListRegistrations({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'created_at desc' })
        .then((res) => {
          counts.registrations = countText(res.registrations, res.nextPageToken)
        }),
    )
    tasks.push(
      services.order
        .ListOrders({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'created_at desc' })
        .then((res) => {
          counts.orders = countText(res.orders, res.nextPageToken)
        }),
    )
    tasks.push(
      services.refund
        .ListRefundTickets({
          pageSize: 100,
          pageToken: undefined,
          filter: 'status="pending"',
          orderBy: 'created_at desc',
        })
        .then((res) => {
          pendingRefunds.value = res.refundTickets ?? []
          counts.pendingRefunds = countText(res.refundTickets, res.nextPageToken)
        }),
    )
    tasks.push(
      services.waitlist
        .ListWaitlists({
          pageSize: 100,
          pageToken: undefined,
          filter: 'status="waiting"',
          orderBy: 'created_at desc',
        })
        .then((res) => {
          counts.waitingWaitlists = countText(res.waitlists, res.nextPageToken)
        }),
    )
    tasks.push(
      services.material
        .ListMissingMaterials({
          pageSize: 100,
          pageToken: undefined,
          eventId: undefined,
          level: undefined,
          danceType: undefined,
          missingItem: undefined,
          deadlineState: undefined,
        })
        .then((res) => {
          counts.missingMaterials = countText(res.items, res.nextPageToken)
        }),
    )
    tasks.push(
      services.system
        .ListCSTickets({ pageSize: 100, pageToken: undefined, status: 'pending', type: undefined })
        .then((res) => {
          pendingTickets.value = res.tickets ?? []
          counts.pendingTickets = countText(res.tickets, res.nextPageToken)
        }),
    )
    if (auth.isAdmin) {
      tasks.push(
        services.institution
          .ListInstitutions({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'created_at desc' })
          .then((res) => {
            counts.institutions = countText(res.institutions, res.nextPageToken)
          }),
      )
    }

    await Promise.allSettled(tasks)
  } finally {
    loading.value = false
  }
}

onMounted(load)

const cards = computed(() => {
  const list = [
    { title: '赛事', value: counts.events, to: '/events' },
    { title: '报名', value: counts.registrations, to: '/registrations' },
    { title: '订单', value: counts.orders, to: '/orders' },
    { title: '待处理退款工单', value: counts.pendingRefunds, to: '/refunds', danger: Number(counts.pendingRefunds) > 0 },
    { title: '候补中人数', value: counts.waitingWaitlists, to: '/waitlists' },
    { title: '未传齐资料', value: counts.missingMaterials, to: '/materials' },
    { title: '待处理客服工单', value: counts.pendingTickets, to: '/cs-tickets', danger: Number(counts.pendingTickets) > 0 },
  ]
  if (auth.isAdmin) {
    list.push({ title: '机构', value: counts.institutions, to: '/institutions' } as never)
  }
  return list
})

const activeEvents = computed(() =>
  events.value.filter((e) =>
    ['unpublished', 'registering', 'reg_closed', 'ongoing'].includes(e.status || ''),
  ).slice(0, 6),
)

const eventColumns = [
  { title: '赛事名称', dataIndex: 'name', key: 'name' },
  { title: '级别', dataIndex: 'level', key: 'level', width: 100 },
  { title: '比赛日期', dataIndex: 'eventDate', key: 'eventDate', width: 110 },
  { title: '报名费', dataIndex: 'fee', key: 'fee', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
]

const refundColumns = [
  { title: '工单号', dataIndex: 'ticketNo', key: 'ticketNo' },
  { title: '申请人', dataIndex: 'applicant', key: 'applicant' },
  { title: '金额', dataIndex: 'amount', key: 'amount', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 140 },
]

const ticketColumns = [
  { title: '类型', dataIndex: 'type', key: 'type', width: 120 },
  { title: '用户', dataIndex: 'userName', key: 'userName' },
  { title: '内容', dataIndex: 'content', key: 'content' },
  { title: '状态', dataIndex: 'status', key: 'status', width: 100 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 140 },
]

function openEvent(record: eventv1_Event) {
  if (record.id) router.push(`/events/${record.id}`)
}
</script>

<template>
  <div>
    <div class="page-header">
      <div>
        <h2>数据看板</h2>
        <p>后台运营概览，统计基于最近 100 条数据（带 + 表示还有更多）。</p>
      </div>
      <div class="page-actions">
        <a-button v-if="auth.isAdmin" type="primary" @click="router.push('/events/create')">创建赛事</a-button>
        <a-button @click="router.push('/refunds')">处理退款</a-button>
        <a-button :loading="loading" @click="load">刷新</a-button>
      </div>
    </div>

    <a-row :gutter="[12, 12]">
      <a-col v-for="card in cards" :key="card.title" :xs="12" :sm="8" :lg="6" :xl="4">
        <a-card hoverable class="stat-card" :bordered="false" @click="router.push(card.to)">
          <div class="stat-title">{{ card.title }}</div>
          <div class="stat-value" :class="{ danger: card.danger }">{{ card.value }}</div>
        </a-card>
      </a-col>
    </a-row>

    <a-row :gutter="[16, 16]" style="margin-top: 16px">
      <a-col :xs="24" :xl="14">
        <a-card title="进行中 / 待发布赛事" class="page-card" :loading="loading && !events.length">
          <template #extra><RouterLink to="/events">查看全部</RouterLink></template>
          <a-table
            :columns="eventColumns"
            :data-source="activeEvents"
            :pagination="false"
            row-key="id"
            size="small"
            :custom-row="(record: eventv1_Event) => ({ onClick: () => openEvent(record), style: { cursor: 'pointer' } })"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'level'">
                <a-tag>{{ labelOf(EVENT_LEVEL_LABELS, record.level) }}</a-tag>
              </template>
              <template v-else-if="column.key === 'eventDate'">{{ formatDate(record.eventDate) }}</template>
              <template v-else-if="column.key === 'fee'">{{ formatMoney(record.fee) }}</template>
              <template v-else-if="column.key === 'status'">
                <a-tag :color="colorOf(EVENT_STATUS_COLORS, record.status)">
                  {{ labelOf(EVENT_STATUS_LABELS, record.status) }}
                </a-tag>
              </template>
            </template>
          </a-table>
        </a-card>
      </a-col>
      <a-col :xs="24" :xl="10">
        <a-card title="待处理退款工单" class="page-card" :loading="loading && !pendingRefunds.length">
          <template #extra><RouterLink to="/refunds">查看全部</RouterLink></template>
          <a-table
            :columns="refundColumns"
            :data-source="pendingRefunds.slice(0, 5)"
            :pagination="false"
            row-key="id"
            size="small"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'amount'">{{ formatMoney(record.amount) }}</template>
              <template v-else-if="column.key === 'status'">
                <a-tag :color="colorOf(REFUND_STATUS_COLORS, record.status)">
                  {{ labelOf(REFUND_STATUS_LABELS, record.status) }}
                </a-tag>
              </template>
              <template v-else-if="column.key === 'createdAt'">{{ formatDate(record.createdAt) }}</template>
            </template>
          </a-table>
        </a-card>
      </a-col>
    </a-row>

    <a-row :gutter="[16, 16]" style="margin-top: 16px">
      <a-col :span="24">
        <a-card title="待处理客服工单" class="page-card" :loading="loading && !pendingTickets.length">
          <template #extra><RouterLink to="/cs-tickets">查看全部</RouterLink></template>
          <a-table
            :columns="ticketColumns"
            :data-source="pendingTickets.slice(0, 8)"
            :pagination="false"
            row-key="id"
            size="small"
          >
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'type'">
                {{ labelOf({ refund: '退款诉求', no_id_card: '无身份证号报名', waitlist: '候补咨询', other: '其他' }, record.type) }}
              </template>
              <template v-else-if="column.key === 'status'">
                <a-tag :color="colorOf(CS_TICKET_STATUS_COLORS, record.status)">
                  {{ labelOf(CS_TICKET_STATUS_LABELS, record.status) }}
                </a-tag>
              </template>
              <template v-else-if="column.key === 'createdAt'">{{ formatDate(record.createdAt) }}</template>
              <template v-else-if="column.key === 'content'">
                <span class="ellipsis">{{ record.content }}</span>
              </template>
            </template>
          </a-table>
        </a-card>
      </a-col>
    </a-row>
  </div>
</template>

<style scoped>
.stat-card {
  background: #fff;
  border: 1px solid #eaeaea;
  border-radius: 8px;
}
.stat-title { color: #6f7273; font-size: 13px; }
.stat-value { font-size: 26px; font-weight: 600; color: #03080a; margin-top: 6px; }
.stat-value.danger { color: #cf1322; }
</style>
