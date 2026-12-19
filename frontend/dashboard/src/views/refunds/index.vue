<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { Modal, message } from 'ant-design-vue'
import { PlusOutlined, SearchOutlined } from '@ant-design/icons-vue'
import { services, type refundv1_RefundTicket } from '../../services'
import { useAuthStore } from '../../stores/auth'
import { usePagedList } from '../../composables/usePagedList'
import PageHeader from '../../components/PageHeader.vue'
import SimplePager from '../../components/SimplePager.vue'
import { centsToYuan, formatMoney, formatTime, yuanToCents } from '../../utils/format'
import { celEq, joinFilter } from '../../utils/filter'
import {
  REFUND_STATUS_COLORS,
  REFUND_STATUS_LABELS,
  colorOf,
  labelOf,
  toOptions,
} from '../../utils/labels'

const auth = useAuthStore()
const keyword = ref('')
const status = ref<string | undefined>()
const orderId = ref('')

const { rows, loading, pageIndex, hasPrev, hasNext, reload, load, next, prev } = usePagedList<refundv1_RefundTicket>(
  async (pageToken) => {
    const res = await services.refund.ListRefundTickets({
      pageSize: 20,
      pageToken,
      filter: joinFilter([
        keyword.value.trim() ? celEq('ticket_no', keyword.value.trim()) : '',
        orderId.value.trim() ? celEq('order_id', orderId.value.trim()) : '',
        celEq('status', status.value),
      ]),
      orderBy: 'created_at desc',
    })
    return { rows: res.refundTickets ?? [], nextPageToken: res.nextPageToken }
  },
)

onMounted(load)

const columns = [
  { title: '工单号', dataIndex: 'ticketNo', key: 'ticketNo' },
  { title: '订单 ID', dataIndex: 'orderId', key: 'orderId' },
  { title: '申请人', dataIndex: 'applicant', key: 'applicant', width: 100 },
  { title: '诉求', dataIndex: 'reason', key: 'reason' },
  { title: '金额', dataIndex: 'amount', key: 'amount', width: 100 },
  { title: '状态', dataIndex: 'status', key: 'status', width: 110 },
  { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', width: 140 },
  { title: '操作', key: 'action', width: 230 },
]

// 新建工单
const createOpen = ref(false)
const createForm = reactive({ orderId: '', reason: '', applicant: '', amountYuan: 0 })

function openCreate() {
  createForm.orderId = ''
  createForm.reason = ''
  createForm.applicant = ''
  createForm.amountYuan = 0
  createOpen.value = true
}

async function createTicket() {
  if (!createForm.orderId.trim() || !createForm.reason.trim()) {
    message.warning('请填写订单 ID 与退款诉求')
    return
  }
  await services.refund.CreateRefundTicket({
    orderId: createForm.orderId.trim(),
    reason: createForm.reason.trim(),
    applicant: createForm.applicant.trim() || undefined,
    amount: yuanToCents(createForm.amountYuan),
  })
  message.success('退款工单已创建')
  createOpen.value = false
  await load()
}

// 同意退款
const approveOpen = ref(false)
const approveForm = reactive({ id: '', originalAmount: 0, amountYuan: 0, adjustReason: '' })

function openApprove(record: refundv1_RefundTicket) {
  if (!record.id) return
  approveForm.id = record.id
  approveForm.originalAmount = Number(record.amount ?? 0)
  approveForm.amountYuan = centsToYuan(record.amount)
  approveForm.adjustReason = ''
  approveOpen.value = true
}

async function approve() {
  const amount = yuanToCents(approveForm.amountYuan)
  if (amount <= 0) {
    message.warning('退款金额必须大于 0')
    return
  }
  if (amount !== approveForm.originalAmount && !approveForm.adjustReason.trim()) {
    message.warning('调整退款金额时必须填写调整原因')
    return
  }
  await services.refund.ApproveRefund({
    id: approveForm.id,
    amount,
    adjustReason: approveForm.adjustReason.trim(),
  })
  message.success('已同意退款')
  approveOpen.value = false
  await load()
}

// 驳回
const rejectOpen = ref(false)
const rejectForm = reactive({ id: '', rejectReason: '' })

function openReject(record: refundv1_RefundTicket) {
  if (!record.id) return
  rejectForm.id = record.id
  rejectForm.rejectReason = ''
  rejectOpen.value = true
}

async function reject() {
  if (!rejectForm.rejectReason.trim()) {
    message.warning('请填写驳回原因')
    return
  }
  await services.refund.RejectRefund({ id: rejectForm.id, rejectReason: rejectForm.rejectReason.trim() })
  message.success('已驳回')
  rejectOpen.value = false
  await load()
}

// 完成 / 失败
const completeOpen = ref(false)
const completeForm = reactive({ id: '', refundId: '' })

function openComplete(record: refundv1_RefundTicket) {
  if (!record.id) return
  completeForm.id = record.id
  completeForm.refundId = ''
  completeOpen.value = true
}

async function complete() {
  if (!completeForm.refundId.trim()) {
    message.warning('请填写微信退款单号')
    return
  }
  await services.refund.CompleteRefund({ id: completeForm.id, refundId: completeForm.refundId.trim() })
  message.success('已标记退款完成')
  completeOpen.value = false
  await load()
}

function fail(record: refundv1_RefundTicket) {
  if (!record.id) return
  Modal.confirm({
    title: '标记退款失败',
    content: '确认将该工单标记为退款失败吗？之后可再次同意退款重试。',
    okText: '确认',
    cancelText: '取消',
    onOk: async () => {
      await services.refund.FailRefund({ id: record.id as string, failReason: '' })
      message.success('已标记退款失败')
      await load()
    },
  })
}
</script>

<template>
  <div>
    <PageHeader title="退款工单" subtitle="客服登记退款诉求，管理员审核并处理退款。">
      <template #extra>
        <a-button type="primary" @click="openCreate">
          <template #icon><PlusOutlined /></template>
          登记退款工单
        </a-button>
      </template>
    </PageHeader>

    <div class="table-card">
      <a-card :bordered="false">
        <div class="filter-bar">
          <a-input v-model:value="keyword" allow-clear placeholder="工单号（精确）" style="width: 220px" @press-enter="reload">
            <template #prefix><SearchOutlined /></template>
          </a-input>
          <a-input v-model:value="orderId" allow-clear placeholder="订单 ID" style="width: 280px" @press-enter="reload" />
          <a-select v-model:value="status" allow-clear placeholder="状态" style="width: 140px" :options="toOptions(REFUND_STATUS_LABELS)" />
          <a-button type="primary" :loading="loading" @click="reload">查询</a-button>
        </div>

        <a-table :columns="columns" :data-source="rows" :loading="loading" :pagination="false" row-key="id">
          <template #bodyCell="{ column, record }">
            <template v-if="column.key === 'amount'">{{ formatMoney(record.amount) }}</template>
            <template v-else-if="column.key === 'status'">
              <a-tag :color="colorOf(REFUND_STATUS_COLORS, record.status)">{{ labelOf(REFUND_STATUS_LABELS, record.status) }}</a-tag>
            </template>
            <template v-else-if="column.key === 'createdAt'">{{ formatTime(record.createdAt) }}</template>
            <template v-else-if="column.key === 'reason'">
              <span class="ellipsis">{{ record.reason }}</span>
            </template>
            <template v-else-if="column.key === 'action'">
              <a-space :size="4" wrap>
                <template v-if="auth.isAdmin">
                  <a-button v-if="['pending', 'processing', 'refund_failed'].includes(record.status || '')" type="link" size="small" @click="openApprove(record)">同意</a-button>
                  <a-button v-if="['pending', 'processing', 'refund_failed'].includes(record.status || '')" type="link" size="small" danger @click="openReject(record)">驳回</a-button>
                  <a-button v-if="record.status === 'approved'" type="link" size="small" @click="openComplete(record)">完成退款</a-button>
                  <a-button v-if="record.status === 'approved'" type="link" size="small" danger @click="fail(record)">标记失败</a-button>
                </template>
                <span v-if="!auth.isAdmin" class="muted">只读</span>
              </a-space>
            </template>
          </template>
        </a-table>
        <SimplePager :page-index="pageIndex" :has-prev="hasPrev" :has-next="hasNext" :loading="loading" @prev="prev" @next="next" />
      </a-card>
    </div>

    <a-modal v-model:open="createOpen" title="登记退款工单" @ok="createTicket">
      <a-form layout="vertical">
        <a-form-item label="订单 ID" required>
          <a-input v-model:value="createForm.orderId" />
        </a-form-item>
        <a-form-item label="退款诉求" required>
          <a-textarea v-model:value="createForm.reason" :rows="3" />
        </a-form-item>
        <a-form-item label="申请人">
          <a-input v-model:value="createForm.applicant" />
        </a-form-item>
        <a-form-item label="退款金额（元，0 表示按订单实付金额）">
          <a-input-number v-model:value="createForm.amountYuan" :min="0" :precision="2" style="width: 100%" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="approveOpen" title="同意退款" @ok="approve">
      <a-form layout="vertical">
        <a-form-item :label="`退款金额（元）· 原申请 ${formatMoney(approveForm.originalAmount)}`">
          <a-input-number v-model:value="approveForm.amountYuan" :min="0.01" :precision="2" style="width: 100%" />
        </a-form-item>
        <a-form-item label="调整原因（金额有变动时必填）">
          <a-textarea v-model:value="approveForm.adjustReason" :rows="2" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="completeOpen" title="完成退款" @ok="complete">
      <a-form layout="vertical">
        <a-form-item label="微信退款单号（refund_id）" required>
          <a-input v-model:value="completeForm.refundId" />
        </a-form-item>
      </a-form>
    </a-modal>

    <a-modal v-model:open="rejectOpen" title="驳回退款" :ok-button-props="{ danger: true }" ok-text="驳回" @ok="reject">
      <a-form layout="vertical">
        <a-form-item label="驳回原因" required>
          <a-textarea v-model:value="rejectForm.rejectReason" :rows="3" />
        </a-form-item>
      </a-form>
    </a-modal>
  </div>
</template>
