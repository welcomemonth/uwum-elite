<script setup lang="ts">
import { onMounted, ref } from 'vue'
import {
  services,
  type eventv1_Event,
  type institutionv1_Institution,
  type institutionv1_InstitutionCommission,
  type orderv1_Order,
} from '../../services'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatMoney, formatRate, formatTime } from '../../utils/format'
import { loadAllOrders, orderLabel } from '../../utils/lookups'
import {
  COMMISSION_STATUS_COLORS,
  COMMISSION_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const events = ref<eventv1_Event[]>([])
const institutions = ref<institutionv1_Institution[]>([])
const orders = ref<orderv1_Order[]>([])
const institutionId = ref<string | undefined>()
const eventId = ref<string | undefined>()
const status = ref<string | undefined>()
const orderId = ref<string | undefined>()

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<institutionv1_InstitutionCommission>(
  async (pageToken) => {
    const res = await services.institutionCommission.ListInstitutionCommissions({
      pageSize: 20,
      pageToken,
      filter: undefined,
      orderBy: 'created_at desc',
      institutionId: institutionId.value,
      eventId: eventId.value,
      status: status.value,
      orderId: orderId.value,
    })
    return { rows: res.commissions ?? [], nextPageToken: res.nextPageToken }
  },
)

async function loadRefs() {
  const [eventRes, instRes, orderList] = await Promise.all([
    services.event.ListEvents({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'created_at desc' }),
    services.institution.ListInstitutions({ pageSize: 100, pageToken: undefined, filter: undefined, orderBy: 'name' }),
    loadAllOrders(),
  ])
  events.value = eventRes.events ?? []
  institutions.value = instRes.institutions ?? []
  orders.value = orderList
}

onMounted(async () => {
  await Promise.all([loadRefs(), load()])
})

const eventName = (id?: string) => events.value.find((e) => e.id === id)?.name || id || '-'
const institutionName = (id?: string) => institutions.value.find((i) => i.id === id)?.name || id || '-'

const columns = [
  { title: '机构', dataIndex: 'institutionId', key: 'institutionId' },
  { title: '赛事', dataIndex: 'eventId', key: 'eventId' },
  { title: '选手', dataIndex: 'playerNameSnapshot', key: 'playerNameSnapshot', width: 100 },
  { title: '计佣基数', dataIndex: 'baseAmount', key: 'baseAmount', width: 110 },
  { title: '比例', dataIndex: 'commissionRate', key: 'commissionRate', width: 90 },
  { title: '佣金', dataIndex: 'commissionAmount', key: 'commissionAmount', width: 110 },
  { title: '已冲正', dataIndex: 'reversedAmount', key: 'reversedAmount', width: 110 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 110 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 150 },
]

const detailOpen = ref(false)
const detail = ref<institutionv1_InstitutionCommission | undefined>()

function openDetail(record: institutionv1_InstitutionCommission) {
  detail.value = record
  detailOpen.value = true
}
</script>

<template>
  <div>
    <PageHeader title="佣金明细" subtitle="查询机构返点佣金计提与冲正记录。" />

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-select v-model:value="institutionId" allow-clear show-search option-filter-prop="label" placeholder="机构" style="width: 190px" :options="institutions.map((i) => ({ label: i.name, value: i.id }))" />
          <a-select v-model:value="eventId" allow-clear show-search option-filter-prop="label" placeholder="赛事" style="width: 190px" :options="events.map((e) => ({ label: e.name, value: e.id }))" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 130px" :options="toOptions(COMMISSION_STATUS_LABELS)" />
          <a-select
            v-model:value="orderId"
            allow-clear
            show-search
            option-filter-prop="label"
            placeholder="订单"
            style="width: 260px"
            :options="orders.map((o) => ({ label: orderLabel(o), value: o.id }))"
          />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id" :custom-row="(record: institutionv1_InstitutionCommission) => ({ onClick: () => openDetail(record), style: { cursor: 'pointer' } })">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'institutionId'">{{ institutionName(record.institutionId) }}</template>
            <template v-else-if="column.key === 'eventId'">{{ eventName(record.eventId) }}</template>
            <template v-else-if="column.key === 'baseAmount'">{{ formatMoney(record.baseAmount) }}</template>
            <template v-else-if="column.key === 'commissionRate'">{{ formatRate(record.commissionRate) }}</template>
            <template v-else-if="column.key === 'commissionAmount'">{{ formatMoney(record.commissionAmount) }}</template>
            <template v-else-if="column.key === 'reversedAmount'">{{ formatMoney(record.reversedAmount) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(COMMISSION_STATUS_COLORS, record.status)">{{ labelOf(COMMISSION_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-drawer v-model:open="detailOpen" title="佣金明细" width="560">
      <div v-if="detail" class="detail-grid">
        <div class="detail-item"><span class="label">佣金 ID</span><span class="value mono">{{ detail.id }}</span></div>
        <div class="detail-item"><span class="label">机构</span><span class="value">{{ institutionName(detail.institutionId) }}</span></div>
        <div class="detail-item"><span class="label">赛事</span><span class="value">{{ eventName(detail.eventId) }}</span></div>
        <div class="detail-item"><span class="label">选手快照</span><span class="value">{{ detail.playerNameSnapshot || '-' }}</span></div>
        <div class="detail-item"><span class="label">归属 ID</span><span class="value mono">{{ detail.attributionId }}</span></div>
        <div class="detail-item"><span class="label">报名 ID</span><span class="value mono">{{ detail.registrationId }}</span></div>
        <div class="detail-item"><span class="label">订单 ID</span><span class="value mono">{{ detail.orderId }}</span></div>
        <div class="detail-item"><span class="label">订单明细 ID</span><span class="value mono">{{ detail.orderItemId }}</span></div>
        <div class="detail-item"><span class="label">计佣基数</span><span class="value">{{ formatMoney(detail.baseAmount) }}</span></div>
        <div class="detail-item"><span class="label">比例快照</span><span class="value">{{ formatRate(detail.commissionRate) }}</span></div>
        <div class="detail-item"><span class="label">应计佣金</span><span class="value">{{ formatMoney(detail.commissionAmount) }}</span></div>
        <div class="detail-item"><span class="label">已冲正</span><span class="value">{{ formatMoney(detail.reversedAmount) }}</span></div>
        <div class="detail-item"><span class="label">状态</span><span class="value">{{ labelOf(COMMISSION_STATUS_LABELS, detail.status) }}</span></div>
        <div class="detail-item"><span class="label">结算时间</span><span class="value">{{ formatTime(detail.settledAt) }}</span></div>
        <div class="detail-item"><span class="label">取消时间</span><span class="value">{{ formatTime(detail.canceledAt) }}</span></div>
        <div class="detail-item"><span class="label">取消原因</span><span class="value">{{ detail.cancelReason || '-' }}</span></div>
      </div>
    </a-drawer>
  </div>
</template>
