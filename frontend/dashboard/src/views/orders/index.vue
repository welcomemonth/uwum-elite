<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { SearchOutlined } from '@ant-design/icons-vue'
import { downloadFile } from '../../services/request'
import { services, type orderv1_Order, type paymentv1_Payment } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { formatMoney, formatTime } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import {
  ORDER_ITEM_TYPE_LABELS,
  ORDER_SOURCE_LABELS,
  ORDER_STATUS_COLORS,
  ORDER_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const keyword = ref('')
const status = ref<string | undefined>()
const source = ref<string | undefined>()
const exporting = ref(false)

function currentFilter() {
  return joinFilter([
    keyword.value.trim() ? celEq('order_no', keyword.value.trim()) : '',
    celEq('status', status.value),
    celEq('source', source.value),
  ])
}

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<orderv1_Order>(
  async (pageToken) => {
    const res = await services.order.ListOrders({
      pageSize: 20,
      pageToken,
      filter: currentFilter(),
      orderBy: 'created_at desc',
    })
    return { rows: res.orders ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '订单号', dataIndex: 'orderNo', key: 'orderNo' },
  { title: '来源', dataIndex: 'source', key: 'source', width: 100 },
  { title: '金额', dataIndex: 'amount', key: 'amount', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 120 },
  { title: '支付时间', dataIndex: 'paidAt', key: 'paidAt', width: 140 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 140 },
  { title: '操作', key: 'action', width: 220 },
]

const detailOpen = ref(false)
const detail = ref<orderv1_Order | undefined>()
const payments = ref<paymentv1_Payment[]>([])
const detailLoading = ref(false)

async function openDetail(record: orderv1_Order) {
  detail.value = record
  detailOpen.value = true
  payments.value = []
  if (record.id) {
    detailLoading.value = true
    try {
      const [orderRes, paymentRes] = await Promise.all([
        services.order.GetOrder({ id: record.id }),
        services.payment.ListPayments({
          pageSize: 50,
          pageToken: undefined,
          filter: celEq('order_id', record.id),
          orderBy: 'created_at desc',
        }),
      ])
      detail.value = orderRes
      payments.value = paymentRes.payments ?? []
    } finally {
      detailLoading.value = false
    }
  }
}

async function pay(record: orderv1_Order) {
  if (!record.id) return
  Modal.confirm({
    title: '标记订单已支付',
    content: `确认将订单 ${record.orderNo} 标记为已支付吗？`,
    okText: '确认',
    cancelText: '取消',
    onOk: async () => {
      await services.order.PayOrder({ id: record.id as string })
      message.success('已标记为已支付')
      await load()
    },
  })
}

async function cancel(record: orderv1_Order) {
  if (!record.id) return
  Modal.confirm({
    title: '取消订单',
    content: `确定取消订单 ${record.orderNo} 吗？`,
    okText: '取消订单',
    cancelText: '返回',
    okButtonProps: { danger: true },
    onOk: async () => {
      await services.order.CancelOrder({ id: record.id as string, cancelReason: undefined })
      message.success('订单已取消')
      await load()
    },
  })
}

async function exportOrders() {
  exporting.value = true
  try {
    const params = new URLSearchParams()
    const filter = currentFilter()
    if (filter) params.set('filter', filter)
    params.set('order_by', 'created_at desc')
    await downloadFile(`v1/orders/export?${params.toString()}`, 'orders.xlsx')
    message.success('导出已开始')
  } finally {
    exporting.value = false
  }
}

const itemColumns = [
  { title: '明细名称', dataIndex: 'nameSnapshot', key: 'nameSnapshot' },
  { title: '类型', dataIndex: 'itemType', key: 'itemType', width: 100 },
  { title: '单价', dataIndex: 'unitPrice', key: 'unitPrice', width: 100 },
  { title: '数量', dataIndex: 'quantity', key: 'quantity', width: 80 },
  { title: '小计', dataIndex: 'amount', key: 'amount', width: 100 },
]

const paymentColumns = [
  { title: '类型', dataIndex: 'type', key: 'type', width: 80 },
  { title: '支付单号', dataIndex: 'transactionId', key: 'transactionId' },
  { title: '金额', dataIndex: 'amount', key: 'amount', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 90 },
  { title: '时间', dataIndex: 'createdAt', key: 'createdAt', width: 140 },
]
</script>

<template>
  <div>
    <PageHeader title="订单管理" subtitle="查询订单、查看支付流水与订单明细。">
      <template #extra>
        <a-button v-if="auth.isAdmin" :loading="exporting" @click="exportOrders">导出当前筛选</a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input
            v-model:value="keyword"
            allow-clear
            placeholder="订单号（精确）"
            style="width: 220px"
            @press-enter="reload"
          >
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 140px" :options="toOptions(ORDER_STATUS_LABELS)" />
          <a-select v-model:value="source" allow-clear placeholder="来源" style="width: 130px" :options="toOptions(ORDER_SOURCE_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'source'">{{ labelOf(ORDER_SOURCE_LABELS, record.source) }}</template>
            <template v-else-if="column.key === 'amount'">{{ formatMoney(record.amount) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(ORDER_STATUS_COLORS, record.status)">{{ labelOf(ORDER_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'paidAt'">{{ formatTime(record.paidAt) }}</template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4">
                <a-button type="link" size="small" @click="openDetail(record)">详情</a-button>
                <template v-if="auth.isAdmin && record.status === 'pending_payment'">
                  <a-button type="link" size="small" @click="pay(record)">标记已支付</a-button>
                  <a-button type="link" size="small" danger @click="cancel(record)">取消</a-button>
                </template>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-drawer v-model:open="detailOpen" title="订单详情" width="720">
      <a-spin :spinning="detailLoading">
        <template v-if="detail">
          <div class="detail-grid">
            <div class="detail-item"><span class="label">订单号</span><span class="value mono">{{ detail.orderNo }}</span></div>
            <div class="detail-item"><span class="label">订单 ID</span><span class="value mono">{{ detail.id }}</span></div>
            <div class="detail-item"><span class="label">状态</span><span class="value">{{ labelOf(ORDER_STATUS_LABELS, detail.status) }}</span></div>
            <div class="detail-item"><span class="label">来源</span><span class="value">{{ labelOf(ORDER_SOURCE_LABELS, detail.source) }}</span></div>
            <div class="detail-item"><span class="label">金额</span><span class="value">{{ formatMoney(detail.amount) }}</span></div>
            <div class="detail-item"><span class="label">用户 ID</span><span class="value mono">{{ detail.userId || '-' }}</span></div>
            <div class="detail-item"><span class="label">微信支付单号</span><span class="value mono">{{ detail.prepayId || '-' }}</span></div>
            <div class="detail-item"><span class="label">创建时间</span><span class="value">{{ formatTime(detail.createdAt) }}</span></div>
            <div class="detail-item"><span class="label">支付时间</span><span class="value">{{ formatTime(detail.paidAt) }}</span></div>
            <div class="detail-item"><span class="label">取消时间</span><span class="value">{{ formatTime(detail.canceledAt) }}</span></div>
            <div class="detail-item"><span class="label">取消原因</span><span class="value">{{ detail.cancelReason || '-' }}</span></div>
            <div class="detail-item"><span class="label">过期时间</span><span class="value">{{ formatTime(detail.expireAt) }}</span></div>
          </div>
          <div class="section-title">订单明细</div>
          <a-table :columns="itemColumns" :data-source="detail.items ?? []" :pagination="false" row-key="id" size="small">
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'itemType'">{{ labelOf(ORDER_ITEM_TYPE_LABELS, record.itemType) }}</template>
              <template v-else-if="column.key === 'unitPrice'">{{ formatMoney(record.unitPrice) }}</template>
              <template v-else-if="column.key === 'amount'">{{ formatMoney(record.amount) }}</template>
            </template>
          </a-table>
          <div class="section-title">支付流水</div>
          <a-table :columns="paymentColumns" :data-source="payments" :pagination="false" row-key="id" size="small">
            <template #bodyCell="{ column, record }">
              <template v-if="column.key === 'type'">{{ record.type === 'refund' ? '退款' : '支付' }}</template>
              <template v-else-if="column.key === 'amount'">{{ formatMoney(record.amount) }}</template>
              <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            </template>
          </a-table>
        </template>
      </a-spin>
    </a-drawer>
  </div>
</template>
